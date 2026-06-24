package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	flag "github.com/spf13/pflag"
)

const suffixAlphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// randSuffix returns n characters drawn from digits + lower/upper letters,
// used to make a human-readable unique session name (e.g. grok-3K).
func randSuffix(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	out := make([]byte, n)
	for i, c := range b {
		out[i] = suffixAlphabet[int(c)%len(suffixAlphabet)]
	}
	return string(out)
}

// seatType is the first word of a launch command — the agent CLI ("grok" from
// "grok --always-approve"). Sessions are grouped by seat type.
func seatType(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// seatDefaultEnv lists env vars auto-forwarded from your shell into a seat of
// this type, so common agents work without --env (opencode needs EUROUTER_API_KEY).
var seatDefaultEnv = map[string][]string{
	"opencode": {"EUROUTER_API_KEY"},
}

// resolveEnv builds the env map to inject: the seat's defaults plus any extra
// keys, each looked up via getenv. Keys absent from the environment are returned
// as "missing" (warned, not forwarded) rather than sent empty. Dedups, preserves
// order, skips blanks.
func resolveEnv(typ string, extra []string, getenv func(string) string) (map[string]string, []string) {
	keys := append([]string{}, seatDefaultEnv[typ]...)
	keys = append(keys, extra...)
	env := map[string]string{}
	var missing []string
	seen := map[string]bool{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if v := getenv(k); v != "" {
			env[k] = v
		} else {
			missing = append(missing, k)
		}
	}
	return env, missing
}

// openSessionsOfType returns the live (non-terminal) sessions whose command
// shares the given seat type.
func openSessionsOfType(views []statusView, typ string) []statusView {
	var out []statusView
	for _, v := range views {
		if v.TmuxAlive && seatType(v.Cmd) == typ {
			out = append(out, v)
		}
	}
	return out
}

// resolveTargetSession picks the session id to prompt. A seat-type positional
// (e.g. "grok") targets the ONLY open session of that type and excludes --name;
// otherwise --name selects an exact session. Ambiguity is an error, never a guess.
func resolveTargetSession(views []statusView, positional, name string) (string, error) {
	if positional != "" {
		matches := openSessionsOfType(views, positional)
		switch len(matches) {
		case 0:
			return "", fmt.Errorf("no open %q session", positional)
		case 1:
			return matches[0].ID, nil
		default:
			names := make([]string, len(matches))
			for i, m := range matches {
				names[i] = m.Name
			}
			return "", fmt.Errorf("%d open %q sessions (%s) — use --name to pick one", len(matches), positional, strings.Join(names, ", "))
		}
	}
	if name == "" {
		return "", fmt.Errorf("need a seat-type arg (e.g. grok) or --name")
	}
	for _, v := range views {
		if v.Name == name && v.TmuxAlive {
			return v.ID, nil
		}
	}
	return "", fmt.Errorf("no open session named %q", name)
}

// --- HTTP client to the local supervisor ---

type apiClient struct {
	base  string
	token string
	http  *http.Client
}

func newAPIClient(port int, token string) *apiClient {
	return &apiClient{
		base:  fmt.Sprintf("http://127.0.0.1:%d", port),
		token: token,
		http:  &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *apiClient) do(method, path string, body any) ([]byte, int, error) {
	var rdr io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		rdr = bytes.NewReader(buf)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", c.base)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("no finally server on %s — start one with `finally server`", c.base)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return data, resp.StatusCode, nil
}

func (c *apiClient) sessions() ([]statusView, error) {
	data, code, err := c.do("GET", "/sessions", nil)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, fmt.Errorf("list sessions failed: %s", strings.TrimSpace(string(data)))
	}
	var wrap struct {
		Sessions []statusView `json:"sessions"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return nil, err
	}
	return wrap.Sessions, nil
}

func (c *apiClient) create(name, cmd, cwd string, env map[string]string) (statusView, error) {
	body := map[string]any{"name": name, "cmd": cmd, "cwd": cwd}
	if len(env) > 0 {
		body["env"] = env
	}
	data, code, err := c.do("POST", "/sessions", body)
	if err != nil {
		return statusView{}, err
	}
	if code != 201 {
		return statusView{}, fmt.Errorf("create failed: %s", strings.TrimSpace(string(data)))
	}
	var v statusView
	if err := json.Unmarshal(data, &v); err != nil {
		return statusView{}, err
	}
	return v, nil
}

func (c *apiClient) prompt(id, content string) error {
	body := map[string]any{"text": content, "enter": true}
	data, code, err := c.do("POST", "/sessions/"+id+"/keys", body)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("prompt failed: %s", strings.TrimSpace(string(data)))
	}
	return nil
}

func (c *apiClient) delete(id string) error {
	data, code, err := c.do("DELETE", "/sessions/"+id, nil)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("stop failed: %s", strings.TrimSpace(string(data)))
	}
	return nil
}

// --- printing ---

func printSession(prefix string, v statusView) {
	fmt.Printf("%s%s  [%s]  %s/%s  %s\n", prefix, v.Name, v.ID, v.Status, v.Readiness, v.URL)
}

func printSessions(views []statusView) {
	for _, v := range views {
		printSession("  ", v)
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "finally: "+msg)
	os.Exit(1)
}

// --- subcommands ---

// runRunCommand implements `finally run <cmd> [--name N] [--new]`.
func runRunCommand(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	name := fs.String("name", "", "Session name (default <cmd>-<2 random chars>, e.g. grok-3K)")
	newSession := fs.Bool("new", false, "Always create a new session")
	envKeys := fs.StringSliceP("env", "e", nil, "Env var name(s) to forward from your shell into the agent (repeatable or comma-separated)")
	port := fs.IntP("port", "p", 8088, "Supervisor HTTP port")
	token := fs.StringP("token", "t", "", "Bearer token if the server requires one")
	fs.Parse(args)

	cmd := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if cmd == "" {
		fail("usage: finally run <cmd> [--name NAME] [--new]   (e.g. finally run grok)")
	}
	typ := seatType(cmd)

	client := newAPIClient(*port, *token)
	views, err := client.sessions()
	if err != nil {
		fail(err.Error())
	}
	existing := openSessionsOfType(views, typ)

	if !*newSession && len(existing) > 0 {
		fmt.Printf("%d open %q session(s):\n", len(existing), typ)
		printSessions(existing)
		fmt.Printf("(use --new to force another, or `finally prompt %s --content ...` to talk to it)\n", typ)
		return
	}

	sessionName := *name
	if sessionName == "" {
		sessionName = typ + "-" + randSuffix(2)
	}
	env, missing := resolveEnv(typ, *envKeys, os.Getenv)
	for _, k := range missing {
		fmt.Fprintf(os.Stderr, "finally: warning: $%s not set in your shell — not forwarded\n", k)
	}
	cwd, _ := os.Getwd()
	v, err := client.create(sessionName, cmd, cwd, env)
	if err != nil {
		fail(err.Error())
	}
	fmt.Println("created:")
	printSession("  ", v)
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		fmt.Printf("  forwarded env: %s\n", strings.Join(keys, ", "))
	}
}

// runPromptCommand implements `finally prompt [seat-type] --name N --content C`.
func runPromptCommand(args []string) {
	fs := flag.NewFlagSet("prompt", flag.ExitOnError)
	name := fs.String("name", "", "Exact session name to prompt")
	content := fs.String("content", "", "Prompt text to send (required)")
	port := fs.IntP("port", "p", 8088, "Supervisor HTTP port")
	token := fs.StringP("token", "t", "", "Bearer token if the server requires one")
	fs.Parse(args)

	positional := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if positional != "" && *name != "" {
		fail("pass either a seat-type arg (e.g. `finally prompt grok`) or --name, not both")
	}
	if *content == "" {
		fail("--content is required")
	}

	client := newAPIClient(*port, *token)
	views, err := client.sessions()
	if err != nil {
		fail(err.Error())
	}
	id, err := resolveTargetSession(views, positional, *name)
	if err != nil {
		fail(err.Error())
	}
	if err := client.prompt(id, *content); err != nil {
		fail(err.Error())
	}
	fmt.Printf("sent to %s\n", id)
}

// runStopCommand implements `finally stop [seat-type] --name N`. Same targeting
// as prompt: a seat-type positional stops the ONLY open session of that type and
// refuses if there are several; --name stops an exact session.
func runStopCommand(args []string) {
	fs := flag.NewFlagSet("stop", flag.ExitOnError)
	name := fs.String("name", "", "Exact session name to stop")
	port := fs.IntP("port", "p", 8088, "Supervisor HTTP port")
	token := fs.StringP("token", "t", "", "Bearer token if the server requires one")
	fs.Parse(args)

	positional := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if positional != "" && *name != "" {
		fail("pass either a seat-type arg (e.g. `finally stop grok`) or --name, not both")
	}

	client := newAPIClient(*port, *token)
	views, err := client.sessions()
	if err != nil {
		fail(err.Error())
	}
	id, err := resolveTargetSession(views, positional, *name)
	if err != nil {
		fail(err.Error())
	}
	if err := client.delete(id); err != nil {
		fail(err.Error())
	}
	fmt.Printf("stopped %s\n", id)
}

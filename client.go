package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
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

// serverStatus is the /status payload: every session plus server-level facts
// (the boot id and whether browser tabs are writable / interactive).
type serverStatus struct {
	Sessions []statusView `json:"sessions"`
	BootID   string       `json:"boot_id"`
	Writable bool         `json:"writable"`
}

func (c *apiClient) status() (serverStatus, error) {
	data, code, err := c.do("GET", "/status", nil)
	if err != nil {
		return serverStatus{}, err
	}
	if code != 200 {
		return serverStatus{}, fmt.Errorf("status failed: %s", strings.TrimSpace(string(data)))
	}
	var st serverStatus
	if err := json.Unmarshal(data, &st); err != nil {
		return serverStatus{}, err
	}
	return st, nil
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

// prompt sends content + Enter to a session. Unless noVerify is set, the server
// verifies the text landed in the pane and resends on drop; the returned attempt count
// is which try landed (>1 means an earlier send was silently dropped, e.g. codex's
// startup update-check refusing stdin).
func (c *apiClient) prompt(id, content string, noVerify bool) (int, error) {
	body := map[string]any{"text": content, "enter": true}
	if noVerify {
		body["no_verify"] = true
	}
	data, code, err := c.do("POST", "/sessions/"+id+"/keys", body)
	if err != nil {
		return 0, err
	}
	if code != 200 {
		return 0, fmt.Errorf("prompt failed: %s", strings.TrimSpace(string(data)))
	}
	var wrap struct {
		Attempts int `json:"attempts"`
	}
	json.Unmarshal(data, &wrap)
	return wrap.Attempts, nil
}

// capture fetches a session's current pane content. lines > 0 limits to the last N
// lines; history includes the scrollback. Both are passed as query params so the
// server does the tmux capture and trimming.
func (c *apiClient) capture(id string, lines int, history, ansi bool) (string, error) {
	q := url.Values{}
	if lines > 0 {
		q.Set("lines", strconv.Itoa(lines))
	}
	if history {
		q.Set("history", "true")
	}
	if ansi {
		q.Set("ansi", "true")
	}
	path := "/sessions/" + id + "/capture"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, code, err := c.do("GET", path, nil)
	if err != nil {
		return "", err
	}
	if code != 200 {
		return "", fmt.Errorf("capture failed: %s", strings.TrimSpace(string(data)))
	}
	var wrap struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return "", err
	}
	return wrap.Content, nil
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

// tmuxHandle is the exact `tmux -L <socket> ... -t <session>` coordinates for a
// session, rendered as tmux:<socket>:<session> so scripts can drive the pane
// without guessing. Empty when the view carries no tmux fields (e.g. a bare view).
func tmuxHandle(v statusView) string {
	if v.TmuxSession == "" {
		return ""
	}
	return fmt.Sprintf("tmux:%s:%s", v.TmuxSocket, v.TmuxSession)
}

func printSession(prefix string, v statusView) {
	line := fmt.Sprintf("%s%s  [%s]  %s/%s  %s", prefix, v.Name, v.ID, v.Status, v.Readiness, v.URL)
	if h := tmuxHandle(v); h != "" {
		line += "  " + h
	}
	fmt.Println(line)
}

func printSessions(views []statusView) {
	for _, v := range views {
		printSession("  ", v)
	}
}

// renderStatus formats the server status line (up, mode, boot id) followed by
// every session, for `finally status`. Called only after a successful fetch, so
// the server is known up.
func renderStatus(base string, st serverStatus) string {
	mode := "read-only"
	if st.Writable {
		mode = "interactive"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "finally server: up on %s  (%s, boot %s)\n", base, mode, st.BootID)
	if len(st.Sessions) == 0 {
		b.WriteString("  no sessions\n")
		return b.String()
	}
	fmt.Fprintf(&b, "  %d session(s):\n", len(st.Sessions))
	for _, v := range st.Sessions {
		fmt.Fprintf(&b, "  %s  [%s]  %s/%s  %s", v.Name, v.ID, v.Status, v.Readiness, v.URL)
		if h := tmuxHandle(v); h != "" {
			fmt.Fprintf(&b, "  %s", h)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "finally: "+msg)
	os.Exit(1)
}

// --- subcommands ---

// runRunCommand implements `finally run <cmd> [--name N] [--new]`.
func runRunCommand(args []string) {
	launchDir, _ := os.Getwd()
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	name := fs.String("name", "", "Session name (default <cmd>-<2 random chars>, e.g. grok-3K)")
	newSession := fs.Bool("new", false, "Always create a new session")
	dir := fs.StringP("dir", "d", launchDir, "Working directory the agent runs in (its cwd). Defaults to the folder finally was launched from")
	envKeys := fs.StringSliceP("env", "e", nil, "Env var name(s) to forward from your shell into the agent (repeatable or comma-separated)")
	port := fs.IntP("port", "p", 8088, "Supervisor HTTP port")
	token := fs.StringP("token", "t", "", "Bearer token if the server requires one")
	fs.Parse(args)

	cmd := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if cmd == "" {
		fail("usage: finally run <seat> [--name NAME] [--new]   (e.g. finally run grok)")
	}
	if strings.ContainsAny(cmd, " \t") {
		fail("finally run takes a bare seat name (e.g. `finally run grok`), not launch flags. Each agent runs in its own configured mode; for a custom launch command use the HTTP API directly.")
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
	v, err := client.create(sessionName, cmd, *dir, env)
	if err != nil {
		fail(err.Error())
	}
	fmt.Println("created:")
	printSession("  ", v)
	fmt.Printf("  cwd: %s\n", *dir)
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		fmt.Printf("  forwarded env: %s\n", strings.Join(keys, ", "))
	}
}

// runStatusCommand implements `finally status`: server status + every session.
func runStatusCommand(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	port := fs.IntP("port", "p", 8088, "Supervisor HTTP port")
	token := fs.StringP("token", "t", "", "Bearer token if the server requires one")
	jsonOut := fs.BoolP("json", "j", false, "Output raw JSON instead of the text summary")
	fs.Parse(args)

	client := newAPIClient(*port, *token)
	st, err := client.status()
	if err != nil {
		fail(err.Error())
	}
	if *jsonOut {
		buf, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(buf))
		return
	}
	fmt.Print(renderStatus(fmt.Sprintf("http://127.0.0.1:%d", *port), st))
}

// runPromptCommand implements `finally prompt [seat-type] --name N --content C`.
func runPromptCommand(args []string) {
	fs := flag.NewFlagSet("prompt", flag.ExitOnError)
	name := fs.String("name", "", "Exact session name to prompt")
	content := fs.String("content", "", "Prompt text to send (required)")
	noVerify := fs.Bool("no-verify", false, "Fire-and-forget: skip verify-after-send. Use for menu answers (e.g. --content 2) that don't echo as text")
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
	attempts, err := client.prompt(id, *content, *noVerify)
	if err != nil {
		fail(err.Error())
	}
	if attempts > 1 {
		fmt.Printf("sent to %s (attempt %d)\n", id, attempts)
	} else {
		fmt.Printf("sent to %s\n", id)
	}
}

// runCaptureCommand implements `finally capture [seat-type] --name N`. Same
// targeting as prompt: a seat-type positional captures the ONLY open session of
// that type and refuses if there are several; --name captures an exact session.
func runCaptureCommand(args []string) {
	fs := flag.NewFlagSet("capture", flag.ExitOnError)
	name := fs.String("name", "", "Exact session name to capture")
	lines := fs.IntP("lines", "n", 0, "Only the last N lines (default: full visible pane)")
	history := fs.Bool("history", false, "Include scrollback, not just the visible pane")
	ansi := fs.Bool("ansi", false, "Keep colour and dim attributes (tmux -e); dim text in the input box is a suggestion, not typing")
	port := fs.IntP("port", "p", 8088, "Supervisor HTTP port")
	token := fs.StringP("token", "t", "", "Bearer token if the server requires one")
	fs.Parse(args)

	positional := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if positional != "" && *name != "" {
		fail("pass either a seat-type arg (e.g. `finally capture grok`) or --name, not both")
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
	out, err := client.capture(id, *lines, *history, *ansi)
	if err != nil {
		fail(err.Error())
	}
	fmt.Print(out)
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

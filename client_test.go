package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	flag "github.com/spf13/pflag"
)

// finallyStub is an httptest finally server that records every request path and
// answers GET /status with statusBody.
type finallyStub struct {
	srv  *httptest.Server
	port int
	mu   sync.Mutex
	reqs []string
}

func newFinallyStub(t *testing.T, statusBody string, extra http.HandlerFunc) *finallyStub {
	t.Helper()
	fs := &finallyStub{}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		fs.reqs = append(fs.reqs, r.Method+" "+r.URL.Path)
		fs.mu.Unlock()
		if r.Method == "GET" && r.URL.Path == "/status" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(statusBody))
			return
		}
		if extra != nil {
			extra(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(fs.srv.Close)
	u, _ := url.Parse(fs.srv.URL)
	fs.port, _ = strconv.Atoi(u.Port())
	return fs
}

func (fs *finallyStub) requests() []string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return append([]string(nil), fs.reqs...)
}

func TestConnect_AcceptsMatchingInstance(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"chameleon","sessions":[{"id":"s1","name":"claude-3K"}],"boot_id":"b1","writable":true}`, nil)
	c, st, err := connect(target{Instance: "chameleon", Port: stub.port})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if c == nil || c.base != stub.srv.URL {
		t.Errorf("client base = %v, want %s", c, stub.srv.URL)
	}
	if st.Instance != "chameleon" || st.BootID != "b1" || len(st.Sessions) != 1 || st.Sessions[0].ID != "s1" {
		t.Errorf("status = %+v", st)
	}
}

func TestConnect_RefusesOtherInstance(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"chameleon","sessions":[],"boot_id":"b1","writable":true}`, nil)
	_, _, err := connect(target{Instance: "default", Port: stub.port})
	want := "127.0.0.1:" + strconv.Itoa(stub.port) + ` answers as finally instance "chameleon", not "default": refusing`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if got := stub.requests(); len(got) != 1 || got[0] != "GET /status" {
		t.Errorf("requests = %v, want exactly [GET /status]", got)
	}
}

func TestConnect_PreInstanceServerIsDefault(t *testing.T) {
	stub := newFinallyStub(t, `{"sessions":[],"boot_id":"old","writable":true}`, nil)
	_, st, err := connect(target{Instance: "default", Port: stub.port})
	if err != nil {
		t.Fatalf("pre-instance server must be accepted as default: %v", err)
	}
	if st.Instance != "default" {
		t.Errorf("st.Instance = %q, want default", st.Instance)
	}
	_, _, err = connect(target{Instance: "chameleon", Port: stub.port})
	if err == nil || !strings.Contains(err.Error(), `answers as finally instance "default", not "chameleon": refusing`) {
		t.Errorf("pre-instance server must be refused as chameleon, err = %v", err)
	}
}

func TestConnect_InvalidNameMakesNoRequest(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"default","sessions":[]}`, nil)
	_, _, err := connect(target{Instance: "Epi", Port: stub.port})
	if err == nil || !strings.Contains(err.Error(), `invalid finally instance "Epi"`) {
		t.Errorf("err = %v, want invalid finally instance", err)
	}
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("invalid name must make no request, got %v", got)
	}
}

func TestTargetPort_DerivedUnlessGiven(t *testing.T) {
	cases := []struct {
		t    target
		want int
	}{
		{target{Instance: "default"}, 8088},
		{target{Instance: "chameleon"}, 18029},
		{target{Instance: "chameleon", Port: 9999}, 9999},
		{target{Instance: "default", Port: 8098}, 8098},
	}
	for _, c := range cases {
		got, err := c.t.port()
		if err != nil || got != c.want {
			t.Errorf("%+v.port() = %d, %v; want %d", c.t, got, err, c.want)
		}
	}
	if _, err := (target{Instance: "a_b", Port: 9999}).port(); err == nil {
		t.Errorf("invalid name must be an error even with an explicit port")
	}
}

func TestAddTargetFlags_InstancePortToken(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	tg := addTargetFlags(fs)
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if *tg != (target{Instance: "default"}) {
		t.Errorf("defaults = %+v, want instance default, port 0, token empty", *tg)
	}
	fs = flag.NewFlagSet("x", flag.ContinueOnError)
	tg = addTargetFlags(fs)
	if err := fs.Parse([]string{"--instance", "chameleon", "-p", "18000", "-t", "tok"}); err != nil {
		t.Fatal(err)
	}
	if *tg != (target{Instance: "chameleon", Port: 18000, Token: "tok"}) {
		t.Errorf("parsed = %+v", *tg)
	}
	fs = flag.NewFlagSet("x", flag.ContinueOnError)
	tg = addTargetFlags(fs)
	if err := fs.Parse([]string{"--port", "1", "--token", "k"}); err != nil {
		t.Fatal(err)
	}
	if tg.Port != 1 || tg.Token != "k" {
		t.Errorf("long forms = %+v", *tg)
	}
}

func TestRenderStatus_ShowsInstance(t *testing.T) {
	out := renderStatus("http://127.0.0.1:18029", serverStatus{Instance: "chameleon", Writable: true, BootID: "abc"})
	want := "finally server: up on http://127.0.0.1:18029  (instance chameleon, interactive, boot abc)\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("status line = %q, want prefix %q", out, want)
	}
}

func TestRenderStatus_InteractiveWithSessions(t *testing.T) {
	st := serverStatus{
		Writable: true,
		BootID:   "Z6RdWdYe",
		Sessions: []statusView{
			{ID: "s1", Name: "claude-3K", Status: StatusReady, Readiness: ReadinessObserved, URL: "http://127.0.0.1:7681"},
			{ID: "s2", Name: "codex-fV", Status: StatusStarting, Readiness: ReadinessPending, URL: "http://127.0.0.1:7682"},
		},
	}
	out := renderStatus("http://127.0.0.1:8088", st)
	for _, want := range []string{"up on http://127.0.0.1:8088", "interactive", "Z6RdWdYe", "2 session", "claude-3K", "[s2]", "http://127.0.0.1:7682"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderStatus_ShowsTmuxTarget(t *testing.T) {
	st := serverStatus{
		Writable: true,
		BootID:   "abc",
		Sessions: []statusView{
			{ID: "s2", Name: "codex-Jz", Status: StatusReady, Readiness: ReadinessObserved, URL: "http://127.0.0.1:7682", TmuxSocket: "finally", TmuxSession: "finally-s2"},
		},
	}
	out := renderStatus("http://127.0.0.1:8088", st)
	if !strings.Contains(out, "tmux:finally:finally-s2") {
		t.Errorf("status must expose the exact tmux target:\n%s", out)
	}
}

func TestTmuxHandle_EmptyWhenNoSession(t *testing.T) {
	if h := tmuxHandle(statusView{ID: "s1"}); h != "" {
		t.Errorf("expected empty handle for view without tmux fields, got %q", h)
	}
	h := tmuxHandle(statusView{TmuxSocket: "finally", TmuxSession: "finally-s1"})
	if h != "tmux:finally:finally-s1" {
		t.Errorf("handle = %q, want tmux:finally:finally-s1", h)
	}
}

func TestRenderStatus_ReadOnlyMode(t *testing.T) {
	out := renderStatus("http://127.0.0.1:8088", serverStatus{Writable: false, BootID: "abc"})
	if !strings.Contains(out, "read-only") {
		t.Errorf("expected read-only mode label:\n%s", out)
	}
	if strings.Contains(out, "interactive") {
		t.Errorf("read-only server must not claim interactive:\n%s", out)
	}
}

func TestRenderStatus_NoSessions(t *testing.T) {
	out := renderStatus("http://127.0.0.1:8088", serverStatus{Writable: true, BootID: "abc"})
	if !strings.Contains(out, "no sessions") {
		t.Errorf("expected 'no sessions' when empty:\n%s", out)
	}
}

func TestRandSuffix_LengthAndAlphabet(t *testing.T) {
	for i := 0; i < 50; i++ {
		s := randSuffix(2)
		if len(s) != 2 {
			t.Fatalf("len = %d, want 2", len(s))
		}
		for _, c := range s {
			if !strings.ContainsRune(suffixAlphabet, c) {
				t.Fatalf("char %q not in alphabet", c)
			}
		}
	}
}

func TestSeatType(t *testing.T) {
	cases := map[string]string{
		"grok":                  "grok",
		"grok --always-approve": "grok",
		"codex -s read-only":    "codex",
		"":                      "",
		"   ":                   "",
	}
	for in, want := range cases {
		if got := seatType(in); got != want {
			t.Errorf("seatType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOpenSessionsOfType_FiltersAliveAndType(t *testing.T) {
	views := []statusView{
		{ID: "s1", Name: "grok-3K", Cmd: "grok", TmuxAlive: true},
		{ID: "s2", Name: "grok-fV", Cmd: "grok --always-approve", TmuxAlive: true},
		{ID: "s3", Name: "codex-aa", Cmd: "codex", TmuxAlive: true},
		{ID: "s4", Name: "grok-dead", Cmd: "grok", TmuxAlive: false},
	}
	got := openSessionsOfType(views, "grok")
	if len(got) != 2 {
		t.Fatalf("got %d grok sessions, want 2 (alive only)", len(got))
	}
}

func TestResolvePromptTarget_PositionalUnique(t *testing.T) {
	views := []statusView{
		{ID: "s1", Name: "grok-3K", Cmd: "grok", TmuxAlive: true},
		{ID: "s2", Name: "codex-aa", Cmd: "codex", TmuxAlive: true},
	}
	id, err := resolveTargetSession(views, "grok", "")
	if err != nil || id != "s1" {
		t.Fatalf("got (%q,%v), want (s1,nil)", id, err)
	}
}

func TestResolvePromptTarget_PositionalAmbiguousFails(t *testing.T) {
	views := []statusView{
		{ID: "s1", Name: "grok-3K", Cmd: "grok", TmuxAlive: true},
		{ID: "s2", Name: "grok-fV", Cmd: "grok", TmuxAlive: true},
	}
	if _, err := resolveTargetSession(views, "grok", ""); err == nil {
		t.Fatal("expected error for multiple grok sessions")
	}
}

func TestResolvePromptTarget_PositionalNoneFails(t *testing.T) {
	views := []statusView{{ID: "s1", Name: "codex-aa", Cmd: "codex", TmuxAlive: true}}
	if _, err := resolveTargetSession(views, "grok", ""); err == nil {
		t.Fatal("expected error for no grok session")
	}
}

func TestResolvePromptTarget_ByName(t *testing.T) {
	views := []statusView{
		{ID: "s1", Name: "grok-3K", Cmd: "grok", TmuxAlive: true},
		{ID: "s2", Name: "grok-fV", Cmd: "grok", TmuxAlive: true},
	}
	id, err := resolveTargetSession(views, "", "grok-fV")
	if err != nil || id != "s2" {
		t.Fatalf("got (%q,%v), want (s2,nil)", id, err)
	}
}

func TestResolvePromptTarget_NameNotFoundFails(t *testing.T) {
	views := []statusView{{ID: "s1", Name: "grok-3K", Cmd: "grok", TmuxAlive: true}}
	if _, err := resolveTargetSession(views, "", "nope"); err == nil {
		t.Fatal("expected error for unknown name")
	}
}

func TestResolvePromptTarget_NeitherFails(t *testing.T) {
	views := []statusView{{ID: "s1", Name: "grok-3K", Cmd: "grok", TmuxAlive: true}}
	if _, err := resolveTargetSession(views, "", ""); err == nil {
		t.Fatal("expected error when neither positional nor name given")
	}
}

func fakeEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestResolveEnv_OpencodeDefaultForwarded(t *testing.T) {
	env, missing := resolveEnv("opencode", nil, fakeEnv(map[string]string{"EUROUTER_API_KEY": "sk-123"}))
	if env["EUROUTER_API_KEY"] != "sk-123" {
		t.Errorf("opencode default EUROUTER_API_KEY not forwarded: %v", env)
	}
	if len(missing) != 0 {
		t.Errorf("unexpected missing: %v", missing)
	}
}

func TestResolveEnv_MissingReportedNotForwarded(t *testing.T) {
	env, missing := resolveEnv("opencode", nil, fakeEnv(map[string]string{}))
	if len(env) != 0 {
		t.Errorf("absent key must not be forwarded: %v", env)
	}
	if len(missing) != 1 || missing[0] != "EUROUTER_API_KEY" {
		t.Errorf("missing should list EUROUTER_API_KEY, got %v", missing)
	}
}

func TestResolveEnv_ExtraKeysAndDedup(t *testing.T) {
	getenv := fakeEnv(map[string]string{"EUROUTER_API_KEY": "a", "FOO": "b"})
	env, missing := resolveEnv("opencode", []string{"FOO", "EUROUTER_API_KEY", "  "}, getenv)
	if env["FOO"] != "b" || env["EUROUTER_API_KEY"] != "a" {
		t.Errorf("extra key not forwarded / default lost: %v", env)
	}
	if len(env) != 2 {
		t.Errorf("dedup failed, want 2 keys, got %d: %v", len(env), env)
	}
	if len(missing) != 0 {
		t.Errorf("unexpected missing: %v", missing)
	}
}

func TestResolveEnv_NoDefaultsForUnknownSeat(t *testing.T) {
	env, _ := resolveEnv("grok", nil, fakeEnv(map[string]string{"EUROUTER_API_KEY": "x"}))
	if len(env) != 0 {
		t.Errorf("grok has no default env, want empty, got %v", env)
	}
}

// --- stop-server ---

func TestStopServer_PostsInstanceThenWaitsUntilGone(t *testing.T) {
	var (
		mu          sync.Mutex
		reqs        []string
		shutdownReq string
		srv         *httptest.Server
	)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		reqs = append(reqs, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == "POST" && r.URL.Path == "/shutdown":
			shutdownReq = string(body)
			w.Write([]byte(`{"stopping":true,"instance":"chameleon"}`))
		case r.Method == "GET" && r.URL.Path == "/status":
			polls := 0
			for _, q := range reqs {
				if q == "GET /status" {
					polls++
				}
			}
			if polls == 2 { // answer twice after the POST, then go away
				go srv.Close()
			}
			w.Write([]byte(`{"instance":"chameleon","sessions":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	mu.Lock()
	srv = s
	mu.Unlock()
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	port, _ := strconv.Atoi(u.Port())

	if err := stopServer(newAPIClient(port, ""), "chameleon", 200, 10*time.Millisecond); err != nil {
		t.Fatalf("stopServer: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if shutdownReq != `{"instance":"chameleon"}` {
		t.Errorf("shutdown body = %q", shutdownReq)
	}
	if len(reqs) < 3 || reqs[0] != "POST /shutdown" || reqs[1] != "GET /status" || reqs[2] != "GET /status" {
		t.Errorf("requests = %v, want POST /shutdown then polls of GET /status until gone", reqs)
	}
}

func TestStopServer_StillAnsweringIsAnError(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"chameleon","sessions":[]}`, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"stopping":true,"instance":"chameleon"}`))
	})
	err := stopServer(newAPIClient(stub.port, ""), "chameleon", 3, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "still answers") {
		t.Errorf("err = %v, want still answers", err)
	}
}

func TestStopServer_ConflictIsAnError(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"a","sessions":[]}`, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":"this is finally instance \"a\", not \"b\""}`))
	})
	err := stopServer(newAPIClient(stub.port, ""), "b", 3, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), `this is finally instance "a", not "b"`) {
		t.Errorf("err = %v, want the 409 quoted", err)
	}
	if got := stub.requests(); len(got) != 1 || got[0] != "POST /shutdown" {
		t.Errorf("requests = %v, want only the POST (no polling after a refusal)", got)
	}
}

func TestStopServer_PreInstanceServerSaysStopByPid(t *testing.T) {
	stub := newFinallyStub(t, `{"sessions":[]}`, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	})
	err := stopServer(newAPIClient(stub.port, ""), "default", 3, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "does not support stop-server (HTTP 405): it predates instances; stop it by pid") {
		t.Errorf("err = %v, want stop-by-pid advice", err)
	}
}

func TestStopServerCmd_RequiresInstance(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"default","sessions":[]}`, nil)
	var out strings.Builder
	err := stopServerCmd([]string{"-p", strconv.Itoa(stub.port), "--apply"}, &out)
	if err == nil || !strings.Contains(err.Error(), "--instance") {
		t.Errorf("err = %v, want a refusal naming --instance", err)
	}
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("refusal must make no request, got %v", got)
	}
}

func TestStopServerCmd_DryRunPostsNothing(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"chameleon","sessions":[]}`, nil)
	var out strings.Builder
	if err := stopServerCmd([]string{"--instance", "chameleon", "-p", strconv.Itoa(stub.port)}, &out); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	lines := strings.Split(out.String(), "\n")
	if lines[0] != "mode: DRY-RUN (pass --apply to execute)" {
		t.Errorf("first line = %q", lines[0])
	}
	want := "would: POST http://127.0.0.1:" + strconv.Itoa(stub.port) + `/shutdown {"instance":"chameleon"}`
	if !strings.Contains(out.String(), want) || !strings.Contains(out.String(), "(mirrors detached, agents keep running)") {
		t.Errorf("output missing %q:\n%s", want, out.String())
	}
	if got := stub.requests(); len(got) != 1 || got[0] != "GET /status" {
		t.Errorf("dry run requests = %v, want only GET /status", got)
	}
}

func TestStopServerCmd_RefusesOtherInstance(t *testing.T) {
	stub := newFinallyStub(t, `{"sessions":[]}`, nil)
	var out strings.Builder
	err := stopServerCmd([]string{"--instance", "chameleon", "-p", strconv.Itoa(stub.port), "--apply"}, &out)
	if err == nil || !strings.Contains(err.Error(), `answers as finally instance "default", not "chameleon": refusing`) {
		t.Errorf("err = %v, want mismatch refusal", err)
	}
	if got := stub.requests(); len(got) != 1 || got[0] != "GET /status" {
		t.Errorf("requests = %v, want only GET /status", got)
	}
}

func TestStopServerCmd_ApplyStopsAndSaysSo(t *testing.T) {
	stubs := make(chan *finallyStub, 1)
	stub := newFinallyStub(t, `{"instance":"chameleon","sessions":[]}`, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"stopping":true,"instance":"chameleon"}`))
		self := <-stubs
		go self.srv.Close()
	})
	stubs <- stub
	var out strings.Builder
	if err := stopServerCmd([]string{"--instance", "chameleon", "-p", strconv.Itoa(stub.port), "--apply"}, &out); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if out.String() != "mode: APPLY\nstopped finally instance chameleon\n" {
		t.Errorf("output = %q", out.String())
	}
}

func TestStopServerCmd_NothingAnsweringIsNotAnError(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(gone.URL)
	port := u.Port()
	gone.Close()
	for _, args := range [][]string{
		{"--instance", "itest-none", "--port", port},
		{"--instance", "itest-none", "--port", port, "--apply"},
	} {
		var out strings.Builder
		if err := stopServerCmd(args, &out); err != nil {
			t.Errorf("%v: err = %v, want nil", args, err)
		}
		want := "finally instance itest-none: nothing answers on 127.0.0.1:" + port + "; nothing to stop\n"
		if !strings.HasSuffix(out.String(), want) {
			t.Errorf("%v: output = %q, want suffix %q", args, out.String(), want)
		}
	}
}

// The "start one" hint names the instance: a bare `finally server` starts default.
func TestConnect_NothingAnsweringHintNamesInstance(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(gone.URL)
	port, _ := strconv.Atoi(u.Port())
	gone.Close()
	cases := map[string]string{
		"chameleon": "no finally server on http://127.0.0.1:" + u.Port() + " — start one with `finally server --instance chameleon`",
		"default":   "no finally server on http://127.0.0.1:" + u.Port() + " — start one with `finally server`",
	}
	for inst, want := range cases {
		_, _, err := connect(target{Instance: inst, Port: port})
		if err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", inst, err, want)
		}
	}
}

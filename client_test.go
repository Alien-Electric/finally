package main

import (
	"strings"
	"testing"
)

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

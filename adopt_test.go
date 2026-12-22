package main

import (
	"strings"
	"testing"
)

func runCallsWith(fc *FakeCommander, name string, parts ...string) []RunCall {
	var out []RunCall
	for _, c := range fc.RunCalls {
		if c.Name != name {
			continue
		}
		joined := strings.Join(c.Args, " ")
		ok := true
		for _, p := range parts {
			if !strings.Contains(joined, p) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, c)
		}
	}
	return out
}

func TestTmuxSetOptionArgs_ExactTargetUserOption(t *testing.T) {
	got := strings.Join(tmuxSetOptionArgs("finally", "finally-s3", "@finally_cmd", "grok"), " ")
	want := "-L finally set-option -t finally-s3 @finally_cmd grok"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestTmuxShowOptionArgs_ValueOnly(t *testing.T) {
	got := strings.Join(tmuxShowOptionArgs("finally", "finally-s3", "@finally_port"), " ")
	want := "-L finally show-options -v -t finally-s3 @finally_port"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestCreate_StampsSessionOptions(t *testing.T) {
	sup, fc := newFakeSupervisor()
	_, err := sup.Create("grok-fV", "grok --flag", "/work/repo", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	want := map[string]string{
		"@finally_name":    "grok-fV",
		"@finally_cmd":     "grok --flag",
		"@finally_cwd":     "/work/repo",
		"@finally_port":    "7681",
		"@finally_created": fc.Now().Format("2006-01-02T15:04:05Z07:00"),
	}
	for key, val := range want {
		calls := runCallsWith(fc, "tmux", "set-option -t finally-s1 "+key+" "+val)
		if len(calls) != 1 {
			t.Errorf("expected one set-option for %s=%q, got %d", key, val, len(calls))
		}
	}
}

func TestAdopt_NoTmuxServer_StartsEmpty(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Exit: 1, Stderr: "no server running on /tmp/tmux-501/finally"}
	n, err := sup.Adopt()
	if err != nil {
		t.Fatalf("adopt returned error: %v", err)
	}
	if n != 0 || len(sup.List()) != 0 {
		t.Fatalf("expected zero sessions, got n=%d list=%d", n, len(sup.List()))
	}
}

func stampedSession(fc *FakeCommander, id, name, cmd, cwd, port string) {
	s := "finally-" + id
	fc.RunResults["tmux -L finally show-options -v -t "+s+" @finally_name"] = RunCallResult{Stdout: name + "\n"}
	fc.RunResults["tmux -L finally show-options -v -t "+s+" @finally_cmd"] = RunCallResult{Stdout: cmd + "\n"}
	fc.RunResults["tmux -L finally show-options -v -t "+s+" @finally_cwd"] = RunCallResult{Stdout: cwd + "\n"}
	fc.RunResults["tmux -L finally show-options -v -t "+s+" @finally_port"] = RunCallResult{Stdout: port + "\n"}
	fc.RunResults["tmux -L finally show-options -v -t "+s+" @finally_created"] = RunCallResult{Stdout: "2026-10-30T07:40:00+02:00\n"}
}

func TestAdopt_RebuildsRegistryFromOptions(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\nfinally-s3\n"}
	stampedSession(fc, "s1", "claude-3K", "claude", "/repo/a", "7681")
	stampedSession(fc, "s3", "grok-fV", "grok --x", "/repo/b", "7683")

	n, err := sup.Adopt()
	if err != nil {
		t.Fatalf("adopt failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 adopted, got %d", n)
	}
	s1, ok := sup.Get("s1")
	if !ok || s1.Name != "claude-3K" || s1.Cmd != "claude" || s1.Cwd != "/repo/a" || s1.Port != 7681 {
		t.Fatalf("s1 not rebuilt from options: %+v", s1)
	}
	s3, ok := sup.Get("s3")
	if !ok || s3.Name != "grok-fV" || s3.Cmd != "grok --x" || s3.Port != 7683 {
		t.Fatalf("s3 not rebuilt from options: %+v", s3)
	}
	if s1.CreatedAt.IsZero() || s1.CreatedAt.Year() != 2026 {
		t.Errorf("expected created stamp restored, got %v", s1.CreatedAt)
	}
	if len(fc.Spawned) != 2 {
		t.Errorf("expected a fresh ttyd mirror per adopted session, got %d spawns", len(fc.Spawned))
	}
	if s1.ttyd == nil || !s1.ttyd.Alive() {
		t.Error("adopted session must have a live ttyd mirror")
	}
	if s1.Status.IsTerminal() || s3.Status.IsTerminal() {
		t.Error("adopted sessions must not be terminal")
	}
}

func TestAdopt_NextIDContinuesAfterHighest(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s7\n"}
	stampedSession(fc, "s7", "x", "sh", "", "7690")
	if _, err := sup.Adopt(); err != nil {
		t.Fatal(err)
	}
	s, err := sup.Create("new", "echo hi", "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "s8" {
		t.Errorf("expected next id s8 after adopting s7, got %s", s.ID)
	}
}

func TestAdopt_UnlabeledSession_KeptNotKilled(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s2\n"}
	n, err := sup.Adopt()
	if err != nil {
		t.Fatalf("adopt failed: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected the unlabeled session adopted, got %d", n)
	}
	s, ok := sup.Get("s2")
	if !ok || s.Name != "finally-s2" || s.Cmd != "?" {
		t.Fatalf("unlabeled session should be adopted with placeholder identity, got %+v", s)
	}
	if s.Port < 7681 || s.Port > 7780 {
		t.Errorf("unlabeled session must get a port from the range, got %d", s.Port)
	}
	if len(runCallsWith(fc, "tmux", "kill-session")) != 0 {
		t.Error("adopt must never kill a session")
	}
}

func TestAdopt_IgnoresForeignSessionNames(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "scratch\nfinally-s1\nfinally-cleanup-99\n"}
	stampedSession(fc, "s1", "a", "sh", "", "7681")
	n, _ := sup.Adopt()
	if n != 1 || len(sup.List()) != 1 {
		t.Fatalf("expected only finally-sN sessions adopted, got %d", n)
	}
}

func TestAdopt_PortTakenFallsBackToFree(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "a", "sh", "", "7681")
	fc.Ports[7681] = false
	n, err := sup.Adopt()
	if err != nil || n != 1 {
		t.Fatalf("expected adoption despite occupied stamped port, n=%d err=%v", n, err)
	}
	s, _ := sup.Get("s1")
	if s.Port == 7681 {
		t.Errorf("expected a free port instead of the occupied stamped one")
	}
}

func TestAdopt_SweepsStaleTtydOnStampedPort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "a", "sh", "", "7681")
	fc.RunResults["lsof -ti tcp:7681 -sTCP:LISTEN"] = RunCallResult{Stdout: "4242\n"}
	fc.RunResults["ps -ww -o command= -p 4242"] = RunCallResult{Stdout: "/opt/homebrew/bin/" + psView(ttydSpawnArgs(sup.socketPath, 7681, "finally-s1", true)) + "\n"}
	fc.RunResults["kill -TERM 4242"] = RunCallResult{}
	sup.Adopt()
	if len(runCallsWith(fc, "kill", "-TERM 4242")) != 1 {
		t.Error("expected the stale ttyd on the stamped port to be terminated")
	}
	if len(runCallsWith(fc, "pkill")) != 0 {
		t.Error("adopt must not pattern-kill across the namespace")
	}
}

func TestAdopt_LeavesForeignListenerAlone(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "a", "sh", "", "7681")
	fc.RunResults["lsof -ti tcp:7681 -sTCP:LISTEN"] = RunCallResult{Stdout: "4343\n"}
	fc.RunResults["ps -ww -o command= -p 4343"] = RunCallResult{Stdout: "node server.js\n"}
	sup.Adopt()
	if len(runCallsWith(fc, "kill")) != 0 {
		t.Error("a non-ttyd process on the stamped port must never be killed")
	}
}

// Another server's live mirror (socket `finally` under its own TMUX_TMPDIR, attached by
// name) sits on our stamped port: it is a ttyd, but not ours, so it must survive.
func TestAdopt_SweepSparesAnotherInstancesTtyd(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "a", "sh", "", "7681")
	fc.RunResults["lsof -ti tcp:7681 -sTCP:LISTEN"] = RunCallResult{Stdout: "5555\n"}
	// comm= is what the pre-instance sweep read: by name it is a ttyd, which is why it killed it.
	fc.RunResults["ps -o comm= -p 5555"] = RunCallResult{Stdout: "/opt/homebrew/bin/ttyd\n"}
	fc.RunResults["ps -ww -o command= -p 5555"] = RunCallResult{Stdout: `ttyd -i 127.0.0.1 -p 7881 -t fontSize 13 -t theme {"background":"#000000"} -t macOptionClickForcesSelection true -W tmux -L finally` + "\n"}
	fc.RunResults["kill -TERM 5555"] = RunCallResult{}
	fc.Ports[7681] = false
	n, _ := sup.Adopt()
	if len(runCallsWith(fc, "kill")) != 0 {
		t.Errorf("another instance's ttyd must never be killed: %v", runCallsWith(fc, "kill"))
	}
	s, ok := sup.Get("s1")
	if n != 1 || !ok || s.Port == 7681 {
		t.Errorf("session must be adopted on another port, n=%d s=%+v", n, s)
	}
}

func TestDetach_StopsMirrorsLeavesTmux(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	setupSession(fc, sup, t, "s2")
	s1, _ := sup.Get("s1")
	proc := s1.ttyd
	sup.Detach()
	if proc.Alive() {
		t.Error("detach must terminate ttyd mirrors")
	}
	if len(runCallsWith(fc, "tmux", "kill-session")) != 0 {
		t.Error("detach must not kill tmux sessions")
	}
	if len(runCallsWith(fc, "tmux", "kill-server")) != 0 {
		t.Error("detach must not kill the tmux server")
	}
}

func TestKillAll_StillKillsTmux(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	sup.KillAll()
	if len(runCallsWith(fc, "tmux", "kill-session -t =finally-s1")) != 1 {
		t.Error("explicit KillAll must still kill the tmux session")
	}
}

func TestAdopt_AppliesServerOptionsToRunningServer(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "claude-3K", "claude", "/repo/a", "7681")
	if _, err := sup.Adopt(); err != nil {
		t.Fatalf("adopt failed: %v", err)
	}
	if len(runCallsWith(fc, "tmux", "set-option -g mouse on")) != 1 {
		t.Errorf("adopt must turn mouse on for the running server once: %v", fc.RunCalls)
	}
}

func TestAdopt_NoTmuxServer_DoesNotStartOne(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Exit: 1, Stderr: "no server running"}
	if _, err := sup.Adopt(); err != nil {
		t.Fatalf("adopt returned error: %v", err)
	}
	if len(runCallsWith(fc, "tmux", "start-server")) != 0 {
		t.Errorf("adopt must not start a tmux server when none runs: %v", fc.RunCalls)
	}
}

// A restarted server adopts a running pi seat: it reads readiness the same way
// as for a freshly created one.
func TestAdopt_PiSeatReadinessObservedOnItsInputBox(t *testing.T) {
	sup, fc := newReadinessSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "pi-EF", "pi --provider x", "/repo/a", "7681")
	fc.RunResults["tmux -L finally capture-pane -p -t =finally-s1:0.0"] = RunCallResult{Stdout: piReadyScreen}
	if n, err := sup.Adopt(); err != nil || n != 1 {
		t.Fatalf("adopt: n=%d err=%v", n, err)
	}
	if got := awaitReadiness(sup, "s1"); got != ReadinessObserved {
		t.Errorf("an adopted pi seat showing its input box must be observed ready, got %s", got)
	}
}

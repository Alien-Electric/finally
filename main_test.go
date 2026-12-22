package main

import (
	"bytes"
	"net"
	"strings"
	"testing"
)

func TestRequireInstance_CleanupAndCleanupStale(t *testing.T) {
	cases := []struct {
		mode               string
		cleanupStale, give bool
		wantErr            string
	}{
		{"cleanup", false, false, "finally cleanup needs --instance <name> (default is the legacy socket)"},
		{"serve", true, false, "finally server --cleanup-stale needs --instance <name> (default is the legacy socket)"},
		{"serve", false, false, ""},
		{"cleanup", false, true, ""},
		{"serve", true, true, ""},
		{"check", false, false, ""},
	}
	for _, c := range cases {
		err := requireInstance(c.mode, c.cleanupStale, c.give)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.wantErr {
			t.Errorf("requireInstance(%s, cleanupStale=%v, given=%v) = %q, want %q", c.mode, c.cleanupStale, c.give, got, c.wantErr)
		}
	}
}

func TestServerInstance_DerivesAndFlagsOverride(t *testing.T) {
	none := func(string) bool { return false }
	ic, err := serverInstance("chameleon", none, 8088, 7681, 100)
	if err != nil || ic != (instanceConfig{Name: "chameleon", Socket: "finally-chameleon", Port: 18029, PortBase: 20725, PortCount: 25}) {
		t.Errorf("chameleon must derive its socket and ports, got %+v err=%v", ic, err)
	}
	ic, err = serverInstance("", none, 8088, 7681, 100)
	if err != nil || ic != (instanceConfig{Name: "default", Socket: "finally", Port: 8088, PortBase: 7681, PortCount: 100}) {
		t.Errorf("no --instance must be the legacy default, got %+v err=%v", ic, err)
	}
	given := func(f string) bool { return f == "port" || f == "port-base" || f == "port-count" }
	ic, err = serverInstance("chameleon", given, 8098, 7881, 5)
	if err != nil || ic.Port != 8098 || ic.PortBase != 7881 || ic.PortCount != 5 || ic.Socket != "finally-chameleon" {
		t.Errorf("given port flags must win over derived ports, got %+v err=%v", ic, err)
	}
	onlyPort := func(f string) bool { return f == "port" }
	ic, _ = serverInstance("chameleon", onlyPort, 8098, 7681, 100)
	if ic.Port != 8098 || ic.PortBase != 20725 || ic.PortCount != 25 {
		t.Errorf("-p alone must not override the derived mirror range, got %+v", ic)
	}
	if _, err := serverInstance("Epi_states", none, 8088, 7681, 100); err == nil {
		t.Error("an invalid instance name must be refused")
	}
}

// `--instance ""` (an unset shell variable) counts as given: it must be refused,
// never fall back to `default`, or cleanup --apply hits the legacy socket.
func TestServerInstance_ExplicitEmptyIsInvalid(t *testing.T) {
	given := func(f string) bool { return f == "instance" }
	ic, err := serverInstance("", given, 8088, 7681, 100)
	if err == nil || err.Error() != `invalid finally instance "": use 1-32 of [a-z0-9-]` {
		t.Errorf("explicit empty instance must be invalid, got %+v err=%v", ic, err)
	}
}

func TestHelpText_ExcludesAPIReference(t *testing.T) {
	help := helpText()
	if !strings.Contains(help, "PRECONDITIONS") {
		t.Error("help should keep the CLI section (PRECONDITIONS)")
	}
	for _, leak := range []string{"~~~|||~~~", "HTTP API", "curl -X POST", "POST   /sessions"} {
		if strings.Contains(help, leak) {
			t.Errorf("help leaked API content: %q", leak)
		}
	}
	if !strings.Contains(usageText, "HTTP API") {
		t.Error("USAGE.md must still document the HTTP API below the separator")
	}
}

func TestResolveWritable_InteractiveIsDefault(t *testing.T) {
	cases := []struct {
		name        string
		interactive bool
		readOnly    bool
		want        bool
	}{
		{"default: interactive on, read-only off -> writable", true, false, true},
		{"--read-only overrides interactive", true, true, false},
		{"--interactive=false -> watch-only", false, false, false},
		{"both off/on flags -> watch-only", false, true, false},
	}
	for _, c := range cases {
		if got := resolveWritable(c.interactive, c.readOnly); got != c.want {
			t.Errorf("%s: resolveWritable(%v,%v)=%v want %v", c.name, c.interactive, c.readOnly, got, c.want)
		}
	}
}

func TestRunCheck_WritesJSON(t *testing.T) {
	fc := &FakeCommander{
		LookPaths: map[string]string{
			"tmux":     "/usr/local/bin/tmux",
			"ttyd":     "/usr/local/bin/ttyd",
			"claude":   "/usr/local/bin/claude",
			"codex":    "/usr/local/bin/codex",
			"agy":      "/usr/local/bin/agy",
			"opencode": "/usr/local/bin/opencode",
		},
		RunResults: map[string]RunCallResult{
			"tmux --version":     {Stdout: "tmux 3.5", Exit: 0},
			"ttyd --version":     {Stdout: "ttyd 1.7.3", Exit: 0},
			"claude --version":   {Stdout: "claude 2.0", Exit: 0},
			"codex --version":    {Stdout: "codex 1.0", Exit: 0},
			"agy --version":      {Stdout: "agy 0.5", Exit: 0},
			"opencode --version": {Stdout: "opencode 0.9", Exit: 0},
		},
	}
	var buf bytes.Buffer
	runCheck(fc, &buf, true)
	out := buf.String()
	if len(out) == 0 {
		t.Error("expected json output")
	}
}

func TestRunCheck_ReportsPi(t *testing.T) {
	fc := &FakeCommander{
		LookPaths:  map[string]string{"pi": "/opt/homebrew/bin/pi"},
		RunResults: map[string]RunCallResult{"pi --version": {Stdout: "1.10.0\n", Exit: 0}},
	}
	var buf bytes.Buffer
	runCheck(fc, &buf, false)
	if !strings.Contains(buf.String(), "✅ pi (pi): 1.10.0 — /opt/homebrew/bin/pi") {
		t.Errorf("check must report pi as healthy with its version and path:\n%s", buf.String())
	}
}

// cleanupFake answers `ps` with our mirror (pid 4242, attached to path), another server's,
// a legacy `-L finally` one and another instance's `-S …/finally-x` mirror.
func cleanupFake(path string) *FakeCommander {
	ours := psView(ttydSpawnArgs(path, 7681, "finally-s1", true))
	other := psView(ttydSpawnArgs("/tmp/tmux-501/finally-x", 20725, "finally-s1", true))
	otherServer := `ttyd -i 127.0.0.1 -p 7881 -t fontSize 13 -t theme {"background":"#000000"} -t macOptionClickForcesSelection true -W tmux -L finally`
	legacy := `ttyd -i 127.0.0.1 -p 7683 -t fontSize 13 -t theme {"background":"#000000"} -t macOptionClickForcesSelection true -W tmux -L finally`
	return &FakeCommander{RunResults: map[string]RunCallResult{
		"ps -ww -axo pid=,command=": {Stdout: "  4242 " + ours + "\n  7881 " + otherServer + "\n 15074 " + legacy + "\n  5151 " + other + "\n"},
		"kill -TERM 4242":           {},
	}}
}

func TestRunCleanup_KillsOnlyThisInstancesMirrors(t *testing.T) {
	path := "/tmp/tmux-501/finally"
	fc := cleanupFake(path)
	runCleanup(fc, "finally", ownMirrors(fc, path))
	kills := runCallsWith(fc, "kill")
	if len(kills) != 1 || strings.Join(kills[0].Args, " ") != "-TERM 4242" {
		t.Errorf("expected exactly kill -TERM 4242, got %v", kills)
	}
	if len(runCallsWith(fc, "tmux", "-L finally kill-server")) != 1 {
		t.Errorf("expected tmux -L finally kill-server once: %v", fc.RunCalls)
	}
}

func TestRunCleanup_NeverPatternKills(t *testing.T) {
	path := "/tmp/tmux-501/finally"
	fc := cleanupFake(path)
	runCleanup(fc, "finally", ownMirrors(fc, path))
	if err := runCleanupCommand(fc, &bytes.Buffer{}, instanceConfig{Name: "default", Socket: "finally"}, path, true); err != nil {
		t.Fatalf("cleanup apply: %v", err)
	}
	for _, c := range fc.RunCalls {
		if c.Name == "pkill" || c.Name == "killall" {
			t.Errorf("cleanup must never pattern-kill: %s %v", c.Name, c.Args)
		}
	}
}

func TestCleanupCommand_DryRunTouchesNothing(t *testing.T) {
	path := "/tmp/tmux-501/finally"
	fc := cleanupFake(path)
	var out bytes.Buffer
	if err := runCleanupCommand(fc, &out, instanceConfig{Name: "default", Socket: "finally"}, path, false); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	lines := strings.Split(out.String(), "\n")
	if lines[0] != "mode: DRY-RUN (pass --apply to execute)" {
		t.Errorf("first line must announce dry-run, got %q", lines[0])
	}
	for _, want := range []string{
		"would: tmux -L finally kill-server   (socket " + path + ")",
		"would: kill -TERM 4242   # ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry run must print %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "7881") || strings.Contains(out.String(), "15074") {
		t.Errorf("dry run must list only this instance's mirrors:\n%s", out.String())
	}
	if len(fc.RunCalls) != 1 || fc.RunCalls[0].Name != "ps" {
		t.Errorf("dry run may only read ps, ran: %v", fc.RunCalls)
	}
}

func TestCleanupCommand_ApplyScopesToInstance(t *testing.T) {
	path := "/tmp/tmux-501/finally-x"
	fc := cleanupFake("/tmp/tmux-501/finally")
	var out bytes.Buffer
	if err := runCleanupCommand(fc, &out, instanceConfig{Name: "x", Socket: "finally-x"}, path, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if first := strings.SplitN(out.String(), "\n", 2)[0]; first != "mode: APPLY" {
		t.Errorf("first line must be mode: APPLY, got %q", first)
	}
	if len(runCallsWith(fc, "tmux", "-L finally-x kill-server")) != 1 {
		t.Errorf("expected tmux -L finally-x kill-server: %v", fc.RunCalls)
	}
	for _, c := range fc.RunCalls {
		if c.Name == "tmux" && (len(c.Args) < 2 || c.Args[1] != "finally-x") {
			t.Errorf("tmux call off instance x: %v", c.Args)
		}
	}
	kills := runCallsWith(fc, "kill")
	if len(kills) != 1 || kills[0].Args[1] != "5151" {
		t.Errorf("expected only instance x's mirror 5151 killed, got %v", kills)
	}
	for _, want := range []string{
		"did: tmux -L finally-x kill-server   (socket " + path + ")",
		"did: kill -TERM 5151   # ",
		"finally cleanup complete: instance x",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("apply output must contain %q:\n%s", want, out.String())
		}
	}
}

func TestCleanupCommand_NoMirrorSaysSo(t *testing.T) {
	path := "/tmp/tmux-501/finally-y"
	fc := cleanupFake("/tmp/tmux-501/finally")
	var out bytes.Buffer
	if err := runCleanupCommand(fc, &out, instanceConfig{Name: "y", Socket: "finally-y"}, path, false); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !strings.Contains(out.String(), "no ttyd mirror attached to "+path) {
		t.Errorf("expected the no-mirror line:\n%s", out.String())
	}
}

// A second server on a taken port (the 2026-11-03 incident) must die before it
// touches tmux or ttyd: no adopt, no --cleanup-stale, no mirror spawned.
func TestListenThenAdopt_PortTakenRunsNothing(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	for _, cleanupStale := range []bool{false, true} {
		sup, fc := newFakeSupervisor()
		fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
		ln, _, err := listenThenAdopt(sup, held.Addr().String(), cleanupStale)
		if ln != nil {
			ln.Close()
		}
		if err == nil {
			t.Errorf("cleanupStale=%v: expected a bind error on a taken port", cleanupStale)
		}
		if len(fc.RunCalls) != 0 || len(fc.Spawned) != 0 {
			t.Errorf("cleanupStale=%v: nothing may run before the bind: runs=%v spawned=%d", cleanupStale, fc.RunCalls, len(fc.Spawned))
		}
	}
}

func TestListenThenAdopt_AdoptsAfterBind(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "a", "sh", "", "7681")
	ln, n, err := listenThenAdopt(sup, "127.0.0.1:0", false)
	if err != nil || ln == nil {
		t.Fatalf("expected a listener: ln=%v err=%v", ln, err)
	}
	defer ln.Close()
	if n != 1 {
		t.Errorf("expected 1 adopted, got %d", n)
	}
	if len(runCallsWith(fc, "tmux", "-L finally list-sessions")) != 1 {
		t.Errorf("expected list-sessions on the supervisor's socket: %v", fc.RunCalls)
	}
}

func TestListenThenAdopt_CleanupStaleStaysInItsInstance(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.socket = "finally-x"
	sup.socketPath = "/tmp/tmux-501/finally-x"
	// ps lists the default instance's mirror 4242, another server's, a legacy one and
	// instance x's mirror 5151: --cleanup-stale on x kills 5151 only.
	for k, v := range cleanupFake("/tmp/tmux-501/finally").RunResults {
		fc.RunResults[k] = v
	}
	ln, _, err := listenThenAdopt(sup, "127.0.0.1:0", true)
	if err != nil || ln == nil {
		t.Fatalf("expected a listener: ln=%v err=%v", ln, err)
	}
	defer ln.Close()
	if len(runCallsWith(fc, "tmux", "-L finally-x kill-server")) != 1 {
		t.Errorf("expected kill-server on finally-x: %v", fc.RunCalls)
	}
	kills := runCallsWith(fc, "kill")
	if len(kills) != 1 || strings.Join(kills[0].Args, " ") != "-TERM 5151" {
		t.Errorf("expected exactly kill -TERM 5151, got %v", kills)
	}
	for _, c := range fc.RunCalls {
		if c.Name == "tmux" && c.Args[1] != "finally-x" {
			t.Errorf("tmux call off instance finally-x: %v", c.Args)
		}
	}
	if len(runCallsWith(fc, "tmux", "list-sessions")) != 0 {
		t.Errorf("--cleanup-stale must not adopt: %v", fc.RunCalls)
	}
}

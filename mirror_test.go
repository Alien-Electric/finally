package main

import (
	"regexp"
	"strings"
	"testing"
)

const testSocketPath = "/tmp/tmux-501/finally"

// psView is what `ps -ww -o command=` prints for a ttyd started with args: ttyd
// splits each `-t key=value` in place into two tokens, and ps still prints only
// the original argc tokens, so the tail of argv drops out of view.
func psView(args []string) string {
	argc := 1 + len(args)
	tokens := []string{"ttyd"}
	for i, a := range args {
		if i > 0 && args[i-1] == "-t" {
			if k, v, ok := strings.Cut(a, "="); ok {
				tokens = append(tokens, k, v)
				continue
			}
		}
		tokens = append(tokens, a)
	}
	if len(tokens) > argc {
		tokens = tokens[:argc]
	}
	return strings.Join(tokens, " ")
}

func TestTtydArgs_AttachesBySocketPath(t *testing.T) {
	for _, writable := range []bool{false, true} {
		args := ttydSpawnArgs(testSocketPath, 7681, "finally-s1", writable)
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "tmux -S "+testSocketPath+" attach") {
			t.Errorf("writable=%v: mirror must attach by socket path: %v", writable, args)
		}
		if hasArg(args, "-L") {
			t.Errorf("writable=%v: mirror must not attach by socket name: %v", writable, args)
		}
		if args[len(args)-1] != "=finally-s1" {
			t.Errorf("writable=%v: expected exact session target last: %v", writable, args)
		}
	}
}

// A pre-instance binary, where one is still in use, cleans up with pkill -f "ttyd.*-L *finally";
// a new mirror must never match it, in argv or in the ps view.
func TestTtydArgs_EscapeLegacyPkillPattern(t *testing.T) {
	legacy := regexp.MustCompile(`ttyd.*-L *finally`)
	for _, writable := range []bool{false, true} {
		args := ttydSpawnArgs(testSocketPath, 7681, "finally-s1", writable)
		for _, line := range []string{"ttyd " + strings.Join(args, " "), psView(args)} {
			if legacy.MatchString(line) {
				t.Errorf("writable=%v: legacy pkill pattern matches %q", writable, line)
			}
		}
	}
}

func TestIsMirrorOf_SeesPathInPsView(t *testing.T) {
	for _, writable := range []bool{false, true} {
		view := psView(ttydSpawnArgs(testSocketPath, 7681, "finally-s1", writable))
		if !isMirrorOf(view, testSocketPath) {
			t.Errorf("writable=%v: own mirror not recognised in ps view %q", writable, view)
		}
		if !isMirrorOf("/opt/homebrew/bin/"+view, testSocketPath) {
			t.Errorf("writable=%v: own mirror with a full ttyd path not recognised", writable)
		}
	}
}

func TestIsMirrorOf_RejectsForeignLines(t *testing.T) {
	foreign := []struct{ name, line, path string }{
		{"by-name read-only", `ttyd -i 127.0.0.1 -p 7881 -t fontSize 13 -t theme {"background":"#000000"} -t macOptionClickForcesSelection true tmux -L finally attach`, testSocketPath},
		{"by-name writable", `ttyd -i 127.0.0.1 -p 7881 -t fontSize 13 -t theme {"background":"#000000"} -t macOptionClickForcesSelection true -W tmux -L finally`, testSocketPath},
		{"another instance", psView(ttydSpawnArgs("/tmp/tmux-501/finally-x", 20725, "finally-s1", true)), testSocketPath},
		{"same name, other TMUX_TMPDIR", psView(ttydSpawnArgs("/Users/x/.ops/tmux/tmux-501/finally", 7881, "finally-s1", true)), testSocketPath},
		{"not ttyd", "tmux -S " + testSocketPath + " attach -t =finally-s1", testSocketPath},
		{"empty path", psView(ttydSpawnArgs(testSocketPath, 7681, "finally-s1", true)), ""},
		{"empty line", "", testSocketPath},
	}
	for _, f := range foreign {
		if isMirrorOf(f.line, f.path) {
			t.Errorf("%s: %q must not count as a mirror of %q", f.name, f.line, f.path)
		}
	}
}

// Every mirror the supervisor spawns (create and health-loop respawn) attaches
// to its own socket path, so ownMirrors finds it again.
func TestCreate_MirrorAttachesByInstanceSocketPath(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.socketPath = "/tmp/tmux-501/finally-a"
	s, err := sup.Create("x", "echo hi", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	s.ttyd.(*FakeProc).SetAlive(false)
	sup.Tick()
	if len(fc.SpawnCalls) != 2 {
		t.Fatalf("expected create + respawn, got %d spawns", len(fc.SpawnCalls))
	}
	for _, c := range fc.SpawnCalls {
		if c.Name != "ttyd" || !isMirrorOf(psView(c.Args), sup.socketPath) {
			t.Errorf("mirror not attached to %s: %s %v", sup.socketPath, c.Name, c.Args)
		}
	}
}

func TestOwnMirrors_KeepsOnlyThisSocket(t *testing.T) {
	fc := &FakeCommander{RunResults: map[string]RunCallResult{}}
	ours := psView(ttydSpawnArgs(testSocketPath, 7681, "finally-s1", true))
	other := psView(ttydSpawnArgs("/tmp/tmux-501/finally-x", 20725, "finally-s1", true))
	otherServer := `ttyd -i 127.0.0.1 -p 7881 -t fontSize 13 -t theme {"background":"#000000"} -t macOptionClickForcesSelection true -W tmux -L finally`
	fc.RunResults["ps -ww -axo pid=,command="] = RunCallResult{Stdout: "    1 /sbin/launchd\n" +
		"  4242 " + ours + "\n" +
		" 15074 " + otherServer + "\n" +
		"  5151 " + other + "\n"}

	got := ownMirrors(fc, testSocketPath)
	if len(got) != 1 || got[0].PID != "4242" || got[0].Command != ours {
		t.Fatalf("expected exactly our mirror 4242, got %+v", got)
	}
	if len(fc.RunCalls) != 1 || fc.RunCalls[0].Name != "ps" {
		t.Errorf("ownMirrors must only read ps: %v", fc.RunCalls)
	}
}

//go:build integration

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func requireBins(t *testing.T) {
	for _, bin := range []string{"tmux", "ttyd"} {
		p, err := exec.LookPath(bin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "FATAL: required binary %q not found in PATH\n", bin)
			fmt.Fprintf(os.Stderr, "  Install: brew install %s\n", bin)
			os.Exit(1)
		}
		if t != nil {
			t.Logf("found %s at %s", bin, p)
		}
	}
}

func TestMain(m *testing.M) {
	// kill-server below and every test's tmux run on TMUX_TMPDIR: refuse before any
	// tmux call unless it is a scratch dir, or they hit the live finally sockets.
	if err := scratchTmuxDir(os.Getenv("TMUX_TMPDIR")); err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
	requireBins(nil)
	_ = exec.Command("tmux", "-L", "finally", "kill-server").Run()
	code := m.Run()
	_ = exec.Command("tmux", "-L", "finally", "kill-server").Run()
	os.Exit(code)
}

func TestIntegration_PortAvailableTrue(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	if !rc.PortAvailable(port) {
		t.Error("expected port to be available")
	}
}

func TestIntegration_DialPortFalseForClosePort(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	if rc.DialPort(nil, port, 50*time.Millisecond) {
		t.Fatalf("expected closed port %d not to dial", port)
	}
}

func TestIntegration_LookPathFindsTmuxTtyd(t *testing.T) {
	rc := &RealCommander{}
	_, err := rc.LookPath("tmux")
	if err != nil {
		t.Fatalf("lookpath tmux: %v", err)
	}
	_, err = rc.LookPath("ttyd")
	if err != nil {
		t.Fatalf("lookpath ttyd: %v", err)
	}
}

func TestIntegration_RunCaptureTmux(t *testing.T) {
	rc := &RealCommander{}
	_, _, exit, err := rc.Run(nil, "tmux", "-L", "finally", "-V")
	if err != nil {
		t.Fatalf("tmux -V: %v", err)
	}
	if exit != 0 {
		t.Errorf("expected exit 0, got %d", exit)
	}
}

func TestIntegration_SpawnTtydDialKill(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	if !rc.PortAvailable(port) {
		t.Fatalf("port %d not available", port)
	}
	p, err := rc.Spawn("ttyd", "-p", fmt.Sprint(port), "-i", "127.0.0.1", "-W", "tmux -L finally -V")
	if err != nil {
		t.Fatalf("spawn ttyd: %v", err)
	}
	if !p.Alive() {
		t.Errorf("expected ttyd alive after spawn")
	}
	p.Terminate(1 * time.Second)
	if p.Alive() {
		t.Error("expected ttyd dead after terminate")
	}
}

func integrationFreePort(t *testing.T, rc *RealCommander) int {
	t.Helper()
	for port := 7777; port < 7877; port++ {
		if rc.PortAvailable(port) {
			return port
		}
	}
	t.Fatal("no free port in integration range 7777-7876")
	return 0
}

// Bug G regression: a probed CLI (e.g. codex spawning a companion daemon) leaves
// a grandchild holding the stdout pipe. CommandContext kills only the direct child,
// so c.Run() blocks forever waiting for pipe EOF. Run must return bounded.
func TestIntegration_RunBoundedOnLingeringGrandchild(t *testing.T) {
	rc := &RealCommander{}
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()
	start := time.Now()
	rc.Run(ctx, "sh", "-c", "echo hi; sleep 30 &")
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("Run blocked %v on lingering grandchild holding stdout; expected bounded return", elapsed)
	}
}

// Bug A regression: an orphan ttyd from a crashed run holds its port; tmux
// kill-server alone leaves it serving. runCleanup must also kill it.
func TestIntegration_CleanupSweepsOrphanTtyd(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	proc, err := rc.Spawn("ttyd", ttydSpawnArgs(tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), "finally"), port, "orphan-sweep-test", false)...)
	if err != nil {
		t.Fatalf("spawn orphan ttyd: %v", err)
	}
	served := false
	for i := 0; i < 30; i++ {
		if rc.DialPort(context.Background(), port, 300*time.Millisecond) {
			served = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !served {
		proc.Terminate(time.Second)
		t.Fatalf("orphan ttyd never served on %d", port)
	}

	runCleanup(rc, "finally", ownMirrors(rc, tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), "finally")))

	freed := false
	for i := 0; i < 30; i++ {
		if !rc.DialPort(context.Background(), port, 300*time.Millisecond) {
			freed = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !freed {
		proc.Terminate(time.Second)
		t.Fatalf("orphan ttyd on %d survived cleanup (port still serving)", port)
	}
}

func TestIntegration_EnvViaNewSessionE(t *testing.T) {
	rc := &RealCommander{}
	sessionName := "finally-env-" + strconv.Itoa(os.Getpid())
	outFile := "/tmp/finally-env-" + strconv.Itoa(os.Getpid()) + ".txt"
	defer os.Remove(outFile)
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs("finally", sessionName)...)

	_, _, exit, err := rc.Run(context.Background(), "tmux", tmuxNewSessionArgs("finally", sessionName, "", []string{"FINALLY_TEST_VALUE=ok"})...)
	if err != nil || exit != 0 {
		t.Fatalf("new-session failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendKeysLiteralArgs("finally", sessionName, "printf \"$FINALLY_TEST_VALUE\" > "+outFile)...)
	if err != nil || exit != 0 {
		t.Fatalf("send env command failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendEnterArgs("finally", sessionName)...)
	if err != nil || exit != 0 {
		t.Fatalf("send enter failed: exit=%d err=%v", exit, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		data, readErr := os.ReadFile(outFile)
		if readErr == nil && string(data) == "ok" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("env value was not written to %s", outFile)
}

func TestIntegration_SendKeysLiteral(t *testing.T) {
	rc := &RealCommander{}
	sessionName := "finally-literal-" + strconv.Itoa(os.Getpid())
	outFile := "/tmp/finally-literal-" + strconv.Itoa(os.Getpid()) + ".txt"
	defer os.Remove(outFile)
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs("finally", sessionName)...)

	_, _, exit, err := rc.Run(context.Background(), "tmux", tmuxNewSessionArgs("finally", sessionName, "", nil)...)
	if err != nil || exit != 0 {
		t.Fatalf("new-session failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendKeysLiteralArgs("finally", sessionName, "printf 'C-c' > "+outFile)...)
	if err != nil || exit != 0 {
		t.Fatalf("send literal failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendEnterArgs("finally", sessionName)...)
	if err != nil || exit != 0 {
		t.Fatalf("send enter failed: exit=%d err=%v", exit, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		data, readErr := os.ReadFile(outFile)
		if readErr == nil && string(data) == "C-c" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("literal value was not written to %s", outFile)
}

func TestIntegration_ExactTargetsS1S10(t *testing.T) {
	rc := &RealCommander{}
	s1 := "finally-s1"
	s10 := "finally-s10"
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs("finally", s1)...)
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs("finally", s10)...)
	rc.Run(context.Background(), "tmux", tmuxNewSessionArgs("finally", s1, "", nil)...)
	rc.Run(context.Background(), "tmux", tmuxNewSessionArgs("finally", s10, "", nil)...)

	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxKillSessionArgs("finally", s1)...)
	if exit != 0 {
		t.Fatalf("expected exact kill of s1 to succeed")
	}
	_, _, exit, _ = rc.Run(context.Background(), "tmux", tmuxHasSessionArgs("finally", s10)...)
	if exit != 0 {
		t.Fatalf("expected exact target s10 to survive s1 kill")
	}
}

func TestIntegration_TtydBindReadOnlyAndServing(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	p, err := rc.Spawn("ttyd", ttydSpawnArgs(tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), "finally"), port, "missing-session", false)...)
	if err != nil {
		t.Fatalf("spawn ttyd: %v", err)
	}
	defer p.Terminate(1 * time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rc.DialPort(context.Background(), port, 100*time.Millisecond) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("ttyd did not serve on 127.0.0.1:%d", port)
}

func TestIntegration_CreateSession_EndToEnd(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	defer sup.KillAll()
	s, err := sup.Create("sh", "echo finally", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if s.Port != port || s.ttyd == nil || !s.ttyd.Alive() {
		t.Fatalf("created session has wrong state: port=%d ttyd=%v", s.Port, s.ttyd)
	}
}

func TestIntegration_CapturePaneRealTmux(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	defer sup.KillAll()
	s, err := sup.Create("sh", "echo CAPTUREMARKER123", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out, err := sup.Capture(s.ID, 0, false, false)
		if err != nil {
			t.Fatalf("capture failed: %v", err)
		}
		if strings.Contains(out, "CAPTUREMARKER123") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("captured pane never showed the echoed marker")
}

func TestIntegration_PortExternallyOccupiedSkipped(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	_, err = sup.Create("sh", "echo no", "", nil, "")
	if err == nil || !strings.Contains(err.Error(), "occupied") {
		t.Fatalf("expected occupied port error, got %v", err)
	}
}

func TestIntegration_CreateSweepsOwnOrphanMirror(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	if !rc.PortAvailable(port + 1) {
		t.Fatalf("port %d busy: the test needs %d and %d free", port+1, port, port+1)
	}
	orphan, err := rc.Spawn("ttyd", ttydSpawnArgs(tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), "finally"), port, "finally-s9", false)...)
	if err != nil {
		t.Fatalf("spawn orphan ttyd: %v", err)
	}
	sup := NewSupervisor(rc, port, 2, 1*time.Second, 0, 0, "")
	t.Cleanup(func() {
		sup.KillAll()
		orphan.Terminate(time.Second)
	})
	if !eventually(func() bool { return rc.DialPort(context.Background(), port, 300*time.Millisecond) }) {
		t.Fatalf("orphan ttyd never served on %d", port)
	}
	if _, err := sup.Create("sh", "echo sweep", "", nil, ""); err != nil {
		t.Fatalf("create with our own orphan mirror on %d: %v", port, err)
	}
	gone := false
	for i := 0; i < 20 && !gone; i++ {
		gone = !orphan.Alive()
		time.Sleep(100 * time.Millisecond)
	}
	if !gone {
		t.Errorf("our orphan mirror on %d survived Create", port)
	}
}

// realRaceCommander runs one health tick just before the first real ttyd spawn,
// the 2026-11-03 boot ordering, and records every ttyd it starts.
type realRaceCommander struct {
	*RealCommander
	sup    *Supervisor
	ticked bool
	procs  []Proc
}

// Spawn ticks once before the first ttyd, then starts it for real and records it.
func (rc *realRaceCommander) Spawn(name string, args ...string) (Proc, error) {
	if name == "ttyd" && !rc.ticked {
		rc.ticked = true
		rc.sup.Tick()
	}
	p, err := rc.RealCommander.Spawn(name, args...)
	if err == nil && name == "ttyd" {
		rc.procs = append(rc.procs, p)
	}
	return p, err
}

func TestIntegration_HealthTickDuringCreateLeavesNoOrphan(t *testing.T) {
	rc := &realRaceCommander{RealCommander: &RealCommander{}}
	port := integrationFreePort(t, rc.RealCommander)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	rc.sup = sup
	t.Cleanup(func() {
		sup.KillAll()
		for _, p := range rc.procs {
			p.Terminate(time.Second)
		}
	})
	s, err := sup.Create("sh", "echo race", "", nil, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(rc.procs) != 1 {
		t.Errorf("expected exactly one ttyd (Create's own), got %d", len(rc.procs))
	}
	for i, p := range rc.procs {
		if p.Alive() && p != s.ttyd {
			t.Errorf("ttyd #%d (pid %d) alive but not tracked by the session: orphan", i, p.Pid())
		}
	}
}

func TestIntegration_TtydAutoRestartSamePort(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	defer sup.KillAll()
	s, err := sup.Create("sh", "echo restart", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	oldProc := s.ttyd
	oldProc.Terminate(100 * time.Millisecond)
	sup.Tick()
	updated, ok := sup.Get(s.ID)
	if !ok || updated.ttyd == nil || updated.ttyd == oldProc || updated.Port != port {
		t.Fatalf("expected ttyd restart on same port")
	}
}

func TestIntegration_TmuxDeath_MarksDeadNoRelaunch(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	defer sup.KillAll()
	s, err := sup.Create("sh", "echo dead", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	rc.Run(context.Background(), "tmux", tmuxKillSessionArgs("finally", tmuxSessionName(s.ID))...)
	sup.Tick()
	updated, ok := sup.Get(s.ID)
	if !ok || updated.Status != StatusDead {
		t.Fatalf("expected dead session after tmux kill, got ok=%v status=%s", ok, updated.Status)
	}
}

func TestIntegration_GracefulShutdownCleansTracked(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	s, err := sup.Create("sh", "echo clean", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	sup.KillAll()
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs("finally", tmuxSessionName(s.ID))...)
	if exit == 0 {
		t.Fatalf("expected tmux session to be gone after KillAll")
	}
}

func TestIntegration_CleanupRemovesFinallyNamespaceOnly(t *testing.T) {
	rc := &RealCommander{}
	sessionName := "finally-cleanup-" + strconv.Itoa(os.Getpid())
	rc.Run(context.Background(), "tmux", tmuxNewSessionArgs("finally", sessionName, "", nil)...)
	runCleanup(rc, "finally", ownMirrors(rc, tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), "finally")))
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs("finally", sessionName)...)
	if exit == 0 {
		t.Fatalf("expected cleanup to remove finally namespace")
	}
}

func TestIntegration_CommanderContractTests(t *testing.T) {
	CommanderContractTests(t, func() Commander { return &RealCommander{} })
}

func TestIntegration_AdoptAfterServerRestart(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	first := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	s, err := first.Create("sh", "echo adopt-me", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	first.Detach()

	second := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	defer second.KillAll()
	n, err := second.Adopt()
	if err != nil || n != 1 {
		t.Fatalf("expected to adopt 1 session, got n=%d err=%v", n, err)
	}
	adopted, ok := second.Get(s.ID)
	if !ok || adopted.Name != "sh" || adopted.Cmd != "echo adopt-me" || adopted.Port != port {
		t.Fatalf("adopted session mismatch: %+v", adopted)
	}
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs("finally", tmuxSessionName(s.ID))...)
	if exit != 0 {
		t.Fatal("tmux session must survive the server handover")
	}
	if !rc.DialPort(context.Background(), port, 500*time.Millisecond) {
		t.Fatal("adopted session must have a serving ttyd mirror")
	}
}

func TestIntegration_DetachLeavesTmuxAlive(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	s, err := sup.Create("sh", "echo detach", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	sup.Detach()
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs("finally", tmuxSessionName(s.ID))...)
	if exit != 0 {
		t.Fatal("detach must leave the tmux session running")
	}
	if rc.DialPort(context.Background(), port, 300*time.Millisecond) {
		t.Fatal("detach must stop the ttyd mirror")
	}
	sup.KillAll()
}

// instanceSupervisor is a supervisor serving instance name on its own socket under
// the scratch TMUX_TMPDIR, with one mirror port.
func instanceSupervisor(t *testing.T, rc *RealCommander, name string, port int) (*Supervisor, instanceConfig, string) {
	t.Helper()
	ic, err := resolveInstance(name)
	if err != nil {
		t.Fatalf("resolve %s: %v", name, err)
	}
	path := tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), ic.Socket)
	sup := NewSupervisor(rc, port, 1, 1*time.Second, 0, 0, "")
	sup.instance, sup.socket, sup.socketPath = ic.Name, ic.Socket, path
	return sup, ic, path
}

// eventually polls cond for up to 3 s.
func eventually(cond func() bool) bool {
	for i := 0; i < 30; i++ {
		if cond() {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// Two instances each hold a session named finally-s1. Cleaning up one kills its
// session and its mirror only; the other keeps both and is adopted after a handover.
func TestIntegration_TwoInstancesIsolated(t *testing.T) {
	rc := &RealCommander{}
	ctx := context.Background()
	hasSession := func(path, session string) bool {
		_, _, exit, _ := rc.Run(ctx, "tmux", "-S", path, "has-session", "-t", "="+session)
		return exit == 0
	}
	// Teardown by process handle too: if a broken build makes ps miss a mirror,
	// runCleanup would leave it serving.
	var sups []*Supervisor
	defer func() {
		for _, s := range sups {
			s.mu.Lock()
			var live []Proc
			for _, x := range s.sessions {
				if x.ttyd != nil && x.ttyd.Alive() {
					live = append(live, x.ttyd)
				}
			}
			s.mu.Unlock()
			for _, p := range live {
				p.Terminate(time.Second)
			}
		}
	}()

	portA := integrationFreePort(t, rc)
	a, icA, pathA := instanceSupervisor(t, rc, "itest-a", portA)
	sups = append(sups, a)
	defer func() { runCleanup(rc, icA.Socket, ownMirrors(rc, pathA)) }()
	sA, err := a.Create("sh", "echo instance-a", "", nil, "")
	if err != nil {
		t.Fatalf("create on A: %v", err)
	}
	portB := integrationFreePort(t, rc)
	b, icB, pathB := instanceSupervisor(t, rc, "itest-b", portB)
	sups = append(sups, b)
	defer func() { runCleanup(rc, icB.Socket, ownMirrors(rc, pathB)) }()
	sB, err := b.Create("sh", "echo instance-b", "", nil, "")
	if err != nil {
		t.Fatalf("create on B: %v", err)
	}
	if icA.Socket != "finally-itest-a" || icB.Socket != "finally-itest-b" {
		t.Fatalf("sockets: A=%s B=%s", icA.Socket, icB.Socket)
	}
	if tmuxSessionName(sA.ID) != "finally-s1" || tmuxSessionName(sB.ID) != "finally-s1" {
		t.Fatalf("both instances must hold finally-s1, got A=%s B=%s", sA.ID, sB.ID)
	}

	if !hasSession(pathA, "finally-s1") {
		t.Fatalf("tmux -S %s has-session -t =finally-s1 must succeed", pathA)
	}
	mirrors := ownMirrors(rc, pathA)
	if len(mirrors) != 1 || mirrors[0].PID != strconv.Itoa(sA.ttyd.Pid()) {
		t.Fatalf("ownMirrors(A) must be exactly A's ttyd pid %d, got %+v", sA.ttyd.Pid(), mirrors)
	}

	if err := runCleanupCommand(rc, io.Discard, icA, pathA, true); err != nil {
		t.Fatalf("cleanup A: %v", err)
	}
	if !eventually(func() bool { return !hasSession(pathA, "finally-s1") }) {
		t.Error("cleanup of A must kill A's session")
	}
	if !eventually(func() bool { return !rc.DialPort(ctx, portA, 100*time.Millisecond) }) {
		t.Errorf("cleanup of A must kill A's mirror on %d", portA)
	}
	if !hasSession(pathB, "finally-s1") {
		t.Fatal("cleanup of A must leave B's finally-s1 alive")
	}
	if !rc.DialPort(ctx, portB, 500*time.Millisecond) {
		t.Fatalf("cleanup of A must leave B's mirror serving on %d", portB)
	}

	b.Detach()
	b2, _, _ := instanceSupervisor(t, rc, "itest-b", portB)
	sups = append(sups, b2)
	n, err := b2.Adopt()
	if err != nil || n != 1 {
		t.Fatalf("a fresh supervisor on B's socket must adopt exactly 1, got n=%d err=%v", n, err)
	}
	if !hasSession(pathB, "finally-s1") {
		t.Fatal("B's session must survive the handover")
	}
}

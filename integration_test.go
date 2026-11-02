//go:build integration

package main

import (
	"context"
	"fmt"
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
	proc, err := rc.Spawn("ttyd", ttydSpawnArgs(port, "orphan-sweep-test", false)...)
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

	runCleanup(rc)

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
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs(sessionName)...)

	_, _, exit, err := rc.Run(context.Background(), "tmux", tmuxNewSessionArgs(sessionName, "", []string{"FINALLY_TEST_VALUE=ok"})...)
	if err != nil || exit != 0 {
		t.Fatalf("new-session failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendKeysLiteralArgs(sessionName, "printf \"$FINALLY_TEST_VALUE\" > "+outFile)...)
	if err != nil || exit != 0 {
		t.Fatalf("send env command failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendEnterArgs(sessionName)...)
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
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs(sessionName)...)

	_, _, exit, err := rc.Run(context.Background(), "tmux", tmuxNewSessionArgs(sessionName, "", nil)...)
	if err != nil || exit != 0 {
		t.Fatalf("new-session failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendKeysLiteralArgs(sessionName, "printf 'C-c' > "+outFile)...)
	if err != nil || exit != 0 {
		t.Fatalf("send literal failed: exit=%d err=%v", exit, err)
	}
	_, _, exit, err = rc.Run(context.Background(), "tmux", tmuxSendEnterArgs(sessionName)...)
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
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs(s1)...)
	defer rc.Run(context.Background(), "tmux", tmuxKillSessionArgs(s10)...)
	rc.Run(context.Background(), "tmux", tmuxNewSessionArgs(s1, "", nil)...)
	rc.Run(context.Background(), "tmux", tmuxNewSessionArgs(s10, "", nil)...)

	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxKillSessionArgs(s1)...)
	if exit != 0 {
		t.Fatalf("expected exact kill of s1 to succeed")
	}
	_, _, exit, _ = rc.Run(context.Background(), "tmux", tmuxHasSessionArgs(s10)...)
	if exit != 0 {
		t.Fatalf("expected exact target s10 to survive s1 kill")
	}
}

func TestIntegration_TtydBindReadOnlyAndServing(t *testing.T) {
	rc := &RealCommander{}
	port := integrationFreePort(t, rc)
	p, err := rc.Spawn("ttyd", ttydSpawnArgs(port, "missing-session", false)...)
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
	rc.Run(context.Background(), "tmux", tmuxKillSessionArgs(tmuxSessionName(s.ID))...)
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
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs(tmuxSessionName(s.ID))...)
	if exit == 0 {
		t.Fatalf("expected tmux session to be gone after KillAll")
	}
}

func TestIntegration_CleanupRemovesFinallyNamespaceOnly(t *testing.T) {
	rc := &RealCommander{}
	sessionName := "finally-cleanup-" + strconv.Itoa(os.Getpid())
	rc.Run(context.Background(), "tmux", tmuxNewSessionArgs(sessionName, "", nil)...)
	runCleanup(rc)
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs(sessionName)...)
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
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs(tmuxSessionName(s.ID))...)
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
	_, _, exit, _ := rc.Run(context.Background(), "tmux", tmuxHasSessionArgs(tmuxSessionName(s.ID))...)
	if exit != 0 {
		t.Fatal("detach must leave the tmux session running")
	}
	if rc.DialPort(context.Background(), port, 300*time.Millisecond) {
		t.Fatal("detach must stop the ttyd mirror")
	}
	sup.KillAll()
}

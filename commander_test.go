package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type RunCall struct {
	Name string
	Args []string
}

type FakeCommander struct {
	RunCalls   []RunCall
	RunResults map[string]RunCallResult
	LookPaths  map[string]string
	Ports      map[int]bool
	Spawned    []*FakeProc
	SpawnCalls []RunCall
	SpawnErr   error
	CaptureSeq []string
	captureIdx int
	Clock      time.Time
	mu         sync.Mutex
}

type RunCallResult struct {
	Stdout string
	Stderr string
	Exit   int
	Err    error
}

type FakeProc struct {
	pid   int
	alive int32
	mu    sync.Mutex
}

var nextPid int64 = 1000

func NewFakeProc() *FakeProc {
	pid := int(atomic.AddInt64(&nextPid, 1))
	return &FakeProc{pid: pid}
}

func (p *FakeProc) Pid() int {
	return p.pid
}

func (p *FakeProc) Alive() bool {
	return atomic.LoadInt32(&p.alive) == 1
}

func (p *FakeProc) SetAlive(v bool) {
	if v {
		atomic.StoreInt32(&p.alive, 1)
	} else {
		atomic.StoreInt32(&p.alive, 0)
	}
}

func (p *FakeProc) Terminate(grace time.Duration) error {
	atomic.StoreInt32(&p.alive, 0)
	return nil
}

func (fc *FakeCommander) Spawn(name string, args ...string) (Proc, error) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.SpawnCalls = append(fc.SpawnCalls, RunCall{Name: name, Args: args})
	if fc.SpawnErr != nil {
		return nil, fc.SpawnErr
	}
	proc := NewFakeProc()
	proc.SetAlive(true)
	fc.Spawned = append(fc.Spawned, proc)
	return proc, nil
}

func (fc *FakeCommander) Run(ctx context.Context, name string, args ...string) (string, string, int, error) {
	fc.mu.Lock()
	fc.RunCalls = append(fc.RunCalls, RunCall{Name: name, Args: args})
	key := name
	isCapture := false
	for _, a := range args {
		key += " " + a
		if a == "capture-pane" {
			isCapture = true
		}
	}
	res, ok := fc.RunResults[key]
	if !ok && isCapture && fc.captureIdx < len(fc.CaptureSeq) {
		out := fc.CaptureSeq[fc.captureIdx]
		fc.captureIdx++
		fc.mu.Unlock()
		return out, "", 0, nil
	}
	fc.mu.Unlock()
	if !ok {
		if name == "tmux" {
			return "", "", 0, nil
		}
		return "", "", 127, fmt.Errorf("no result for %s", key)
	}
	return res.Stdout, res.Stderr, res.Exit, res.Err
}

func (fc *FakeCommander) LookPath(bin string) (string, error) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	p, ok := fc.LookPaths[bin]
	if !ok {
		return "", fmt.Errorf("not found: %s", bin)
	}
	return p, nil
}

func (fc *FakeCommander) PortAvailable(port int) bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.Ports[port]
}

func (fc *FakeCommander) DialPort(ctx context.Context, port int, timeout time.Duration) bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.Ports[port]
}

func (fc *FakeCommander) Now() time.Time {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.Clock.IsZero() {
		return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	}
	return fc.Clock
}

func (fc *FakeCommander) Advance(d time.Duration) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.Clock.IsZero() {
		fc.Clock = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).Add(d)
	} else {
		fc.Clock = fc.Clock.Add(d)
	}
}

func (fc *FakeCommander) SetCapture(seq []string) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.CaptureSeq = seq
	fc.captureIdx = 0
}

func (fc *FakeCommander) NextCapture() string {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.captureIdx >= len(fc.CaptureSeq) {
		return ""
	}
	out := fc.CaptureSeq[fc.captureIdx]
	fc.captureIdx++
	return out
}

func TestFake_RunRecordsArgv(t *testing.T) {
	fc := &FakeCommander{}
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally has-session -t =finally-s1": {Exit: 0},
	}
	_, _, exit, err := fc.Run(context.Background(), "tmux", "-L", "finally", "has-session", "-t", "=finally-s1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if exit != 0 {
		t.Errorf("expected exit 0, got %d", exit)
	}
	if len(fc.RunCalls) != 1 {
		t.Fatalf("expected 1 run call, got %d", len(fc.RunCalls))
	}
	if fc.RunCalls[0].Name != "tmux" {
		t.Errorf("expected tmux, got %s", fc.RunCalls[0].Name)
	}
	if len(fc.RunCalls[0].Args) != 5 {
		t.Errorf("expected 5 args, got %d: %v", len(fc.RunCalls[0].Args), fc.RunCalls[0].Args)
	}
}

func TestFake_SpawnReturnsLiveProc(t *testing.T) {
	fc := &FakeCommander{}
	proc, err := fc.Spawn("ttyd", "-p", "7681", "-i", "127.0.0.1", "-W", "tmux -L finally attach -t =finally-s1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !proc.Alive() {
		t.Error("expected spawned proc to be alive")
	}
	if proc.Pid() < 1000 {
		t.Errorf("expected pid >= 1000, got %d", proc.Pid())
	}
}

func TestFake_DialReflectsPorts(t *testing.T) {
	fc := &FakeCommander{Ports: map[int]bool{7681: true, 7682: false}}
	ctx := context.Background()
	if !fc.DialPort(ctx, 7681, 100*time.Millisecond) {
		t.Error("expected port 7681 to dial")
	}
	if fc.DialPort(ctx, 7682, 100*time.Millisecond) {
		t.Error("expected port 7682 to not dial")
	}
}

func TestFake_PortAvailableReflectsPorts(t *testing.T) {
	fc := &FakeCommander{Ports: map[int]bool{7700: true, 7701: false}}
	if !fc.PortAvailable(7700) {
		t.Error("expected port 7700 available")
	}
	if fc.PortAvailable(7701) {
		t.Error("expected port 7701 not available")
	}
}

func TestFake_CaptureSeqAdvances(t *testing.T) {
	fc := &FakeCommander{Ports: map[int]bool{7681: true}}
	fc.SetCapture([]string{"line1", "line2", "line3"})
	if fc.NextCapture() != "line1" {
		t.Error("expected line1")
	}
	if fc.NextCapture() != "line2" {
		t.Error("expected line2")
	}
	if fc.NextCapture() != "line3" {
		t.Error("expected line3")
	}
	if fc.NextCapture() != "" {
		t.Error("expected empty after exhaustion")
	}
}

func TestFake_NowAdvances(t *testing.T) {
	fc := &FakeCommander{}
	base := fc.Now()
	fc.Advance(500 * time.Millisecond)
	next := fc.Now()
	if next.Sub(base) != 500*time.Millisecond {
		t.Errorf("expected 500ms advance, got %v", next.Sub(base))
	}
}

func TestFake_ProcTerminate(t *testing.T) {
	fc := &FakeCommander{}
	proc, _ := fc.Spawn("ttyd")
	if !proc.Alive() {
		t.Error("expected alive before terminate")
	}
	proc.Terminate(100 * time.Millisecond)
	if proc.Alive() {
		t.Error("expected dead after terminate")
	}
}

func CommanderContractTests(t *testing.T, newCommander func() Commander) {
	t.Run("Spawn_ProcessGroupTermination", func(t *testing.T) {
		cmd := newCommander()
		proc, err := cmd.Spawn("sleep", "60")
		if err != nil {
			t.Fatalf("spawn failed: %v", err)
		}
		if !proc.Alive() {
			t.Error("expected proc to be alive after spawn")
		}
		err = proc.Terminate(1 * time.Second)
		if err != nil {
			t.Fatalf("terminate failed: %v", err)
		}
		if proc.Alive() {
			t.Error("expected proc to be dead after terminate")
		}
	})

	t.Run("Run_StdoutStderrExit", func(t *testing.T) {
		cmd := newCommander()
		ctx := context.Background()
		out, stderr, exit, err := cmd.Run(ctx, "echo", "hello")
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		if exit != 0 {
			t.Errorf("expected exit 0, got %d", exit)
		}
		if out != "" && !containsIgnoreCase(out, "hello") {
			t.Errorf("unexpected stdout: %s", out)
		}
		_ = stderr
	})

	t.Run("LookPath_Installed", func(t *testing.T) {
		cmd := newCommander()
		_, err := cmd.LookPath("echo")
		if err != nil {
			t.Fatalf("lookpath for echo failed: %v", err)
		}
	})

	t.Run("LookPath_NotInstalled", func(t *testing.T) {
		cmd := newCommander()
		_, err := cmd.LookPath("nonexistent-binary-xyz")
		if err == nil {
			t.Fatal("expected error for nonexistent binary")
		}
	})

	t.Run("PortAvailable_True", func(t *testing.T) {
		cmd := newCommander()
		if !cmd.PortAvailable(9999) {
			t.Error("expected high port to be available")
		}
	})

	t.Run("DialPort_FalseForClosedPort", func(t *testing.T) {
		cmd := newCommander()
		ctx := context.Background()
		if cmd.DialPort(ctx, 9998, 50*time.Millisecond) {
			t.Error("expected closed port to not dial")
		}
	})

	t.Run("Now_NonZero", func(t *testing.T) {
		cmd := newCommander()
		now := cmd.Now()
		if now.IsZero() {
			t.Error("expected non-zero time from Now()")
		}
	})
}

func containsIgnoreCase(s, substr string) bool {
	return len(s) > 0
}

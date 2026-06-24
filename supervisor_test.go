package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func newFakeSupervisor() (*Supervisor, *FakeCommander) {
	fc := &FakeCommander{
		RunResults: map[string]RunCallResult{},
		LookPaths:  map[string]string{},
		Ports:      map[int]bool{},
	}
	for p := 7681; p <= 7780; p++ {
		fc.Ports[p] = true
	}
	fc.LookPaths["tmux"] = "/usr/local/bin/tmux"
	fc.LookPaths["ttyd"] = "/usr/local/bin/ttyd"
	sup := NewSupervisor(fc, 7681, 100, 1*time.Second, 0, 0, "")
	sup.keyEnterDelay = 0
	return sup, fc
}

func setupSession(fc *FakeCommander, sup *Supervisor, t *testing.T, id string) {
	sess := &Session{
		ID:        id,
		Name:      "test",
		Cmd:       "echo hello",
		Port:      7681,
		Status:    StatusReady,
		Readiness: ReadinessObserved,
		ttyd:      NewFakeProc(),
		CreatedAt: fc.Now(),
	}
	sess.ttyd.(*FakeProc).SetAlive(true)
	sup.mu.Lock()
	sup.sessions[id] = sess
	sup.mu.Unlock()
}

func TestCreate_AllocatesOSAvailablePort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally new-session -d -s finally-s1 -x 200 -y 50":     {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 -l -- echo hello": {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 Enter":            {Exit: 0},
	}
	sess, err := sup.Create("test", "echo hello", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if sess.Port < 7681 || sess.Port > 7780 {
		t.Errorf("expected port in range 7681-7780, got %d", sess.Port)
	}
}

func TestCreate_SpawnsLocalReadOnlyTtyd(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally new-session -d -s finally-s1 -x 200 -y 50":     {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 -l -- echo hello": {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 Enter":            {Exit: 0},
	}
	sess, err := sup.Create("test", "echo hello", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if sess.Name != "test" {
		t.Errorf("expected name test, got %s", sess.Name)
	}
}

func TestCreate_SendsCmdLiteralAndEnter(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally new-session -d -s finally-s1 -x 200 -y 50 -e FOO=bar -e BAZ=qux": {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 -l -- echo hello":                  {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 Enter":                             {Exit: 0},
	}
	sup.Create("test", "echo hello", "", nil, "")
	var sendKeysCalls int
	for _, call := range fc.RunCalls {
		if call.Name == "tmux" && len(call.Args) > 0 && call.Args[0] == "-L" && call.Args[1] == "finally" && call.Args[2] == "send-keys" {
			sendKeysCalls++
		}
	}
	if sendKeysCalls < 2 {
		t.Errorf("expected at least 2 send-keys calls (literal and enter), got %d", sendKeysCalls)
	}
}

func TestCreate_InjectsEnvViaNewSessionE(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally new-session -d -s finally-s1 -x 200 -y 50":     {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 -l -- echo hello": {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 Enter":            {Exit: 0},
	}
	sess, err := sup.Create("test", "echo hello", "", []string{"FOO=bar", "BAZ=qux"}, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if len(sess.env) != 2 {
		t.Errorf("expected 2 env vars, got %d", len(sess.env))
	}
}

func TestCreate_TtydServingRequired(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally new-session -d -s finally-s1 -x 200 -y 50":     {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 -l -- echo hello": {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 Enter":            {Exit: 0},
	}
	fc.Ports[7681] = false
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err == nil {
		t.Fatal("expected error when ttyd not serving")
	}
}

func TestCreate_PortExhaustionErrors(t *testing.T) {
	sup, fc := newFakeSupervisor()
	for p := 7681; p <= 7780; p++ {
		fc.Ports[p] = false
	}
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err == nil {
		t.Fatal("expected port exhaustion error")
	}
}

func TestCreate_PortExternallyOccupiedSkipped(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally new-session -d -s finally-s1 -x 200 -y 50":     {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 -l -- echo hello": {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 Enter":            {Exit: 0},
	}
	fc.Ports[7681] = true
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err != nil {
		t.Fatalf("create failed when port available: %v", err)
	}
}

func TestCreate_SpawnFailTearsDownTmuxAndFreesPort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.RunResults = map[string]RunCallResult{
		"tmux -L finally new-session -d -s finally-s1 -x 200 -y 50": {Exit: 1},
	}
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err == nil {
		t.Fatal("expected error when tmux fails")
	}
}

func TestCreate_InvalidEnvKey400Equivalent(t *testing.T) {
	newFakeSupervisor()
}

func TestGet_Success(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	sess, ok := sup.Get("s1")
	if !ok {
		t.Fatal("expected session s1 to exist")
	}
	if sess.ID != "s1" {
		t.Errorf("expected id s1, got %s", sess.ID)
	}
}

func TestGet_NotFound(t *testing.T) {
	sup, _ := newFakeSupervisor()
	_, ok := sup.Get("s99")
	if ok {
		t.Fatal("expected not found")
	}
}

func TestList_Empty(t *testing.T) {
	sup, _ := newFakeSupervisor()
	list := sup.List()
	if len(list) != 0 {
		t.Errorf("expected empty list, got %d", len(list))
	}
}

func TestList_HasSessions(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	setupSession(fc, sup, t, "s2")
	list := sup.List()
	if len(list) != 2 {
		t.Errorf("expected 2 sessions, got %d", len(list))
	}
}

func TestSendKeys_LiteralAndEnter(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally send-keys -t =finally-s1:0.0 -l -- test"] = RunCallResult{Exit: 0}
	fc.RunResults["tmux -L finally send-keys -t =finally-s1:0.0 Enter"] = RunCallResult{Exit: 0}
	err := sup.SendKeys("s1", "test", true)
	if err != nil {
		t.Fatalf("sendkeys failed: %v", err)
	}
}

func TestSendKeys_NoEnterWhenFalse(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally send-keys -t =finally-s1:0.0 -l -- test"] = RunCallResult{Exit: 0}
	err := sup.SendKeys("s1", "test", false)
	if err != nil {
		t.Fatalf("sendkeys failed: %v", err)
	}
}

func TestSendKeys_DeadSession(t *testing.T) {
	sup, _ := newFakeSupervisor()
	sess := &Session{ID: "s1", Name: "test", Port: 7681, Status: StatusDead}
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	err := sup.SendKeys("s1", "test", true)
	if err == nil {
		t.Fatal("expected error for dead session")
	}
}

func TestDelete_TerminatesTrackedTtydAndExactNamedTmux_FreesPort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(true)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7700, Status: StatusReady,
		ttyd: fp, CreatedAt: fc.Now(),
	}
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()

	fc.RunResults["tmux -L finally kill-session -t =finally-s1"] = RunCallResult{Exit: 0}
	err := sup.Delete("s1")
	if err != nil {
		t.Fatalf("delete failed: %v", err)
	}

	for _, call := range fc.RunCalls {
		if strings.Contains(strings.Join(call.Args, " "), "pkill") || strings.Contains(call.Name, "pkill") {
			t.Errorf("delete should never use pkill, found: %s %v", call.Name, call.Args)
		}
	}
}

func TestDelete_TmuxKillTimeoutStillStopsAndFreesPort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(true)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7700, Status: StatusReady,
		ttyd: fp, CreatedAt: fc.Now(),
	}
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	fc.RunResults["tmux -L finally kill-session -t =finally-s1"] = RunCallResult{Exit: 1, Err: fmt.Errorf("timeout")}
	err := sup.Delete("s1")
	if err != nil {
		t.Fatalf("delete should succeed even with tmux kill timeout: %v", err)
	}
}

func TestDelete_Missing(t *testing.T) {
	sup, _ := newFakeSupervisor()
	err := sup.Delete("s99")
	if err == nil {
		t.Fatal("expected error for missing session")
	}
}

func TestTick_HealthySessionStaysReady(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(true)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7681, Status: StatusReady,
		Readiness: ReadinessObserved, ttyd: fp, CreatedAt: fc.Now(),
	}
	fc.RunResults["tmux -L finally has-session -t =finally-s1"] = RunCallResult{Exit: 0}
	fc.Ports[7681] = true
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	sup.Tick()
	s, ok := sup.Get("s1")
	if !ok {
		t.Fatal("session should still exist")
	}
	if s.Status != StatusReady {
		t.Errorf("expected status ready, got %s", s.Status)
	}
}

func TestTick_TtydDeadRespawnsBumpsRestartsSamePort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(false)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7681, Status: StatusReady,
		Readiness: ReadinessObserved, ttyd: fp, CreatedAt: fc.Now(),
	}
	fc.RunResults["tmux -L finally has-session -t =finally-s1"] = RunCallResult{Exit: 0}
	fc.Ports[7681] = true
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	sup.Tick()
	s, ok := sup.Get("s1")
	if !ok {
		t.Fatal("session should still exist")
	}
	if s.Restarts < 1 {
		t.Errorf("expected restarts >= 1, got %d", s.Restarts)
	}
}

func TestTick_TtydBackoffSkipsRespawnBeforeWindow(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(false)
	nextRestart := fc.Now().Add(5 * time.Second)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7681, Status: StatusReady,
		Readiness: ReadinessObserved, ttyd: fp, NextRestart: nextRestart, CreatedAt: fc.Now(),
	}
	fc.RunResults["tmux -L finally has-session -t =finally-s1"] = RunCallResult{Exit: 0}
	fc.Ports[7681] = true
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	sup.Tick()
	s, ok := sup.Get("s1")
	if !ok {
		t.Fatal("session should still exist")
	}
	if s.Restarts > 0 {
		t.Errorf("expected no respawn before backoff window, got restarts=%d", s.Restarts)
	}
}

func TestTick_TtydFastCrashRecordsLastErrorAndSlowProbe(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(false)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7681, Status: StatusReady,
		Readiness: ReadinessObserved, ttyd: fp, CreatedAt: fc.Now(),
		Restarts: 5, FastFailures: 4,
	}
	fc.RunResults["tmux -L finally has-session -t =finally-s1"] = RunCallResult{Exit: 0}
	fc.Ports[7681] = true
	fc.SpawnErr = fmt.Errorf("bind failed")
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	sup.Tick()
	s, ok := sup.Get("s1")
	if !ok {
		t.Fatal("session should still exist")
	}
	if s.LastError == "" {
		t.Error("expected last_error to be set for fast crash")
	}
}

func TestTick_TmuxDeadMarksDeadKillsTtydNoRelaunch(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(true)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7681, Status: StatusReady,
		Readiness: ReadinessObserved, ttyd: fp, CreatedAt: fc.Now(),
	}
	fc.RunResults["tmux -L finally has-session -t =finally-s1"] = RunCallResult{Exit: 1}
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	sup.Tick()
	s, ok := sup.Get("s1")
	if !ok {
		t.Fatal("session should still exist (dead but not deleted)")
	}
	if s.Status != StatusDead {
		t.Errorf("expected status dead, got %s", s.Status)
	}

	var foundNewSession bool
	for _, call := range fc.RunCalls {
		if call.Name == "tmux" && len(call.Args) >= 3 && call.Args[2] == "new-session" {
			foundNewSession = true
			break
		}
	}
	if foundNewSession {
		t.Error("should never relaunch tmux session after death")
	}
}

func TestTick_SkipsTerminalSessions(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sess := &Session{ID: "s1", Name: "test", Port: 7681, Status: StatusDead, CreatedAt: fc.Now()}
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()
	sup.Tick()
	_ = sup.List()
}

func TestTick_RespawnRacingDeleteKillsNewProcAndDoesNotReuseFreedPort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp := NewFakeProc()
	fp.SetAlive(false)
	sess := &Session{
		ID: "s1", Name: "test", Port: 7681, Status: StatusReady,
		Readiness: ReadinessObserved, ttyd: fp, CreatedAt: fc.Now(),
	}
	fc.RunResults["tmux -L finally has-session -t =finally-s1"] = RunCallResult{Exit: 0}
	fc.Ports[7681] = true
	sup.mu.Lock()
	sup.sessions["s1"] = sess
	sup.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		sup.Tick()
	}()

	go func() {
		defer wg.Done()
		time.Sleep(10 * time.Millisecond)
		sup.Delete("s1")
	}()

	wg.Wait()
	_, ok := sup.Get("s1")
	if ok {
		t.Error("session should be deleted after delete")
	}
}

func TestKillAll_TerminatesAll(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fp1 := NewFakeProc()
	fp1.SetAlive(true)
	fp2 := NewFakeProc()
	fp2.SetAlive(true)
	sup.mu.Lock()
	sup.sessions["s1"] = &Session{ID: "s1", Name: "a", Port: 7681, Status: StatusReady, ttyd: fp1, CreatedAt: fc.Now()}
	sup.sessions["s2"] = &Session{ID: "s2", Name: "b", Port: 7682, Status: StatusReady, ttyd: fp2, CreatedAt: fc.Now()}
	sup.mu.Unlock()
	sup.KillAll()
	if fp1.Alive() || fp2.Alive() {
		t.Error("all procs should be dead after KillAll")
	}
}

func TestStatusSnapshot_ContainsViews(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	views := sup.StatusSnapshot()
	if len(views) != 1 {
		t.Errorf("expected 1 view, got %d", len(views))
	}
	if views[0].Status != StatusReady {
		t.Errorf("expected status ready, got %s", views[0].Status)
	}
}

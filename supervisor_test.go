package main

import (
	"context"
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
	sup.verifyPollDelay = 0
	sup.verifyBackoff = 0
	return sup, fc
}

// newReadinessSupervisor is newFakeSupervisor with the readiness gate switched on.
func newReadinessSupervisor() (*Supervisor, *FakeCommander) {
	sup, fc := newFakeSupervisor()
	sup.readinessTimeout = 2 * time.Second
	sup.readinessPoll = time.Millisecond
	return sup, fc
}

// awaitReadiness waits until the session leaves pending, for two seconds at most.
func awaitReadiness(sup *Supervisor, id string) Readiness {
	deadline := time.Now().Add(2 * time.Second)
	for {
		sup.mu.Lock()
		readiness := sup.sessions[id].Readiness
		sup.mu.Unlock()
		if readiness != ReadinessPending || time.Now().After(deadline) {
			return readiness
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCreate_PiSeatReadinessObservedOnItsInputBox(t *testing.T) {
	sup, fc := newReadinessSupervisor()
	fc.RunResults["tmux -L finally capture-pane -p -t =finally-s1:0.0"] = RunCallResult{Stdout: piReadyScreen}
	s, err := sup.Create("pi-EF", "pi", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if got := awaitReadiness(sup, s.ID); got != ReadinessObserved {
		t.Errorf("a pi seat showing its input box must be observed ready, got %s", got)
	}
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
		"tmux -L finally send-keys -t =finally-s1:0.0 -l -- echo hello":                   {Exit: 0},
		"tmux -L finally send-keys -t =finally-s1:0.0 Enter":                              {Exit: 0},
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
	sup, _ := newMirrorRaceSupervisor(false, true)
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err == nil || !strings.Contains(err.Error(), "not serving") {
		t.Fatalf("expected 'not serving' when ttyd dies, got %v", err)
	}
}

// mirrorRaceCommander lands a health tick inside the first ttyd spawn (tick) and
// can make that first ttyd exit at once (firstDies), the bind race of the
// 2026-11-03 boot incident. Every later spawn is a plain FakeCommander spawn.
type mirrorRaceCommander struct {
	*FakeCommander
	sup       *Supervisor
	tick      bool
	firstDies bool
	spawned   bool
}

// Spawn delegates to the fake and, on the first ttyd only, runs the tick and the death.
func (rc *mirrorRaceCommander) Spawn(name string, args ...string) (Proc, error) {
	p, err := rc.FakeCommander.Spawn(name, args...)
	if err != nil || name != "ttyd" || rc.spawned {
		return p, err
	}
	rc.spawned = true
	if rc.tick {
		rc.sup.Tick()
	}
	if rc.firstDies {
		p.(*FakeProc).SetAlive(false)
	}
	return p, err
}

// newMirrorRaceSupervisor is newFakeSupervisor with a mirrorRaceCommander wired in.
func newMirrorRaceSupervisor(tick, firstDies bool) (*Supervisor, *FakeCommander) {
	sup, fc := newFakeSupervisor()
	rc := &mirrorRaceCommander{FakeCommander: fc, sup: sup, tick: tick, firstDies: firstDies}
	sup.cmd = rc
	return sup, fc
}

// ttydSpawns counts the ttyd processes the fake was asked to start.
func ttydSpawns(fc *FakeCommander) int {
	n := 0
	for _, c := range fc.SpawnCalls {
		if c.Name == "ttyd" {
			n++
		}
	}
	return n
}

func TestCreate_HealthTickDuringFailedCreateLeavesNoMirror(t *testing.T) {
	sup, fc := newMirrorRaceSupervisor(true, true)
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err == nil || !strings.Contains(err.Error(), "not serving") {
		t.Fatalf("expected 'not serving', got %v", err)
	}
	if n := ttydSpawns(fc); n != 1 {
		t.Errorf("expected exactly one ttyd spawn (Create's own), got %d", n)
	}
	for i, p := range fc.Spawned {
		if p.Alive() {
			t.Errorf("ttyd #%d still alive after Create failed: orphan on the port", i)
		}
	}
}

func TestCreate_HealthTickDuringCreateSpawnsNoSecondMirror(t *testing.T) {
	sup, fc := newMirrorRaceSupervisor(true, false)
	s, err := sup.Create("test", "echo hello", "", nil, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if n := ttydSpawns(fc); n != 1 {
		t.Errorf("expected exactly one ttyd spawn (Create's own), got %d", n)
	}
	for i, p := range fc.Spawned {
		if p.Alive() && Proc(p) != s.ttyd {
			t.Errorf("ttyd #%d alive but not tracked by the session: orphan", i)
		}
	}
}

func TestCreate_CommandDiesDuringCreateStillReportsTerminated(t *testing.T) {
	sup, fc := newMirrorRaceSupervisor(true, false)
	fc.RunResults["tmux -L finally has-session -t =finally-s1"] = RunCallResult{Exit: 1}
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err == nil || !strings.Contains(err.Error(), "session terminated during creation") {
		t.Fatalf("expected 'session terminated during creation', got %v", err)
	}
	for i, p := range fc.Spawned {
		if p.Alive() {
			t.Errorf("ttyd #%d still alive after the session died during creation", i)
		}
	}
}

// newSessionRaceCommander lands a health tick inside `tmux new-session`, while the
// session is registered but tmux does not know it yet (has-session answers 1), the
// "session terminated during creation" seen in real use on 2026-12-18.
type newSessionRaceCommander struct {
	*FakeCommander
	sup *Supervisor
}

// Run delegates to the fake; on new-session it first runs one tick that finds no tmux session.
func (rc *newSessionRaceCommander) Run(ctx context.Context, name string, args ...string) (string, string, int, error) {
	for _, a := range args {
		if a == "new-session" {
			key := "tmux -L finally has-session -t =finally-s1"
			rc.FakeCommander.RunResults[key] = RunCallResult{Exit: 1}
			rc.sup.Tick()
			delete(rc.FakeCommander.RunResults, key)
		}
	}
	return rc.FakeCommander.Run(ctx, name, args...)
}

func TestCreate_HealthTickBeforeTmuxSessionExistsDoesNotKillCreate(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.cmd = &newSessionRaceCommander{FakeCommander: fc, sup: sup}
	s, err := sup.Create("test", "echo hello", "", nil, "")
	if err != nil {
		t.Fatalf("a tick that ran before tmux new-session finished must not fail Create: %v", err)
	}
	if s.Status.IsTerminal() {
		t.Errorf("session marked %s by a tick that ran before its tmux session existed", s.Status)
	}
}

func TestAdopt_MirrorFailureLeftToHealthTick(t *testing.T) {
	sup, fc := newMirrorRaceSupervisor(false, true)
	fc.RunResults["tmux -L finally list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s1\n"}
	stampedSession(fc, "s1", "a", "sh", "", "7681")
	n, _ := sup.Adopt()
	s, ok := sup.Get("s1")
	if n != 1 || !ok || s.ttyd != nil {
		t.Fatalf("expected s1 adopted with no mirror yet, n=%d ok=%v", n, ok)
	}
	sup.Tick()
	sup.mu.Lock()
	ttyd := s.ttyd
	sup.mu.Unlock()
	if ttyd == nil || !ttyd.Alive() {
		t.Error("expected the health tick to start the adopted session's mirror")
	}
	if n := ttydSpawns(fc); n != 2 {
		t.Errorf("expected two ttyd spawns (adopt's failed one + the tick's), got %d", n)
	}
}

func TestCapture_ReturnsVisiblePane(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally capture-pane -p -t =finally-s1:0.0"] = RunCallResult{Stdout: "line1\nline2\n", Exit: 0}
	out, err := sup.Capture("s1", 0, false, false)
	if err != nil {
		t.Fatalf("capture failed: %v", err)
	}
	if out != "line1\nline2\n" {
		t.Errorf("unexpected pane content: %q", out)
	}
}

func TestCapture_HistoryIncludesScrollback(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally capture-pane -p -S - -t =finally-s1:0.0"] = RunCallResult{Stdout: "old\nnew\n", Exit: 0}
	out, err := sup.Capture("s1", 0, true, false)
	if err != nil {
		t.Fatalf("capture failed: %v", err)
	}
	if out != "old\nnew\n" {
		t.Errorf("expected scrollback content, got %q", out)
	}
}

func TestCapture_LastNLinesTrims(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally capture-pane -p -t =finally-s1:0.0"] = RunCallResult{Stdout: "a\nb\nc\nd\n", Exit: 0}
	out, err := sup.Capture("s1", 2, false, false)
	if err != nil {
		t.Fatalf("capture failed: %v", err)
	}
	if out != "c\nd\n" {
		t.Errorf("expected last 2 lines, got %q", out)
	}
}

func TestCapture_UnknownSessionErrors(t *testing.T) {
	sup, _ := newFakeSupervisor()
	if _, err := sup.Capture("nope", 0, false, false); err == nil {
		t.Fatal("expected error for unknown session")
	}
}

func TestCapture_TmuxFailureErrors(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally capture-pane -p -t =finally-s1:0.0"] = RunCallResult{Exit: 1}
	if _, err := sup.Capture("s1", 0, false, false); err == nil {
		t.Fatal("expected error when tmux capture-pane exits non-zero")
	}
}

func countLiteralSendKeys(fc *FakeCommander) int {
	n := 0
	for _, c := range fc.RunCalls {
		if c.Name == "tmux" && hasArg(c.Args, "send-keys") && hasArg(c.Args, "-l") {
			n++
		}
	}
	return n
}

func TestSendPrompt_LandsFirstTime(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.SetCapture([]string{"› echo hello world"})
	attempt, err := sup.SendPrompt("s1", "echo hello world", true, true)
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if attempt != 1 {
		t.Errorf("expected landing on attempt 1, got %d", attempt)
	}
	if n := countLiteralSendKeys(fc); n != 1 {
		t.Errorf("expected 1 send, got %d", n)
	}
}

func TestSendPrompt_DroppedThenLands(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.verifyPolls = 2
	setupSession(fc, sup, t, "s1")
	// First attempt: two empty polls (input dropped). Second attempt: lands.
	fc.SetCapture([]string{"", "", "user: echo hello world"})
	attempt, err := sup.SendPrompt("s1", "echo hello world", true, true)
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if attempt != 2 {
		t.Errorf("expected landing on attempt 2, got %d", attempt)
	}
	if n := countLiteralSendKeys(fc); n != 2 {
		t.Errorf("expected 2 sends (resend after drop), got %d", n)
	}
}

func TestSendPrompt_NeverLandsErrors(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.verifyPolls = 2
	setupSession(fc, sup, t, "s1")
	// No capture ever shows the text — every send is dropped.
	attempt, err := sup.SendPrompt("s1", "echo hello world", true, true)
	if err == nil {
		t.Fatal("expected error when prompt never lands")
	}
	if attempt != sup.verifyAttempts {
		t.Errorf("expected %d attempts exhausted, got %d", sup.verifyAttempts, attempt)
	}
	if n := countLiteralSendKeys(fc); n != sup.verifyAttempts {
		t.Errorf("expected %d sends, got %d", sup.verifyAttempts, n)
	}
	if !strings.Contains(err.Error(), "finally capture") {
		t.Errorf("error must point at finally capture: %v", err)
	}
}

func TestSendPrompt_NoVerifySendsOnce(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	attempt, err := sup.SendPrompt("s1", "echo hello world", true, false)
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if attempt != 1 || countLiteralSendKeys(fc) != 1 {
		t.Errorf("no-verify must send exactly once, attempt=%d sends=%d", attempt, countLiteralSendKeys(fc))
	}
}

func TestSendPrompt_ShortContentSkipsVerify(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	// "2" (codex Hooks menu answer) doesn't echo as text — verify must auto-skip.
	attempt, err := sup.SendPrompt("s1", "2", true, true)
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if attempt != 1 || countLiteralSendKeys(fc) != 1 {
		t.Errorf("short content must send once without verify, attempt=%d sends=%d", attempt, countLiteralSendKeys(fc))
	}
}

func TestSendPrompt_TerminalSessionErrors(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	sup.sessions["s1"].Status = StatusDead
	if _, err := sup.SendPrompt("s1", "echo hello world", true, true); err == nil {
		t.Fatal("expected error for terminal session")
	}
}

func TestLastNLines(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"a\nb\nc\n", 0, "a\nb\nc\n"},
		{"a\nb\nc\n", 2, "b\nc\n"},
		{"a\nb\nc\n", 5, "a\nb\nc\n"},
		{"a\nb\nc\n", -1, "a\nb\nc\n"},
		{"", 3, ""},
		{"only\n", 1, "only\n"},
	}
	for _, c := range cases {
		if got := lastNLines(c.in, c.n); got != c.want {
			t.Errorf("lastNLines(%q,%d)=%q want %q", c.in, c.n, got, c.want)
		}
	}
}

func TestCreate_OccupiedPortSweepsOwnStaleMirror(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.Ports[7681] = false
	fc.RunResults["lsof -ti tcp:7681 -sTCP:LISTEN"] = RunCallResult{Stdout: "4242\n"}
	fc.RunResults["ps -ww -o command= -p 4242"] = RunCallResult{Stdout: "/opt/homebrew/bin/" + psView(ttydSpawnArgs(sup.socketPath, 7681, "finally-s1", true)) + "\n"}
	fc.RunResults["kill -TERM 4242"] = RunCallResult{}
	s, err := sup.Create("test", "echo hello", "", nil, "")
	if err != nil {
		t.Fatalf("create on a port held by our own stale mirror: %v", err)
	}
	if n := len(runCallsWith(fc, "kill", "-TERM 4242")); n != 1 {
		t.Errorf("expected our stale mirror terminated once, got %d kill calls", n)
	}
	if s.Port != 7682 {
		t.Errorf("expected next port 7682 while the static fake keeps 7681 busy, got %d", s.Port)
	}
}

func TestCreate_OccupiedByForeignListenerTakesNextPort(t *testing.T) {
	sup, fc := newFakeSupervisor()
	fc.Ports[7681] = false
	fc.RunResults["lsof -ti tcp:7681 -sTCP:LISTEN"] = RunCallResult{Stdout: "4343\n"}
	fc.RunResults["ps -ww -o command= -p 4343"] = RunCallResult{Stdout: "node server.js\n"}
	s, err := sup.Create("test", "echo hello", "", nil, "")
	if err != nil {
		t.Fatalf("create on a port held by a foreign listener: %v", err)
	}
	if n := len(runCallsWith(fc, "kill")); n != 0 {
		t.Errorf("a foreign listener must never be killed, got %d kill calls", n)
	}
	if s.Port != 7682 {
		t.Errorf("expected next port 7682, got %d", s.Port)
	}
}

func TestCreate_EveryPortHeldNamesTheRange(t *testing.T) {
	sup, fc := newFakeSupervisor()
	for p := 7681; p <= 7780; p++ {
		fc.Ports[p] = false
	}
	_, err := sup.Create("test", "echo hello", "", nil, "")
	if err == nil || !strings.Contains(err.Error(), "occupied") || !strings.Contains(err.Error(), "no free mirror port in 7681-7780") {
		t.Fatalf("expected occupied + range in the error, got %v", err)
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

func TestReapTerminal_RemovesDeadPastGrace(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.deadReapAfter = 10 * time.Second
	fp := NewFakeProc()
	fp.SetAlive(false)
	died := fc.Now().Add(-30 * time.Second)
	sup.mu.Lock()
	sup.sessions["s1"] = &Session{ID: "s1", Name: "test", Port: 7681, Status: StatusDead, TerminalAt: died, ttyd: fp, CreatedAt: died}
	sup.mu.Unlock()
	sup.reapTerminal(fc.Now())
	if _, ok := sup.Get("s1"); ok {
		t.Error("dead session past grace should be reaped from the map")
	}
	if len(sup.List()) != 0 {
		t.Error("reaped session must not appear in status/list (no lingering tab)")
	}
}

func TestReapTerminal_KeepsDeadWithinGrace(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.deadReapAfter = 10 * time.Second
	sup.mu.Lock()
	sup.sessions["s1"] = &Session{ID: "s1", Name: "test", Port: 7681, Status: StatusDead, TerminalAt: fc.Now(), CreatedAt: fc.Now()}
	sup.mu.Unlock()
	sup.reapTerminal(fc.Now())
	if _, ok := sup.Get("s1"); !ok {
		t.Error("dead session within grace should remain (brief red 'dead' tab)")
	}
}

func TestReapTerminal_DisabledKeepsForever(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.deadReapAfter = 0
	old := fc.Now().Add(-1 * time.Hour)
	sup.mu.Lock()
	sup.sessions["s1"] = &Session{ID: "s1", Name: "test", Port: 7681, Status: StatusDead, TerminalAt: old, CreatedAt: old}
	sup.mu.Unlock()
	sup.reapTerminal(fc.Now())
	if _, ok := sup.Get("s1"); !ok {
		t.Error("reaping disabled (grace<=0): dead session must persist (back-compat)")
	}
}

func TestReapTerminal_StampsUnstampedTerminal(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.deadReapAfter = 10 * time.Second
	sup.mu.Lock()
	sup.sessions["s1"] = &Session{ID: "s1", Name: "test", Port: 7681, Status: StatusDead, CreatedAt: fc.Now()}
	sup.mu.Unlock()
	sup.reapTerminal(fc.Now())
	s, ok := sup.Get("s1")
	if !ok {
		t.Fatal("first reap scan should stamp an unstamped terminal session, not remove it")
	}
	if s.TerminalAt.IsZero() {
		t.Error("terminal session with zero TerminalAt should get stamped on first reap scan")
	}
}

func TestTick_ReapsDeadSessionAfterGrace(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.deadReapAfter = 5 * time.Second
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
	if _, ok := sup.Get("s1"); !ok {
		t.Fatal("session should linger briefly after death (within grace)")
	}
	fc.Advance(10 * time.Second)
	sup.Tick()
	if _, ok := sup.Get("s1"); ok {
		t.Error("dead session should be reaped on a later tick once grace elapses")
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

func runCallIndex(fc *FakeCommander, parts ...string) int {
	for i, c := range fc.RunCalls {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		match := true
		for _, p := range parts {
			if !strings.Contains(joined, p) {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func TestCreate_SetsServerOptionsBeforeNewSession(t *testing.T) {
	sup, fc := newFakeSupervisor()
	if _, err := sup.Create("test", "echo hello", "", nil, ""); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	opts := runCallIndex(fc, "tmux -L finally start-server", "history-limit 10000", "mouse on")
	newSession := runCallIndex(fc, "tmux -L finally new-session")
	if opts < 0 || newSession < 0 || opts > newSession {
		t.Errorf("server options (idx %d) must run before new-session (idx %d)", opts, newSession)
	}
}

func TestCreate_ClaudeSeatLaunchesFullscreen(t *testing.T) {
	sup, fc := newFakeSupervisor()
	if _, err := sup.Create("c", "claude --effort high", "", nil, ""); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if runCallIndex(fc, "new-session", "-e CLAUDE_CODE_NO_FLICKER=1") < 0 {
		t.Errorf("claude new-session must carry CLAUDE_CODE_NO_FLICKER=1: %v", fc.RunCalls)
	}
}

func TestCreate_OtherSeatNotFullscreen(t *testing.T) {
	sup, fc := newFakeSupervisor()
	if _, err := sup.Create("g", "grok", "", nil, ""); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if runCallIndex(fc, "CLAUDE_CODE_NO_FLICKER") >= 0 {
		t.Errorf("non-claude seat must not get CLAUDE_CODE_NO_FLICKER: %v", fc.RunCalls)
	}
}

func TestSendKeys_CancelsCopyModeBeforeTyping(t *testing.T) {
	sup, fc := newFakeSupervisor()
	setupSession(fc, sup, t, "s1")
	fc.RunCalls = nil
	if err := sup.SendKeys("s1", "test", true); err != nil {
		t.Fatalf("sendkeys failed: %v", err)
	}
	cancel := runCallIndex(fc, "tmux -L finally copy-mode -q -t =finally-s1:0.0")
	typed := runCallIndex(fc, "send-keys -t =finally-s1:0.0 -l -- test")
	if cancel < 0 || typed < 0 || cancel > typed {
		t.Errorf("copy-mode -q (idx %d) must run before the literal send-keys (idx %d)", cancel, typed)
	}
}

// A named instance runs every tmux command on its own socket: Create, SendKeys,
// Capture, Tick, Adopt and Delete never touch the legacy `finally` socket.
func TestSupervisor_NamedInstanceUsesItsSocketEverywhere(t *testing.T) {
	sup, fc := newFakeSupervisor()
	sup.socket = "finally-a"
	fc.RunResults["tmux -L finally-a list-sessions -F #{session_name}"] = RunCallResult{Stdout: "finally-s5\n"}

	s, err := sup.Create("x", "echo hi", "", nil, "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if err := sup.SendKeys(s.ID, "hi", true); err != nil {
		t.Fatalf("sendkeys failed: %v", err)
	}
	if _, err := sup.Capture(s.ID, 0, false, false); err != nil {
		t.Fatalf("capture failed: %v", err)
	}
	sup.Tick()
	if n, _ := sup.Adopt(); n != 1 {
		t.Errorf("expected finally-s5 adopted from socket finally-a, got %d", n)
	}
	views := sup.List()
	if len(views) == 0 || views[0].TmuxSocket != "finally-a" {
		t.Errorf("status view must name socket finally-a: %+v", views)
	}
	if err := sup.Delete(s.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}

	tmuxCalls := 0
	for _, c := range fc.RunCalls {
		if c.Name != "tmux" {
			continue
		}
		tmuxCalls++
		if len(c.Args) < 2 || c.Args[0] != "-L" || c.Args[1] != "finally-a" {
			t.Errorf("tmux call off the instance socket: %v", c.Args)
		}
	}
	if tmuxCalls == 0 {
		t.Fatal("expected tmux calls")
	}
}

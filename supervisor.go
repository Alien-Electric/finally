package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func sessionIDNum(id string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "s"))
	if err != nil {
		return 1 << 30
	}
	return n
}

// sortViewsByID gives the tab page a stable, numeric order (s2 before s10).
// Without it the sessions-map range order is random each poll, so tabs reorder.
func sortViewsByID(views []statusView) {
	sort.Slice(views, func(i, j int) bool {
		ni, nj := sessionIDNum(views[i].ID), sessionIDNum(views[j].ID)
		if ni != nj {
			return ni < nj
		}
		return views[i].ID < views[j].ID
	})
}

type Supervisor struct {
	cmd              Commander
	mu               sync.Mutex
	sessions         map[string]*Session
	nextID           int64
	portBase         int
	portCount        int
	healthInterval   time.Duration
	readinessTimeout time.Duration
	readinessPoll    time.Duration
	keyEnterDelay    time.Duration
	verifyAttempts   int
	verifyPolls      int
	verifyPollDelay  time.Duration
	verifyBackoff    time.Duration
	deadReapAfter    time.Duration
	writable         bool
	token            string
	bootID           string
	stopping         atomic.Bool
	instance         string
	socket           string
	socketPath       string
	stop             func()
}

func NewSupervisor(cmd Commander, portBase, portCount int, healthInterval, readinessTimeout, readinessPoll time.Duration, token string) *Supervisor {
	return &Supervisor{
		cmd:              cmd,
		sessions:         make(map[string]*Session),
		portBase:         portBase,
		portCount:        portCount,
		healthInterval:   healthInterval,
		readinessTimeout: readinessTimeout,
		readinessPoll:    readinessPoll,
		keyEnterDelay:    400 * time.Millisecond,
		verifyAttempts:   3,
		verifyPolls:      4,
		verifyPollDelay:  500 * time.Millisecond,
		verifyBackoff:    1 * time.Second,
		token:            token,
		instance:         "default",
		socket:           "finally",
		socketPath:       tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), "finally"),
	}
}

func (sup *Supervisor) nextSessionID() string {
	id := atomic.AddInt64(&sup.nextID, 1)
	return fmt.Sprintf("s%d", id)
}

func (sup *Supervisor) Create(name, cmdStr, cwd string, env []string, readyMarker string) (*Session, error) {
	sup.mu.Lock()
	id := sup.nextSessionID()
	used := sup.portSet()
	port, err := allocPort(used, sup.portBase, sup.portBase+sup.portCount-1)
	if err != nil {
		sup.mu.Unlock()
		return nil, fmt.Errorf("port exhausted: %w", err)
	}
	if !sup.cmd.PortAvailable(port) {
		sup.sweepStaleMirror(port)
		if !sup.mirrorPortFree(port) {
			free, err := sup.freeMirrorPort(used)
			if err != nil {
				sup.mu.Unlock()
				return nil, fmt.Errorf("port %d externally occupied and %w", port, err)
			}
			port = free
		}
	}
	used[port] = true
	session := &Session{
		ID:          id,
		Name:        name,
		Cmd:         cmdStr,
		Cwd:         cwd,
		env:         env,
		Port:        port,
		Status:      StatusStarting,
		Readiness:   ReadinessPending,
		ReadyMarker: readyMarker,
		CreatedAt:   sup.cmd.Now(),
		generation:  0,
		creating:    true,
	}
	sessionName := tmuxSessionName(id)
	sup.sessions[id] = session
	sup.mu.Unlock()

	sup.applyServerOptions()
	tmuxArgs := tmuxNewSessionArgs(sup.socket, sessionName, cwd, withSeatFixedEnv(cmdStr, env))
	tmuxCtx, tmuxCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer tmuxCancel()
	_, _, exit, err := sup.cmd.Run(tmuxCtx, "tmux", tmuxArgs...)
	if err != nil || exit != 0 {
		sup.mu.Lock()
		delete(sup.sessions, id)
		delete(used, port)
		sup.mu.Unlock()
		return nil, fmt.Errorf("tmux new-session failed: exit=%d err=%v", exit, err)
	}

	sup.mu.Lock()
	session.tmuxStarted = true
	sup.mu.Unlock()

	sup.stampSession(sessionName, name, cmdStr, cwd, port, session.CreatedAt)

	sendKeysCtx, sendKeysCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sendKeysCancel()
	_, _, exit, err = sup.cmd.Run(sendKeysCtx, "tmux", tmuxSendKeysLiteralArgs(sup.socket, sessionName, cmdStr)...)
	if err != nil || exit != 0 {
		sup.mu.Lock()
		delete(sup.sessions, id)
		sup.mu.Unlock()
		sup.killTmuxSession(sessionName)
		return nil, fmt.Errorf("tmux send-keys failed: exit=%d err=%v", exit, err)
	}

	enterCtx, enterCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer enterCancel()
	_, _, exit, err = sup.cmd.Run(enterCtx, "tmux", tmuxSendEnterArgs(sup.socket, sessionName)...)
	if err != nil || exit != 0 {
		sup.mu.Lock()
		delete(sup.sessions, id)
		sup.mu.Unlock()
		sup.killTmuxSession(sessionName)
		return nil, fmt.Errorf("tmux send-enter failed: exit=%d err=%v", exit, err)
	}

	ttydProc, err := sup.spawnMirror(port, sessionName)
	if err != nil {
		sup.mu.Lock()
		delete(sup.sessions, id)
		delete(used, port)
		sup.mu.Unlock()
		sup.killTmuxSession(sessionName)
		return nil, err
	}

	sup.mu.Lock()
	s, exists := sup.sessions[id]
	if !exists || s.Status.IsTerminal() {
		sup.mu.Unlock()
		ttydProc.Terminate(1 * time.Second)
		sup.killTmuxSession(sessionName)
		return nil, fmt.Errorf("session terminated during creation")
	}
	s.ttyd = ttydProc
	s.creating = false
	markers := defaultPromptMarkers
	if s.ReadyMarker != "" {
		markers = []string{s.ReadyMarker}
	}
	if sup.readinessTimeout <= 0 || sup.readinessPoll <= 0 {
		s.MarkReadinessTimedOut()
		sup.mu.Unlock()
		return session, nil
	}
	sup.mu.Unlock()

	go sup.readinessPollLoop(id, sessionName, markers)

	return session, nil
}

// spawnMirror starts the ttyd mirror for a session and waits until it serves on
// its port. A mirror that never serves is terminated and reported as an error.
func (sup *Supervisor) spawnMirror(port int, sessionName string) (Proc, error) {
	proc, err := sup.cmd.Spawn("ttyd", ttydSpawnArgs(sup.socketPath, port, sessionName, sup.writable)...)
	if err != nil {
		return nil, fmt.Errorf("ttyd spawn failed: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for i := 0; i < 30; i++ {
		if proc.Alive() && sup.cmd.DialPort(ctx, port, 500*time.Millisecond) {
			return proc, nil
		}
		select {
		case <-ctx.Done():
			i = 30
		case <-tick.C:
		}
	}
	proc.Terminate(1 * time.Second)
	return nil, fmt.Errorf("ttyd not serving on port %d", port)
}

// stampSession records a session's identity on the tmux session as user options,
// so a later server can adopt it. Best effort: a failed stamp is logged, the
// session still runs, it would merely be adopted unlabeled.
func (sup *Supervisor) stampSession(sessionName, name, cmdStr, cwd string, port int, created time.Time) {
	stamps := [][2]string{
		{optName, name},
		{optCmd, cmdStr},
		{optCwd, cwd},
		{optPort, strconv.Itoa(port)},
		{optCreated, created.Format(time.RFC3339)},
	}
	for _, kv := range stamps {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, _, exit, err := sup.cmd.Run(ctx, "tmux", tmuxSetOptionArgs(sup.socket, sessionName, kv[0], kv[1])...)
		cancel()
		if err != nil || exit != 0 {
			log.Printf("stamp %s on %s failed: exit=%d err=%v", kv[0], sessionName, exit, err)
		}
	}
}

func (sup *Supervisor) readOption(sessionName, key string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _, exit, err := sup.cmd.Run(ctx, "tmux", tmuxShowOptionArgs(sup.socket, sessionName, key)...)
	if err != nil || exit != 0 {
		return ""
	}
	return strings.TrimSpace(out)
}

// sessionIDFromName maps a tmux session name back to a finally id ("finally-s3"
// -> "s3"). Anything else on the socket is not ours and is left alone.
func sessionIDFromName(sessionName string) (string, bool) {
	id := strings.TrimPrefix(sessionName, "finally-")
	if id == sessionName || !strings.HasPrefix(id, "s") {
		return "", false
	}
	if _, err := strconv.Atoi(id[1:]); err != nil {
		return "", false
	}
	return id, true
}

// Adopt rebuilds the registry from the sessions already running on the finally
// tmux socket, reading the identity stamped at create time. No tmux server means
// no sessions: the registry stays empty, which is the truth after a reboot. A
// session without stamps (older binary, made by hand) is adopted under its tmux
// name with an unknown command. Adopt never kills a session.
func (sup *Supervisor) Adopt() (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _, exit, err := sup.cmd.Run(ctx, "tmux", tmuxListSessionsArgs(sup.socket)...)
	if err != nil || exit != 0 {
		return 0, nil
	}
	sup.applyServerOptions()
	adopted := 0
	for _, line := range strings.Split(out, "\n") {
		id, ok := sessionIDFromName(strings.TrimSpace(line))
		if !ok {
			continue
		}
		if sup.adoptSession(id) {
			adopted++
		}
	}
	return adopted, nil
}

func (sup *Supervisor) adoptSession(id string) bool {
	sessionName := tmuxSessionName(id)
	name := sup.readOption(sessionName, optName)
	if name == "" {
		name = sessionName
	}
	cmdStr := sup.readOption(sessionName, optCmd)
	if cmdStr == "" {
		cmdStr = "?"
	}
	cwd := sup.readOption(sessionName, optCwd)
	created, err := time.Parse(time.RFC3339, sup.readOption(sessionName, optCreated))
	if err != nil {
		created = sup.cmd.Now()
	}
	stampedPort, _ := strconv.Atoi(sup.readOption(sessionName, optPort))

	sup.sweepStaleMirror(stampedPort)

	sup.mu.Lock()
	used := sup.portSet()
	port := stampedPort
	if port < sup.portBase || port > sup.portBase+sup.portCount-1 || used[port] || !sup.mirrorPortFree(port) {
		port, err = sup.freeMirrorPort(used)
		if err != nil {
			sup.mu.Unlock()
			log.Printf("adopt %s: %v", sessionName, err)
			return false
		}
	}
	if n := sessionIDNum(id); n < 1<<30 && int64(n) > atomic.LoadInt64(&sup.nextID) {
		atomic.StoreInt64(&sup.nextID, int64(n))
	}
	session := &Session{
		ID:        id,
		Name:      name,
		Cmd:       cmdStr,
		Cwd:       cwd,
		Port:      port,
		Status:    StatusStarting,
		Readiness: ReadinessPending,
		CreatedAt: created,
	}
	sup.sessions[id] = session
	sup.mu.Unlock()

	proc, err := sup.spawnMirror(port, sessionName)
	if err != nil {
		log.Printf("adopt %s: mirror not up yet, health loop will retry: %v", sessionName, err)
		return true
	}
	sup.mu.Lock()
	session.ttyd = proc
	if sup.readinessTimeout <= 0 || sup.readinessPoll <= 0 {
		session.MarkReadinessTimedOut()
		sup.mu.Unlock()
		return true
	}
	sup.mu.Unlock()
	go sup.readinessPollLoop(id, sessionName, defaultPromptMarkers)
	return true
}

// freeMirrorPort finds the first port in range that is neither tracked by a live
// session nor held by a foreign process, for an adopted session whose stamped
// port cannot be reused.
func (sup *Supervisor) freeMirrorPort(used map[int]bool) (int, error) {
	last := sup.portBase + sup.portCount - 1
	for p := sup.portBase; p <= last; p++ {
		if !used[p] && sup.cmd.PortAvailable(p) {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free mirror port in %d-%d", sup.portBase, last)
}

// sweepStaleMirror terminates a ttyd left listening on a session's stamped port by
// a previous server (crash, SIGKILL). Only a mirror of this instance's socket is
// touched (isMirrorOf); another instance's ttyd or any other listener is left
// alone and the session gets another port instead.
func (sup *Supervisor) sweepStaleMirror(port int) {
	if port <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _, exit, err := sup.cmd.Run(ctx, "lsof", lsofListenerArgs(port)...)
	if err != nil || exit != 0 {
		return
	}
	for _, pid := range strings.Fields(out) {
		command, _, _, err := sup.cmd.Run(ctx, "ps", psCommandArgs(pid)...)
		if err != nil || !isMirrorOf(strings.TrimSpace(command), sup.socketPath) {
			continue
		}
		sup.cmd.Run(ctx, "kill", killTermArgs(pid)...)
	}
}

// mirrorPortFree re-checks a stamped port shortly after its stale mirror was
// swept, since the old ttyd needs a moment to release it.
func (sup *Supervisor) mirrorPortFree(port int) bool {
	if sup.cmd.PortAvailable(port) {
		return true
	}
	time.Sleep(300 * time.Millisecond)
	return sup.cmd.PortAvailable(port)
}

// Detach stops the ttyd mirrors and nothing else: tmux sessions and the agents
// inside keep running for the next server to adopt. The explicit kill path stays
// in KillAll (finally cleanup, finally stop, --kill-on-exit).
func (sup *Supervisor) Detach() {
	sup.mu.Lock()
	var procs []Proc
	for _, s := range sup.sessions {
		if s.ttyd != nil {
			procs = append(procs, s.ttyd)
			s.ttyd = nil
		}
	}
	sup.mu.Unlock()
	for _, p := range procs {
		p.Terminate(2 * time.Second)
	}
}

func (sup *Supervisor) readinessPollLoop(id, sessionName string, markers []string) {
	deadline := sup.cmd.Now().Add(sup.readinessTimeout)
	tick := time.NewTicker(sup.readinessPoll)
	defer tick.Stop()
	lastReady := false

	for {
		select {
		case <-tick.C:
		}
		if sup.cmd.Now().After(deadline) {
			sup.mu.Lock()
			s, ok := sup.sessions[id]
			if ok && s.Status == StatusStarting && s.Readiness == ReadinessPending {
				s.MarkReadinessTimedOut()
			}
			sup.mu.Unlock()
			return
		}

		captureCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		capture, _, exit, _ := sup.cmd.Run(captureCtx, "tmux", tmuxCaptureVisibleArgs(sup.socket, sessionName)...)
		cancel()
		if exit != 0 {
			continue
		}

		ready := isReady(capture, markers)
		if ready && lastReady {
			sup.mu.Lock()
			s, ok := sup.sessions[id]
			if ok && s.Status == StatusStarting && s.Readiness == ReadinessPending {
				s.MarkReady()
			}
			sup.mu.Unlock()
			return
		}
		lastReady = ready
	}
}

// applyServerOptions sets finally's server-wide tmux options (mouse, scrollback).
// A failure is logged, not fatal: sessions still work, only wheel scrolling suffers.
func (sup *Supervisor) applyServerOptions() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, stderr, exit, err := sup.cmd.Run(ctx, "tmux", tmuxServerOptionsArgs(sup.socket)...); err != nil || exit != 0 {
		log.Printf("tmux server options: exit=%d err=%v %s", exit, err, strings.TrimSpace(stderr))
	}
}

func (sup *Supervisor) killTmuxSession(sessionName string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sup.cmd.Run(ctx, "tmux", tmuxKillSessionArgs(sup.socket, sessionName)...)
}

func (sup *Supervisor) Get(id string) (*Session, bool) {
	sup.mu.Lock()
	defer sup.mu.Unlock()
	s, ok := sup.sessions[id]
	if !ok {
		return nil, false
	}
	return s, true
}

func (sup *Supervisor) List() []statusView {
	sup.mu.Lock()
	defer sup.mu.Unlock()
	views := make([]statusView, 0, len(sup.sessions))
	for _, s := range sup.sessions {
		views = append(views, statusViewFromSession(s, sup.socket))
	}
	sortViewsByID(views)
	return views
}

func (sup *Supervisor) SendKeys(id, text string, enter bool) error {
	sup.mu.Lock()
	s, ok := sup.sessions[id]
	if !ok {
		sup.mu.Unlock()
		return fmt.Errorf("session not found")
	}
	if s.Status.IsTerminal() {
		sup.mu.Unlock()
		return fmt.Errorf("session is terminal")
	}
	sessionName := tmuxSessionName(id)
	sup.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if _, stderr, exit, err := sup.cmd.Run(ctx, "tmux", tmuxCancelModesArgs(sup.socket, sessionName)...); err != nil || exit != 0 {
		log.Printf("cancel copy-mode on %s: exit=%d err=%v %s", sessionName, exit, err, strings.TrimSpace(stderr))
	}
	_, _, _, err := sup.cmd.Run(ctx, "tmux", tmuxSendKeysLiteralArgs(sup.socket, sessionName, text)...)
	if err != nil {
		return err
	}
	if enter {
		// Some TUIs (codex) treat an Enter that arrives in the same input burst as
		// the literal text as a newline in the composer instead of a submit. A short
		// gap lets the composer settle so Enter submits (matches the proven recipe).
		if sup.keyEnterDelay > 0 {
			time.Sleep(sup.keyEnterDelay)
		}
		enterCtx, enterCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer enterCancel()
		_, _, _, _ = sup.cmd.Run(enterCtx, "tmux", tmuxSendEnterArgs(sup.socket, sessionName)...)
	}
	return nil
}

// Capture returns the current terminal output of a session's pane. history includes
// the scrollback (capture-pane -S -); otherwise only the visible pane is returned.
// lines > 0 trims the result to the last N lines. An unknown id is an error.
func (sup *Supervisor) Capture(id string, lines int, history, ansi bool) (string, error) {
	sup.mu.Lock()
	_, ok := sup.sessions[id]
	if !ok {
		sup.mu.Unlock()
		return "", fmt.Errorf("session not found")
	}
	sessionName := tmuxSessionName(id)
	sup.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _, exit, err := sup.cmd.Run(ctx, "tmux", tmuxCapturePaneArgs(sup.socket, sessionName, history, ansi)...)
	if err != nil {
		return "", err
	}
	if exit != 0 {
		return "", fmt.Errorf("tmux capture-pane failed: exit=%d", exit)
	}
	return lastNLines(out, lines), nil
}

// lastNLines returns the last n lines of s. n <= 0 (or n >= the line count) returns
// s unchanged, so the default (n=0) is the full captured pane. The trailing newline
// is preserved so trimmed output looks identical to the raw pane.
func lastNLines(s string, n int) string {
	if n <= 0 || s == "" {
		return s
	}
	trimmed := strings.TrimRight(s, "\n")
	lines := strings.Split(trimmed, "\n")
	if n >= len(lines) {
		return s
	}
	return strings.Join(lines[len(lines)-n:], "\n") + "\n"
}

// SendPrompt delivers text to a session and verifies it landed in the pane, resending
// with backoff up to verifyAttempts times. codex (and similar TUIs) can render an input
// box while still refusing stdin during a startup update-check, so a sent prompt is
// silently dropped; verifying the echoed text — not the readiness glyph, which is
// already present — is the only reliable signal. verify=false (or text too short to
// match, e.g. a menu digit) sends once without verifying. Returns the attempt that landed.
func (sup *Supervisor) SendPrompt(id, text string, enter, verify bool) (int, error) {
	sup.mu.Lock()
	s, ok := sup.sessions[id]
	if !ok {
		sup.mu.Unlock()
		return 0, fmt.Errorf("session not found")
	}
	if s.Status.IsTerminal() {
		sup.mu.Unlock()
		return 0, fmt.Errorf("session is terminal")
	}
	name := s.Name
	sup.mu.Unlock()

	needle := promptNeedle(text)
	if !verify || needle == "" {
		return 1, sup.SendKeys(id, text, enter)
	}

	sessionName := tmuxSessionName(id)
	attempts := sup.verifyAttempts
	if attempts < 1 {
		attempts = 1
	}
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := sup.SendKeys(id, text, enter); err != nil {
			return attempt, err
		}
		if sup.promptLanded(sessionName, needle) {
			return attempt, nil
		}
		if attempt < attempts && sup.verifyBackoff > 0 {
			time.Sleep(sup.verifyBackoff)
		}
	}
	return attempts, fmt.Errorf("prompt to %s not confirmed after %d attempts — the agent may be busy or refusing input; inspect with `finally capture --name %s`", name, attempts, name)
}

// promptLanded polls the visible pane up to verifyPolls times, returning true as soon
// as needle appears. A fixed poll count (not a wall-clock deadline) keeps it
// deterministic under the fake clock in tests.
func (sup *Supervisor) promptLanded(sessionName, needle string) bool {
	for i := 0; i < sup.verifyPolls; i++ {
		if sup.verifyPollDelay > 0 {
			time.Sleep(sup.verifyPollDelay)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		capture, _, exit, _ := sup.cmd.Run(ctx, "tmux", tmuxCaptureVisibleArgs(sup.socket, sessionName)...)
		cancel()
		if exit == 0 && textLanded(capture, needle) {
			return true
		}
	}
	return false
}

func (sup *Supervisor) Delete(id string) error {
	sup.mu.Lock()
	s, ok := sup.sessions[id]
	if !ok {
		sup.mu.Unlock()
		return fmt.Errorf("session not found")
	}
	sessionName := tmuxSessionName(id)
	proc := s.ttyd
	s.MarkStopped()
	sup.mu.Unlock()

	if proc != nil {
		proc.Terminate(5 * time.Second)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sup.cmd.Run(ctx, "tmux", tmuxKillSessionArgs(sup.socket, sessionName)...)

	sup.mu.Lock()
	delete(sup.sessions, id)
	sup.mu.Unlock()
	return nil
}

func (sup *Supervisor) KillAll() {
	sup.mu.Lock()
	sessions := make([]*Session, 0, len(sup.sessions))
	ids := make([]string, 0, len(sup.sessions))
	for id, s := range sup.sessions {
		sessions = append(sessions, s)
		ids = append(ids, id)
	}
	sup.mu.Unlock()

	for _, s := range sessions {
		if s.ttyd != nil {
			s.ttyd.Terminate(5 * time.Second)
		}
	}
	for _, id := range ids {
		sup.killTmuxSession(tmuxSessionName(id))
	}
}

func (sup *Supervisor) StatusSnapshot() []statusView {
	sup.mu.Lock()
	defer sup.mu.Unlock()
	views := make([]statusView, 0, len(sup.sessions))
	for _, s := range sup.sessions {
		views = append(views, statusViewFromSession(s, sup.socket))
	}
	sortViewsByID(views)
	return views
}

func (sup *Supervisor) Tick() {
	if sup.stopping.Load() {
		return
	}
	sup.mu.Lock()
	snap := make([]*Session, 0, len(sup.sessions))
	for _, s := range sup.sessions {
		if !s.Status.IsTerminal() {
			snap = append(snap, s)
		}
	}
	sup.mu.Unlock()

	for _, s := range snap {
		sup.tickSession(s)
	}
	sup.reapTerminal(sup.cmd.Now())
}

// reapTerminal removes sessions that have been terminal (dead) for longer than the
// grace window, so their browser tabs disappear on their own instead of lingering
// forever. The grace lets a crashed session flash a red "dead" tab before it is
// swept. A terminal session with no stamp yet gets one now, starting its clock.
// deadReapAfter <= 0 disables reaping (a terminal session persists until Delete).
func (sup *Supervisor) reapTerminal(now time.Time) {
	if sup.deadReapAfter <= 0 {
		return
	}
	sup.mu.Lock()
	var dead []Proc
	for id, s := range sup.sessions {
		if !s.Status.IsTerminal() {
			continue
		}
		if s.TerminalAt.IsZero() {
			s.TerminalAt = now
			continue
		}
		if now.Sub(s.TerminalAt) >= sup.deadReapAfter {
			if s.ttyd != nil {
				dead = append(dead, s.ttyd)
				s.ttyd = nil
			}
			delete(sup.sessions, id)
		}
	}
	sup.mu.Unlock()

	for _, p := range dead {
		p.Terminate(1 * time.Second)
	}
}

func (sup *Supervisor) tickSession(s *Session) {
	sup.mu.Lock()
	s2, ok := sup.sessions[s.ID]
	if !ok || s2.Status.IsTerminal() || (s2.creating && !s2.tmuxStarted) {
		sup.mu.Unlock()
		return
	}
	s = s2
	sup.mu.Unlock()

	sessionName := tmuxSessionName(s.ID)

	tmuxCtx, tmuxCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer tmuxCancel()
	_, _, tmuxExit, _ := sup.cmd.Run(tmuxCtx, "tmux", tmuxHasSessionArgs(sup.socket, sessionName)...)
	tmuxAlive := tmuxExit == 0

	if !tmuxAlive {
		sup.mu.Lock()
		s2, ok := sup.sessions[s.ID]
		if ok && !s2.Status.IsTerminal() {
			s2.MarkDead()
			if s2.ttyd != nil {
				proc := s2.ttyd
				s2.ttyd = nil
				sup.mu.Unlock()
				proc.Terminate(5 * time.Second)
				return
			}
		}
		sup.mu.Unlock()
		return
	}

	ttydAlive := false
	if s.ttyd != nil {
		ttydAlive = s.ttyd.Alive()
	}
	dialOk := false
	if ttydAlive {
		dialCtx, dialCancel := context.WithTimeout(context.Background(), 1*time.Second)
		defer dialCancel()
		dialOk = sup.cmd.DialPort(dialCtx, s.Port, 500*time.Millisecond)
	}

	if ttydAlive && dialOk {
		// Healthy. Readiness is owned by readinessPollLoop (two-phase glyph gate);
		// the health tick must not short-circuit it.
		return
	}

	if !ttydAlive || !dialOk {
		now := sup.cmd.Now()
		sup.mu.Lock()
		s2, ok := sup.sessions[s.ID]
		if !ok || s2.Status.IsTerminal() || s2.creating {
			sup.mu.Unlock()
			return
		}

		if !s2.NextRestart.IsZero() && now.Before(s2.NextRestart) {
			sup.mu.Unlock()
			return
		}

		s2.generation++
		gen := s2.generation
		s2.RecordRestart(now)
		nextBackoff := sup.backoffFor(s2)
		s2.NextRestart = now.Add(nextBackoff)
		sup.mu.Unlock()

		ttydArgs := ttydSpawnArgs(sup.socketPath, s.Port, sessionName, sup.writable)
		newProc, err := sup.cmd.Spawn("ttyd", ttydArgs...)
		if err != nil {
			sup.mu.Lock()
			s2, ok := sup.sessions[s.ID]
			if ok && !s2.Status.IsTerminal() && s2.generation == gen {
				s2.RecordRestartError(err.Error())
				if s2.FastFailures >= 3 {
					s2.LastError = err.Error()
					log.Printf("ttyd fast-crash on %s: %v", s.ID, err)
				}
			}
			sup.mu.Unlock()
			return
		}

		sup.mu.Lock()
		s2, ok = sup.sessions[s.ID]
		if !ok || s2.Status.IsTerminal() || s2.generation != gen {
			sup.mu.Unlock()
			newProc.Terminate(1 * time.Second)
			return
		}
		if s2.ttyd != nil {
			s2.ttyd.Terminate(1 * time.Second)
		}
		s2.ttyd = newProc
		sup.mu.Unlock()
	}
}

func (sup *Supervisor) backoffFor(s *Session) time.Duration {
	d := time.Duration(s.Restarts) * 500 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

func (sup *Supervisor) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sup.Tick()
		}
	}
}

func (sup *Supervisor) portSet() map[int]bool {
	used := make(map[int]bool)
	for _, s := range sup.sessions {
		if !s.Status.IsTerminal() {
			used[s.Port] = true
		}
	}
	return used
}

// mirrorProc is one running ttyd mirror as ps shows it.
type mirrorProc struct{ PID, Command string }

// ownMirrors lists the ttyd mirrors attached to the tmux socket at socketPath and
// nothing else: not another instance's, not a pre-instance `-L finally` mirror.
func ownMirrors(cmd Commander, socketPath string) []mirrorProc {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _, exit, err := cmd.Run(ctx, "ps", psAllArgs()...)
	if err != nil || exit != 0 {
		return nil
	}
	var mirrors []mirrorProc
	for _, line := range strings.Split(out, "\n") {
		pid, command, ok := strings.Cut(strings.TrimSpace(line), " ")
		command = strings.TrimSpace(command)
		if ok && isMirrorOf(command, socketPath) {
			mirrors = append(mirrors, mirrorProc{PID: pid, Command: command})
		}
	}
	return mirrors
}

// runCleanup kills one instance: its tmux server (every session on socket) and
// the given mirrors, one pid at a time. kill-server alone would leave the ttyd
// HTTP servers holding their ports. Never a pattern kill: that hits every instance.
func runCleanup(cmd Commander, socket string, mirrors []mirrorProc) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd.Run(ctx, "tmux", tmuxKillAllArgs(socket)...)
	for _, m := range mirrors {
		cmd.Run(ctx, "kill", killTermArgs(m.PID)...)
	}
}

// runCleanupCommand is `finally cleanup --instance <n> [--apply]`: it prints what
// cleaning up instance ic means (kill-server on its socket, one kill per mirror
// attached to socketPath) and does it only when apply is set.
func runCleanupCommand(cmd Commander, out io.Writer, ic instanceConfig, socketPath string, apply bool) error {
	mirrors := ownMirrors(cmd, socketPath)
	mode, verb := "mode: DRY-RUN (pass --apply to execute)", "would:"
	if apply {
		runCleanup(cmd, ic.Socket, mirrors)
		mode, verb = "mode: APPLY", "did:"
	}
	var b strings.Builder
	fmt.Fprintln(&b, mode)
	fmt.Fprintf(&b, "%s tmux %s   (socket %s)\n", verb, strings.Join(tmuxKillAllArgs(ic.Socket), " "), socketPath)
	for _, m := range mirrors {
		fmt.Fprintf(&b, "%s kill %s   # %s\n", verb, strings.Join(killTermArgs(m.PID), " "), m.Command)
	}
	if len(mirrors) == 0 {
		fmt.Fprintf(&b, "no ttyd mirror attached to %s\n", socketPath)
	}
	if apply {
		fmt.Fprintf(&b, "finally cleanup complete: instance %s\n", ic.Name)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func tmuxKillAllArgs(socket string) []string {
	return []string{"-L", socket, "kill-server"}
}

package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSessionMarkReady(t *testing.T) {
	s := &Session{ID: "s1", Name: "test", Status: StatusStarting}
	s.MarkReady()
	if s.Status != StatusReady {
		t.Errorf("expected status ready, got %s", s.Status)
	}
	if s.Readiness != ReadinessObserved {
		t.Errorf("expected readiness observed, got %s", s.Readiness)
	}
}

func TestSessionMarkReadinessTimedOut(t *testing.T) {
	s := &Session{ID: "s1", Status: StatusStarting}
	s.MarkReadinessTimedOut()
	if s.Status != StatusReady {
		t.Errorf("expected status ready, got %s", s.Status)
	}
	if s.Readiness != ReadinessTimedOut {
		t.Errorf("expected readiness timed_out, got %s", s.Readiness)
	}
}

func TestSessionMarkTmuxDead_FromReady(t *testing.T) {
	s := &Session{ID: "s1", Status: StatusReady}
	s.MarkDead()
	if s.Status != StatusDead {
		t.Errorf("expected status dead, got %s", s.Status)
	}
}

func TestSessionMarkTmuxDead_FromStarting(t *testing.T) {
	s := &Session{ID: "s1", Status: StatusStarting}
	s.MarkDead()
	if s.Status != StatusDead {
		t.Errorf("expected status dead, got %s", s.Status)
	}
}

func TestSessionMarkStopped(t *testing.T) {
	s := &Session{ID: "s1", Status: StatusReady}
	s.MarkStopped()
	if s.Status != StatusStopped {
		t.Errorf("expected status stopped, got %s", s.Status)
	}
}

func TestSessionRecordRestart_BumpsCountAndStamp(t *testing.T) {
	s := &Session{ID: "s1"}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s.RecordRestart(now)
	if s.Restarts != 1 {
		t.Errorf("expected restarts 1, got %d", s.Restarts)
	}
	if !s.LastRestart.Equal(now) {
		t.Errorf("expected last_restart %v, got %v", now, s.LastRestart)
	}
}

func TestSessionRecordRestartError(t *testing.T) {
	s := &Session{ID: "s1"}
	s.RecordRestartError("bind failed")
	if s.LastError != "bind failed" {
		t.Errorf("expected last_error 'bind failed', got %s", s.LastError)
	}
	if s.FastFailures != 1 {
		t.Errorf("expected fast_failures 1, got %d", s.FastFailures)
	}
}

func TestSessionStatusView_Shape(t *testing.T) {
	s := &Session{
		ID: "s1", Name: "claude", Port: 7700,
		Status: StatusReady, Readiness: ReadinessObserved, Restarts: 2,
		CreatedAt: time.Now(),
	}
	sv := statusViewFromSession(s, "finally")
	data, err := json.Marshal(sv)
	if err != nil {
		t.Fatalf("failed to marshal statusView: %v", err)
	}

	json.Unmarshal(data, &struct{ Raw map[string]interface{} }{})
	for _, k := range []string{"id", "name", "tmux_alive", "ttyd_alive", "port", "url", "status", "readiness", "restarts", "last_restart", "last_error", "next_restart_at", "tmux_socket", "tmux_session"} {
		if !strings.Contains(string(data), `"`+k+`"`) {
			t.Errorf("statusView missing field %q", k)
		}
	}

	if sv.TmuxSocket != "finally" || sv.TmuxSession != "finally-s1" {
		t.Errorf("expected tmux handle finally/finally-s1, got %s/%s", sv.TmuxSocket, sv.TmuxSession)
	}

	if strings.Contains(string(data), "env") {
		t.Error("statusView must not contain env")
	}
}

func TestSessionStatusView_LastRestartNull(t *testing.T) {
	s := &Session{ID: "s1", Name: "test", Port: 7700, Status: StatusReady}
	sv := statusViewFromSession(s, "finally")
	data, err := json.Marshal(sv)
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}
	if !strings.Contains(string(data), `"last_restart":null`) {
		t.Errorf("expected last_restart null for zero time, got: %s", string(data))
	}
}

func TestSessionStatusView_NextRestartAtNull(t *testing.T) {
	s := &Session{ID: "s1", Name: "test", Port: 7700, Status: StatusReady}
	sv := statusViewFromSession(s, "finally")
	data, err := json.Marshal(sv)
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}
	if !strings.Contains(string(data), `"next_restart_at":null`) {
		t.Errorf("expected next_restart_at null, got: %s", string(data))
	}
}

func TestSessionIsTerminal(t *testing.T) {
	if !StatusDead.IsTerminal() {
		t.Error("dead should be terminal")
	}
	if !StatusStopped.IsTerminal() {
		t.Error("stopped should be terminal")
	}
	if StatusStarting.IsTerminal() {
		t.Error("starting should not be terminal")
	}
	if StatusReady.IsTerminal() {
		t.Error("ready should not be terminal")
	}
}

func TestSessionComputeBackoff(t *testing.T) {
	s := &Session{Restarts: 5}
	b := s.ComputeBackoff()
	if b != 2500*time.Millisecond {
		t.Errorf("expected 2.5s backoff, got %v", b)
	}

	s2 := &Session{Restarts: 20}
	b2 := s2.ComputeBackoff()
	if b2 != 5*time.Second {
		t.Errorf("expected max 5s backoff, got %v", b2)
	}
}

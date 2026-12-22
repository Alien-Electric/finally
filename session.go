package main

import (
	"fmt"
	"time"
)

type Status string

const (
	StatusStarting Status = "starting"
	StatusReady    Status = "ready"
	StatusDead     Status = "dead"
	StatusStopped  Status = "stopped"
)

type Readiness string

const (
	ReadinessPending  Readiness = "pending"
	ReadinessObserved Readiness = "observed"
	ReadinessTimedOut Readiness = "timed_out"
)

func (s Status) IsTerminal() bool {
	return s == StatusDead || s == StatusStopped
}

type Session struct {
	ID           string
	Name         string
	Cmd          string
	Cwd          string
	env          []string
	Port         int
	Status       Status
	ttyd         Proc
	Restarts     int
	LastRestart  time.Time
	LastError    string
	NextRestart  time.Time
	FastFailures int
	Readiness    Readiness
	ReadyMarker  string
	CreatedAt    time.Time
	TerminalAt   time.Time
	generation   int64
	creating     bool
	// tmuxStarted is set by Create once `tmux new-session` returned. Until then the
	// health tick must not ask tmux about the session: has-session would answer 1
	// and the tick would mark a session dead that was never born.
	tmuxStarted bool
}

func (s *Session) TmuxAlive() bool {
	return s.Status != StatusDead && s.Status != StatusStopped
}

func (s *Session) TtydAlive() bool {
	if s.ttyd == nil {
		return false
	}
	return s.ttyd.Alive()
}

func (s *Session) MarkReady() {
	s.Status = StatusReady
	s.Readiness = ReadinessObserved
}

func (s *Session) MarkReadinessTimedOut() {
	s.Status = StatusReady
	s.Readiness = ReadinessTimedOut
}

func (s *Session) MarkDead() {
	s.Status = StatusDead
}

func (s *Session) MarkStopped() {
	s.Status = StatusStopped
}

func (s *Session) RecordRestart(now time.Time) {
	s.Restarts++
	s.LastRestart = now
}

func (s *Session) RecordRestartError(err string) {
	s.LastError = err
	s.FastFailures++
}

func (s *Session) ComputeBackoff() time.Duration {
	backoff := time.Duration(s.Restarts) * 500 * time.Millisecond
	if backoff > 5*time.Second {
		backoff = 5 * time.Second
	}
	return backoff
}

type statusView struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Cmd           string    `json:"cmd"`
	TmuxAlive     bool      `json:"tmux_alive"`
	TtydAlive     bool      `json:"ttyd_alive"`
	Port          int       `json:"port"`
	URL           string    `json:"url"`
	Status        Status    `json:"status"`
	Readiness     Readiness `json:"readiness"`
	Restarts      int       `json:"restarts"`
	LastRestart   *string   `json:"last_restart"`
	LastError     string    `json:"last_error"`
	NextRestartAt *string   `json:"next_restart_at"`
	TmuxSocket    string    `json:"tmux_socket"`
	TmuxSession   string    `json:"tmux_session"`
}

func statusViewFromSession(s *Session, socket string) statusView {
	v := statusView{
		ID:          s.ID,
		Name:        s.Name,
		Cmd:         s.Cmd,
		TmuxAlive:   s.TmuxAlive(),
		TtydAlive:   s.TtydAlive(),
		Port:        s.Port,
		URL:         fmt.Sprintf("http://127.0.0.1:%d", s.Port),
		Status:      s.Status,
		Readiness:   s.Readiness,
		Restarts:    s.Restarts,
		LastError:   s.LastError,
		TmuxSocket:  socket,
		TmuxSession: tmuxSessionName(s.ID),
	}
	if !s.LastRestart.IsZero() {
		t := s.LastRestart.Format(time.RFC3339)
		v.LastRestart = &t
	}
	if !s.NextRestart.IsZero() {
		t := s.NextRestart.Format(time.RFC3339)
		v.NextRestartAt = &t
	}
	return v
}

package main

import (
	"strconv"
)

// tmuxSocket is the -L socket name every finally tmux command runs on. Exposed as
// a constant so status/capture can report the exact `tmux -L <socket>` coordinates.
const tmuxSocket = "finally"

func tmuxSessionName(id string) string {
	return "finally-" + id
}

func tmuxPaneTarget(sessionName string) string {
	return "=" + sessionName + ":0.0"
}

func tmuxNewSessionArgs(sessionName, cwd string, env []string) []string {
	args := []string{"-L", "finally", "new-session", "-d", "-s", sessionName, "-x", "200", "-y", "50"}
	for _, e := range env {
		args = append(args, "-e", e)
	}
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	return args
}

func tmuxSendKeysLiteralArgs(sessionName, cmd string) []string {
	return []string{"-L", "finally", "send-keys", "-t", tmuxPaneTarget(sessionName), "-l", "--", cmd}
}

func tmuxSendEnterArgs(sessionName string) []string {
	return []string{"-L", "finally", "send-keys", "-t", tmuxPaneTarget(sessionName), "Enter"}
}

// tmuxCaptureVisibleArgs captures the VISIBLE screen, not scrollback. Agent TUIs
// (claude/codex/agy/opencode) run on the alternate screen, where scrollback (-S -N)
// is empty — capturing it returned "" so the readiness prompt glyph was never found
// and every session timed out to "slow". The prompt always sits on the visible screen.
func tmuxCaptureVisibleArgs(sessionName string) []string {
	return []string{"-L", "finally", "capture-pane", "-p", "-t", tmuxPaneTarget(sessionName)}
}

// tmuxCapturePaneArgs builds a capture-pane command for `finally capture`. With
// history it adds -S - so the full scrollback is captured; otherwise only the
// visible pane is returned (same range the readiness gate reads). With ansi it adds
// -e, keeping the SGR attributes so a reader can tell dim (suggested) text from typed text.
func tmuxCapturePaneArgs(sessionName string, history, ansi bool) []string {
	args := []string{"-L", tmuxSocket, "capture-pane", "-p"}
	if ansi {
		args = append(args, "-e")
	}
	if history {
		args = append(args, "-S", "-")
	}
	return append(args, "-t", tmuxPaneTarget(sessionName))
}

// Session identity is stamped on the tmux session itself as user options, so a
// restarted server can rebuild its registry from tmux alone (tmux is the store).
const (
	optName    = "@finally_name"
	optCmd     = "@finally_cmd"
	optCwd     = "@finally_cwd"
	optPort    = "@finally_port"
	optCreated = "@finally_created"
)

// Option targets take a plain session name: tmux rejects the `=` exact-match
// prefix here ("no such session: =finally-s1"). An exact name still wins over a
// prefix match, so finally-s1 never resolves to finally-s10.
func tmuxSetOptionArgs(sessionName, key, value string) []string {
	return []string{"-L", tmuxSocket, "set-option", "-t", sessionName, key, value}
}

func tmuxShowOptionArgs(sessionName, key string) []string {
	return []string{"-L", tmuxSocket, "show-options", "-v", "-t", sessionName, key}
}

// A stale mirror is found by its port, not its argv: ttyd rewrites argv while
// parsing `-t key=value`, so the trailing `-t =<session>` is invisible to pkill.
func lsofListenerArgs(port int) []string {
	return []string{"-ti", "tcp:" + strconv.Itoa(port), "-sTCP:LISTEN"}
}

func psCommandNameArgs(pid string) []string {
	return []string{"-o", "comm=", "-p", pid}
}

func killTermArgs(pid string) []string {
	return []string{"-TERM", pid}
}

func tmuxHasSessionArgs(sessionName string) []string {
	return []string{"-L", "finally", "has-session", "-t", "=" + sessionName}
}

func tmuxKillSessionArgs(sessionName string) []string {
	return []string{"-L", "finally", "kill-session", "-t", "=" + sessionName}
}

func tmuxListSessionsArgs() []string {
	return []string{"-L", "finally", "list-sessions", "-F", "#{session_name}"}
}

// ttydSpawnArgs builds the ttyd mirror command. Read-only by default (ttyd has no
// -W, tmux attaches -r) so the browser can only watch. When writable, ttyd gets -W
// and the tmux attach drops -r, so the browser can type into the pane — needed for
// human-in-the-loop steps like answering an agent's permission menu (agy).
func ttydSpawnArgs(port int, sessionName string, writable bool) []string {
	args := []string{
		"-i", "127.0.0.1",
		"-p", strconv.Itoa(port),
		"-t", "fontSize=13",
		"-t", `theme={"background":"#000000"}`,
		"-t", "macOptionClickForcesSelection=true",
	}
	if writable {
		args = append(args, "-W")
	}
	args = append(args, "tmux", "-L", "finally", "attach")
	if !writable {
		args = append(args, "-r")
	}
	return append(args, "-t", "="+sessionName)
}

// tmuxHistoryLimit is the scrollback kept per pane. tmux reads it when a pane is
// created, so it must be set before new-session to apply.
const tmuxHistoryLimit = "10000"

// tmuxServerOptionsArgs starts the finally tmux server if needed and sets the
// server-wide options in one call: scrollback depth, and mouse mode so the wheel
// scrolls (copy-mode for plain panes, passed through to apps that want the mouse).
func tmuxServerOptionsArgs() []string {
	return []string{"-L", tmuxSocket, "start-server", ";",
		"set-option", "-g", "history-limit", tmuxHistoryLimit, ";",
		"set-option", "-g", "mouse", "on"}
}

// tmuxCancelModesArgs leaves copy-mode (or any pane mode) if a viewer scrolled
// back; otherwise send-keys would be read as copy-mode commands, not typed text.
func tmuxCancelModesArgs(sessionName string) []string {
	return []string{"-L", tmuxSocket, "copy-mode", "-q", "-t", tmuxPaneTarget(sessionName)}
}

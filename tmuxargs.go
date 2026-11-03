package main

import (
	"path/filepath"
	"strconv"
	"strings"
)

// Every tmux builder takes the -L socket name first: each finally instance runs on
// its own socket (`finally` for `default`, `finally-<name>` otherwise), and two
// supervisors may share one process (tests), so there is no package-level socket.

func tmuxSessionName(id string) string {
	return "finally-" + id
}

func tmuxPaneTarget(sessionName string) string {
	return "=" + sessionName + ":0.0"
}

func tmuxNewSessionArgs(socket, sessionName, cwd string, env []string) []string {
	args := []string{"-L", socket, "new-session", "-d", "-s", sessionName, "-x", "200", "-y", "50"}
	for _, e := range env {
		args = append(args, "-e", e)
	}
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	return args
}

func tmuxSendKeysLiteralArgs(socket, sessionName, cmd string) []string {
	return []string{"-L", socket, "send-keys", "-t", tmuxPaneTarget(sessionName), "-l", "--", cmd}
}

func tmuxSendEnterArgs(socket, sessionName string) []string {
	return []string{"-L", socket, "send-keys", "-t", tmuxPaneTarget(sessionName), "Enter"}
}

// tmuxCaptureVisibleArgs captures the VISIBLE screen, not scrollback. Agent TUIs
// (claude/codex/agy/opencode) run on the alternate screen, where scrollback (-S -N)
// is empty — capturing it returned "" so the readiness prompt glyph was never found
// and every session timed out to "slow". The prompt always sits on the visible screen.
func tmuxCaptureVisibleArgs(socket, sessionName string) []string {
	return []string{"-L", socket, "capture-pane", "-p", "-t", tmuxPaneTarget(sessionName)}
}

// tmuxCapturePaneArgs builds a capture-pane command for `finally capture`. With
// history it adds -S - so the full scrollback is captured; otherwise only the
// visible pane is returned (same range the readiness gate reads). With ansi it adds
// -e, keeping the SGR attributes so a reader can tell dim (suggested) text from typed text.
func tmuxCapturePaneArgs(socket, sessionName string, history, ansi bool) []string {
	args := []string{"-L", socket, "capture-pane", "-p"}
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
func tmuxSetOptionArgs(socket, sessionName, key, value string) []string {
	return []string{"-L", socket, "set-option", "-t", sessionName, key, value}
}

func tmuxShowOptionArgs(socket, sessionName, key string) []string {
	return []string{"-L", socket, "show-options", "-v", "-t", sessionName, key}
}

// A stale mirror is found by its port, not its argv: ttyd rewrites argv while
// parsing `-t key=value`, so ps does not show the trailing `-t =<session>`.
func lsofListenerArgs(port int) []string {
	return []string{"-ti", "tcp:" + strconv.Itoa(port), "-sTCP:LISTEN"}
}

func psCommandArgs(pid string) []string {
	return []string{"-ww", "-o", "command=", "-p", pid}
}

func psAllArgs() []string {
	return []string{"-ww", "-axo", "pid=,command="}
}

// isMirrorOf reports whether a ps command line is a ttyd mirror attached to the
// tmux socket at socketPath. An empty path matches nothing (fail-safe: no kill).
// The trailing space lets the path match when it is the last token ps shows.
func isMirrorOf(command, socketPath string) bool {
	fields := strings.Fields(command)
	if socketPath == "" || len(fields) == 0 || filepath.Base(fields[0]) != "ttyd" {
		return false
	}
	return strings.Contains(command+" ", " tmux -S "+socketPath+" ")
}

func killTermArgs(pid string) []string {
	return []string{"-TERM", pid}
}

func tmuxHasSessionArgs(socket, sessionName string) []string {
	return []string{"-L", socket, "has-session", "-t", "=" + sessionName}
}

func tmuxKillSessionArgs(socket, sessionName string) []string {
	return []string{"-L", socket, "kill-session", "-t", "=" + sessionName}
}

func tmuxListSessionsArgs(socket string) []string {
	return []string{"-L", socket, "list-sessions", "-F", "#{session_name}"}
}

// ttydSpawnArgs builds the ttyd mirror command. Read-only by default (ttyd has no
// -W, tmux attaches -r) so the browser can only watch. When writable, ttyd gets -W
// and the tmux attach drops -r, so the browser can type into the pane — needed for
// human-in-the-loop steps like answering an agent's permission menu (agy).
// The mirror attaches by absolute socket path (`tmux -S <path>`), which is its
// identity: isMirrorOf finds it in ps by that path. Keep at most three `-t k=v`
// options before it: ttyd splits each in place, and ps drops argv's tail.
func ttydSpawnArgs(socketPath string, port int, sessionName string, writable bool) []string {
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
	args = append(args, "tmux", "-S", socketPath, "attach")
	if !writable {
		args = append(args, "-r")
	}
	return append(args, "-t", "="+sessionName)
}

// tmuxHistoryLimit is the scrollback kept per pane. tmux reads it when a pane is
// created, so it must be set before new-session to apply.
const tmuxHistoryLimit = "10000"

// tmuxServerOptionsArgs starts the instance's tmux server if needed and sets the
// server-wide options in one call: scrollback depth, and mouse mode so the wheel
// scrolls (copy-mode for plain panes, passed through to apps that want the mouse).
func tmuxServerOptionsArgs(socket string) []string {
	return []string{"-L", socket, "start-server", ";",
		"set-option", "-g", "history-limit", tmuxHistoryLimit, ";",
		"set-option", "-g", "mouse", "on"}
}

// tmuxCancelModesArgs leaves copy-mode (or any pane mode) if a viewer scrolled
// back; otherwise send-keys would be read as copy-mode commands, not typed text.
func tmuxCancelModesArgs(socket, sessionName string) []string {
	return []string{"-L", socket, "copy-mode", "-q", "-t", tmuxPaneTarget(sessionName)}
}

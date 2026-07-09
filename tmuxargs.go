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
// visible pane is returned (same range the readiness gate reads).
func tmuxCapturePaneArgs(sessionName string, history bool) []string {
	args := []string{"-L", tmuxSocket, "capture-pane", "-p"}
	if history {
		args = append(args, "-S", "-")
	}
	return append(args, "-t", tmuxPaneTarget(sessionName))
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

package main

import (
	"strings"
	"testing"
)

func TestTmuxArgs_NamespaceExactTargets(t *testing.T) {
	args := tmuxNewSessionArgs("finally", "finally-s1", "", nil)
	if len(args) < 6 {
		t.Fatalf("expected at least 6 args, got %d: %v", len(args), args)
	}
	if args[0] != "-L" || args[1] != "finally" {
		t.Errorf("missing -L finally namespace: %v", args)
	}
	if args[3] != "-d" || args[4] != "-s" || args[5] != "finally-s1" {
		t.Errorf("missing -d -s finally-s1: %v", args)
	}
	if !hasArgSequence(args, "-x", "200") || !hasArgSequence(args, "-y", "50") {
		t.Errorf("expected large tmux geometry from study prototype: %v", args)
	}
}

func TestTmuxArgs_NewSessionEnvAndCwd(t *testing.T) {
	args := tmuxNewSessionArgs("finally", "finally-s1", "/tmp", []string{"FOO=bar", "BAZ=qux"})
	found := 0
	for _, a := range args {
		if a == "-e" {
			found++
		}
	}
	if found != 2 {
		t.Errorf("expected 2 -e flags, got %d: %v", found, args)
	}
	hasCwd := false
	for _, a := range args {
		if a == "-c" {
			hasCwd = true
			break
		}
	}
	if !hasCwd {
		t.Error("expected -c flag for cwd")
	}
}

func TestTmuxArgs_SendKeysLiteral(t *testing.T) {
	args := tmuxSendKeysLiteralArgs("finally", "finally-s1", "claude")
	hasTarget := false
	hasLiteral := false
	for _, a := range args {
		if a == "=finally-s1:0.0" {
			hasTarget = true
		}
		if a == "-l" {
			hasLiteral = true
		}
	}
	if !hasTarget || !hasLiteral {
		t.Errorf("expected =finally-s1:0.0 target and -l literal: %v", args)
	}
}

func TestTmuxArgs_SendEnter(t *testing.T) {
	args := tmuxSendEnterArgs("finally", "finally-s1")
	if len(args) < 4 {
		t.Fatalf("expected at least 4 args, got %d: %v", len(args), args)
	}
	if args[len(args)-1] != "Enter" {
		t.Errorf("expected last arg Enter, got %s", args[len(args)-1])
	}
}

func TestTmuxArgs_CaptureVisible(t *testing.T) {
	args := tmuxCaptureVisibleArgs("finally", "finally-s1")
	for _, a := range args {
		if a == "-S" {
			t.Errorf("readiness capture must not request scrollback (-S); alt-screen TUIs have none: %v", args)
		}
	}
	if args[len(args)-1] != tmuxPaneTarget("finally-s1") {
		t.Errorf("expected pane target last, got %s", args[len(args)-1])
	}
}

func TestTmuxArgs_CapturePaneVisible(t *testing.T) {
	args := tmuxCapturePaneArgs("finally", "finally-s1", false, false)
	if args[0] != "-L" || args[1] != "finally" {
		t.Errorf("missing -L finally namespace: %v", args)
	}
	if !hasArg(args, "capture-pane") || !hasArg(args, "-p") {
		t.Errorf("expected printable capture-pane: %v", args)
	}
	if hasArg(args, "-S") {
		t.Errorf("visible capture must not request scrollback (-S): %v", args)
	}
	if args[len(args)-1] != tmuxPaneTarget("finally-s1") {
		t.Errorf("expected pane target last, got %s", args[len(args)-1])
	}
}

func TestTmuxArgs_CapturePaneHistory(t *testing.T) {
	args := tmuxCapturePaneArgs("finally", "finally-s1", true, false)
	if !hasArgSequence(args, "-S", "-") {
		t.Errorf("history capture must request full scrollback (-S -): %v", args)
	}
	if args[len(args)-1] != tmuxPaneTarget("finally-s1") {
		t.Errorf("expected pane target last, got %s", args[len(args)-1])
	}
}

func TestTmuxArgs_HasSession(t *testing.T) {
	args := tmuxHasSessionArgs("finally", "finally-s1")
	hasTarget := false
	for _, a := range args {
		if a == "=finally-s1" {
			hasTarget = true
		}
	}
	if !hasTarget {
		t.Errorf("expected =finally-s1 target in has-session: %v", args)
	}
}

func TestTmuxArgs_KillSessionExact(t *testing.T) {
	args := tmuxKillSessionArgs("finally", "finally-s1")
	hasTarget := false
	for _, a := range args {
		if a == "=finally-s1" {
			hasTarget = true
		}
	}
	if !hasTarget {
		t.Errorf("expected =finally-s1 target in kill-session: %v", args)
	}
}

func TestTtydArgs_LocalhostBind(t *testing.T) {
	args := ttydSpawnArgs("/tmp/tmux-501/finally", 7681, "finally-s1", false)
	hasIP := false
	for _, a := range args {
		if a == "127.0.0.1" {
			hasIP = true
		}
	}
	if !hasIP {
		t.Errorf("expected 127.0.0.1 in ttyd args: %v", args)
	}
}

func TestTtydArgs_ReadOnly(t *testing.T) {
	args := ttydSpawnArgs("/tmp/tmux-501/finally", 7681, "finally-s1", false)
	if hasArg(args, "-W") {
		t.Errorf("did not expect ttyd -W write mode in observer args: %v", args)
	}
	if !hasArg(args, "-r") {
		t.Errorf("expected tmux attach -r read-only mode: %v", args)
	}
}

func TestTtydArgs_Writable(t *testing.T) {
	args := ttydSpawnArgs("/tmp/tmux-501/finally", 7681, "finally-s1", true)
	if !hasArg(args, "-W") {
		t.Errorf("writable mode must pass ttyd -W: %v", args)
	}
	if hasArg(args, "-r") {
		t.Errorf("writable mode must not attach read-only (-r): %v", args)
	}
	if !hasArg(args, "=finally-s1") {
		t.Errorf("expected attach target: %v", args)
	}
}

func TestTtydArgs_AttachExactTarget(t *testing.T) {
	args := ttydSpawnArgs("/tmp/tmux-501/finally", 7681, "finally-s1", false)
	if !hasArg(args, "=finally-s1") {
		t.Errorf("expected =finally-s1 attach target: %v", args)
	}
	if !hasArgSequence(args, "-t", "fontSize=13") {
		t.Errorf("expected study font size option: %v", args)
	}
	if !hasArgSequence(args, "-t", `theme={"background":"#000000"}`) {
		t.Errorf("expected study terminal theme option: %v", args)
	}
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func hasArgSequence(args []string, first, second string) bool {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == first && args[i+1] == second {
			return true
		}
	}
	return false
}

func TestTmuxServerOptionsArgs_MouseAndHistoryInOneCall(t *testing.T) {
	got := strings.Join(tmuxServerOptionsArgs("finally"), " ")
	want := "-L finally start-server ; set-option -g history-limit 10000 ; set-option -g mouse on"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestTmuxCancelModesArgs_QuitsCopyModeOnExactPane(t *testing.T) {
	got := strings.Join(tmuxCancelModesArgs("finally", "finally-s1"), " ")
	want := "-L finally copy-mode -q -t =finally-s1:0.0"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestTtydArgs_MacOptionDragForcesNativeSelection(t *testing.T) {
	for _, writable := range []bool{false, true} {
		args := ttydSpawnArgs("/tmp/tmux-501/finally", 7681, "finally-s1", writable)
		if !hasArgSequence(args, "-t", "macOptionClickForcesSelection=true") {
			t.Errorf("writable=%v: expected macOptionClickForcesSelection option: %v", writable, args)
		}
	}
}

// `finally capture --ansi` keeps the pane's SGR attributes (tmux -e) so a reader can tell dim
// suggestion text in an agent's input box from text the human typed.
func TestTmuxArgs_CapturePaneAnsi(t *testing.T) {
	args := tmuxCapturePaneArgs("finally", "finally-s1", false, true)
	if !hasArg(args, "-e") {
		t.Errorf("ansi capture must pass -e: %v", args)
	}
	if args[len(args)-1] != tmuxPaneTarget("finally-s1") {
		t.Errorf("expected pane target last, got %s", args[len(args)-1])
	}
	plain := tmuxCapturePaneArgs("finally", "finally-s1", false, false)
	if hasArg(plain, "-e") {
		t.Errorf("default capture must stay plain text: %v", plain)
	}
}

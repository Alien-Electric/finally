package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestHelpText_ExcludesAPIReference(t *testing.T) {
	help := helpText()
	if !strings.Contains(help, "PRECONDITIONS") {
		t.Error("help should keep the CLI section (PRECONDITIONS)")
	}
	for _, leak := range []string{"~~~|||~~~", "HTTP API", "curl -X POST", "POST   /sessions"} {
		if strings.Contains(help, leak) {
			t.Errorf("help leaked API content: %q", leak)
		}
	}
	if !strings.Contains(usageText, "HTTP API") {
		t.Error("USAGE.md must still document the HTTP API below the separator")
	}
}

func TestResolveWritable_InteractiveIsDefault(t *testing.T) {
	cases := []struct {
		name        string
		interactive bool
		readOnly    bool
		want        bool
	}{
		{"default: interactive on, read-only off -> writable", true, false, true},
		{"--read-only overrides interactive", true, true, false},
		{"--interactive=false -> watch-only", false, false, false},
		{"both off/on flags -> watch-only", false, true, false},
	}
	for _, c := range cases {
		if got := resolveWritable(c.interactive, c.readOnly); got != c.want {
			t.Errorf("%s: resolveWritable(%v,%v)=%v want %v", c.name, c.interactive, c.readOnly, got, c.want)
		}
	}
}

func TestRunCheck_WritesJSON(t *testing.T) {
	fc := &FakeCommander{
		LookPaths: map[string]string{
			"tmux":     "/usr/local/bin/tmux",
			"ttyd":     "/usr/local/bin/ttyd",
			"claude":   "/usr/local/bin/claude",
			"codex":    "/usr/local/bin/codex",
			"agy":      "/usr/local/bin/agy",
			"opencode": "/usr/local/bin/opencode",
		},
		RunResults: map[string]RunCallResult{
			"tmux --version":     {Stdout: "tmux 3.5", Exit: 0},
			"ttyd --version":     {Stdout: "ttyd 1.7.3", Exit: 0},
			"claude --version":   {Stdout: "claude 2.0", Exit: 0},
			"codex --version":    {Stdout: "codex 1.0", Exit: 0},
			"agy --version":      {Stdout: "agy 0.5", Exit: 0},
			"opencode --version": {Stdout: "opencode 0.9", Exit: 0},
		},
	}
	var buf bytes.Buffer
	runCheck(fc, &buf, true)
	out := buf.String()
	if len(out) == 0 {
		t.Error("expected json output")
	}
}

func TestRunCleanup_KillsOnlyFinallyNamespace(t *testing.T) {
	fc := &FakeCommander{
		RunResults: map[string]RunCallResult{
			"tmux -L finally kill-server": {Exit: 0},
		},
	}
	runCleanup(fc)
	found := false
	for _, call := range fc.RunCalls {
		if call.Name == "tmux" && len(call.Args) >= 2 && call.Args[0] == "-L" && call.Args[1] == "finally" {
			found = true
		}
	}
	if !found {
		t.Error("cleanup must use tmux -L finally namespace")
	}
}

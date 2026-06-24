package main

import (
	"bytes"
	"testing"
)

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

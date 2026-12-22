package main

import (
	"strings"
	"testing"
)

// The help opens with the warning: several finally instances share this machine
// and a pattern kill takes all of them down.
func TestHelpText_OpensWithNeverPkillBanner(t *testing.T) {
	help := helpText()
	banner := strings.Index(help, "!!! NEVER pkill")
	usage := strings.Index(help, "\nUSAGE\n")
	if banner < 0 || usage < 0 || banner > usage {
		t.Fatalf("the NEVER pkill banner must come before USAGE (banner at %d, USAGE at %d)", banner, usage)
	}
	if !strings.Contains(help[banner:usage], "--instance") {
		t.Errorf("the banner must name the per-instance way to stop:\n%s", help[banner:usage])
	}
}

func TestHelpText_GivesNoPkillRecipe(t *testing.T) {
	if strings.Contains(usageText, "pkill -f 'finally server'") {
		t.Error("USAGE.md must not recommend pkill -f 'finally server'")
	}
	for _, line := range strings.Split(helpText(), "\n") {
		if strings.Contains(line, "pkill") && !strings.HasPrefix(line, "!!!") {
			t.Errorf("pkill may appear only in the !!! banner, found: %q", line)
		}
	}
}

// `default` is the legacy pre-instance socket and ports; the INSTANCES row says so.
func TestHelpText_DefaultInstanceIsLabelledLegacy(t *testing.T) {
	for _, line := range strings.Split(helpText(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "default ") && strings.Contains(line, "tmux socket `finally`") {
			if !strings.Contains(line, "legacy") {
				t.Errorf("the INSTANCES default row must say legacy: %q", line)
			}
			return
		}
	}
	t.Error("INSTANCES default row not found")
}

func TestHelpText_DocumentsInstanceCommands(t *testing.T) {
	help := helpText()
	for _, want := range []string{"finally stop-server --instance", "finally cleanup --instance", "--apply"} {
		if !strings.Contains(help, want) {
			t.Errorf("help must document %q", want)
		}
	}
}

func TestHelpText_DocumentsInstancesCommand(t *testing.T) {
	help := helpText()
	for _, want := range []string{"finally instances", "try: finally status --instance", "-p <port>", "-t <token>"} {
		if !strings.Contains(help, want) {
			t.Errorf("help must document %q", want)
		}
	}
}

func TestHelpText_NamesPiAsASeat(t *testing.T) {
	help := helpText()
	for _, want := range []string{"claude, codex, agy, grok, opencode, pi", "finally run pi"} {
		if !strings.Contains(help, want) {
			t.Errorf("help must name pi as a seat: missing %q", want)
		}
	}
}

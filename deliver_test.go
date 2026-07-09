package main

import "testing"

func TestPromptNeedle_SkipsShortContent(t *testing.T) {
	for _, in := range []string{"", "2", "hi", "  a b  "} {
		if got := promptNeedle(in); got != "" {
			t.Errorf("promptNeedle(%q) = %q, want empty (too short to verify)", in, got)
		}
	}
}

func TestPromptNeedle_StripsWhitespaceAndCaps(t *testing.T) {
	if got := promptNeedle("echo hello world"); got != "echohelloworld" {
		t.Errorf("promptNeedle stripped = %q, want echohelloworld", got)
	}
	long := "abcdefghijklmnopqrstuvwxyz0123456789"
	got := promptNeedle(long)
	if len([]rune(got)) != 24 {
		t.Errorf("promptNeedle cap = %d runes, want 24: %q", len([]rune(got)), got)
	}
}

func TestTextLanded_EmptyNeedleAlwaysLands(t *testing.T) {
	if !textLanded("anything", "") {
		t.Error("empty needle (unverified input) must count as landed")
	}
}

func TestTextLanded_MatchesAcrossPrefixAndWrap(t *testing.T) {
	// Agent echoes with a glyph/user prefix and the wide pane wraps the line.
	pane := "› user asked:\necho hello wo\nrld\n  gpt · ~/x"
	if !textLanded(pane, "echohelloworld") {
		t.Errorf("needle must match despite prefix + line wrap:\n%s", pane)
	}
}

func TestTextLanded_AbsentText(t *testing.T) {
	if textLanded("checking for updates...\n› \n", "echohelloworld") {
		t.Error("dropped prompt (text absent from pane) must not count as landed")
	}
}

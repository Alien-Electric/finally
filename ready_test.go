package main

import (
	"strings"
	"testing"
)

func TestIsReady_TrailingLineMarker(t *testing.T) {
	if !isReady("hello\n> claude\n", nil) {
		t.Error("expected prompt marker > to be detected on trailing line")
	}
}

func TestIsReady_RequiresStability(t *testing.T) {
	if isReady("just text\n", nil) {
		t.Error("expected no marker match on plain text")
	}
}

func TestIsReady_Override(t *testing.T) {
	if !isReady("custom$\n", []string{"$"}) {
		t.Error("expected custom marker $ to match")
	}
}

func TestIsReady_None(t *testing.T) {
	if isReady("hello world\n", nil) {
		t.Error("expected false with no markers matching")
	}
}

func TestIsReady_Empty(t *testing.T) {
	if isReady("", nil) {
		t.Error("expected false for empty capture")
	}
	if isReady("\n\n", nil) {
		t.Error("expected false for only newlines")
	}
}

func TestIsReady_PipeMarker(t *testing.T) {
	if !isReady("┃ ready\n", nil) {
		t.Error("expected ┃ marker to match")
	}
}

// Pi's ready screen (pi 1.10.0): an empty input box drawn as two horizontal rules
// above the working-directory line and the status line. No prompt glyph anywhere.
const piReadyScreen = " Pi can explain its own features and look up its docs.\n\n" +
	"────────────────────────────────────────\n\n" +
	"────────────────────────────────────────\n" +
	"/path/to/project\n" +
	"0.0%/1.0M (auto)\n"

func TestReadinessMarkers_PiSeatIsReadyOnceItsInputBoxIsDrawn(t *testing.T) {
	if isReady(piReadyScreen, defaultPromptMarkers) {
		t.Fatal("the Pi screen must show none of the default prompt glyphs")
	}
	for _, cmd := range []string{"pi", "pi --provider x --model y"} {
		if !isReady(piReadyScreen, readinessMarkers(cmd, "")) {
			t.Errorf("%q: Pi's drawn input box must count as ready", cmd)
		}
	}
}

func TestReadinessMarkers_PiSeatIsNotReadyAtTheShellLine(t *testing.T) {
	for _, screen := range []string{"pi\nuser@host project % pi\n", "pi\n~/project ❯ pi\n", "pi\nproject> pi\n"} {
		if isReady(screen, readinessMarkers("pi", "")) {
			t.Errorf("the shell line that launches pi must not count as ready: %q", screen)
		}
	}
}

func TestReadinessMarkers_OtherSeatsKeepThePromptGlyphs(t *testing.T) {
	for _, cmd := range []string{"claude", "codex", "grok --always-approve", "pip", ""} {
		got := strings.Join(readinessMarkers(cmd, ""), " ")
		if got != strings.Join(defaultPromptMarkers, " ") {
			t.Errorf("%q: want the default prompt glyphs, got %q", cmd, got)
		}
	}
}

func TestReadinessMarkers_ExplicitMarkerWinsOverTheSeat(t *testing.T) {
	got := readinessMarkers("pi", "$")
	if len(got) != 1 || got[0] != "$" {
		t.Errorf("an explicit ready marker must be the only one, got %q", got)
	}
}

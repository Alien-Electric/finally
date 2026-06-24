package main

import (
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

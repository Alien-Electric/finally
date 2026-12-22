package main

import "strings"

var defaultPromptMarkers = []string{"❯", "›", ">", "┃"}

// seatPromptMarkers lists the ready sign of seats whose screen shows no prompt
// glyph. Pi draws its input box as two horizontal rules.
var seatPromptMarkers = map[string][]string{
	"pi": {"────"},
}

// readinessMarkers returns what a session's screen must show to count as ready:
// the caller's marker, else the seat's own, else the default prompt glyphs.
func readinessMarkers(cmd, readyMarker string) []string {
	if readyMarker != "" {
		return []string{readyMarker}
	}
	if markers, ok := seatPromptMarkers[seatType(cmd)]; ok {
		return markers
	}
	return defaultPromptMarkers
}

func isReady(capture string, markers []string) bool {
	if len(markers) == 0 {
		markers = defaultPromptMarkers
	}
	lines := strings.Split(strings.TrimRight(capture, "\n\r"), "\n")
	// Scan the last several lines, not just the trailing one: TUIs often render a
	// status bar as the final line with the prompt glyph a line or two above it.
	start := 0
	if len(lines) > 8 {
		start = len(lines) - 8
	}
	for _, line := range lines[start:] {
		for _, m := range markers {
			if strings.Contains(line, m) {
				return true
			}
		}
	}
	return false
}

package main

import "strings"

var defaultPromptMarkers = []string{"❯", "›", ">", "┃"}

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

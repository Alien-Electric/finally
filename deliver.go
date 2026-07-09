package main

import (
	"strings"
	"unicode"
)

// promptNeedle builds the substring used to confirm a prompt landed in the pane: the
// first runes of content with all whitespace removed, so a TUI that wraps or reindents
// the echoed line still matches. Returns "" when content is too short to verify
// reliably (e.g. a menu digit or single control key) — the caller then skips
// verification so a non-echoing keystroke can't trigger a resend.
func promptNeedle(content string) string {
	var runes []rune
	for _, r := range content {
		if unicode.IsSpace(r) {
			continue
		}
		runes = append(runes, r)
		if len(runes) >= 24 {
			break
		}
	}
	if len(runes) < 3 {
		return ""
	}
	return string(runes)
}

// textLanded reports whether needle appears in the pane, comparing with all whitespace
// stripped from both sides so pane line-wrapping cannot split the match and a glyph or
// user-bubble prefix on the echoed line does not defeat it. An empty needle (unverified
// input) counts as landed.
func textLanded(pane, needle string) bool {
	if needle == "" {
		return true
	}
	var b strings.Builder
	for _, r := range pane {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return strings.Contains(b.String(), needle)
}

package main

import "strings"

// seatFixedEnv lists env vars finally sets for every session of a seat type,
// regardless of the caller. Claude runs its fullscreen renderer so the mouse wheel
// scrolls the conversation while the input box stays fixed (experiments/wheel-scroll).
var seatFixedEnv = map[string][]string{
	"claude": {"CLAUDE_CODE_NO_FLICKER=1"},
}

// withSeatFixedEnv appends the seat's fixed env to env, skipping any key the
// caller already set so an explicit value always wins.
func withSeatFixedEnv(cmd string, env []string) []string {
	for _, kv := range seatFixedEnv[seatType(cmd)] {
		key := strings.SplitN(kv, "=", 2)[0]
		if !hasEnvKey(env, key) {
			env = append(env, kv)
		}
	}
	return env
}

func hasEnvKey(env []string, key string) bool {
	for _, kv := range env {
		if strings.SplitN(kv, "=", 2)[0] == key {
			return true
		}
	}
	return false
}

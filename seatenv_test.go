package main

import (
	"reflect"
	"testing"
)

func TestWithSeatFixedEnv_ClaudeGetsFullscreenRenderer(t *testing.T) {
	got := withSeatFixedEnv("claude --session-id x --effort high", nil)
	want := []string{"CLAUDE_CODE_NO_FLICKER=1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestWithSeatFixedEnv_KeepsCallerEnvAndAppends(t *testing.T) {
	got := withSeatFixedEnv("claude", []string{"FOO=bar"})
	want := []string{"FOO=bar", "CLAUDE_CODE_NO_FLICKER=1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestWithSeatFixedEnv_CallerValueWins(t *testing.T) {
	got := withSeatFixedEnv("claude", []string{"CLAUDE_CODE_NO_FLICKER=0"})
	want := []string{"CLAUDE_CODE_NO_FLICKER=0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestWithSeatFixedEnv_OtherSeatsUntouched(t *testing.T) {
	got := withSeatFixedEnv("grok --always-approve", []string{"FOO=bar"})
	want := []string{"FOO=bar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

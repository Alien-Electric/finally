package main

import (
	"strings"
	"testing"
)

func TestRenderTabPage_EmptyValidHTML(t *testing.T) {
	html := renderTabPage(nil, "boot0")
	if !strings.Contains(html, "<!DOCTYPE html>") {
		t.Error("missing doctype")
	}
	if !strings.Contains(html, "<title>Finally - Agent Orchestration</title>") {
		t.Error("missing title")
	}
}

func TestRenderTabPage_TabPerSession(t *testing.T) {
	sessions := []statusView{
		{ID: "s1", Name: "claude", Port: 7681, URL: "http://127.0.0.1:7681", Status: StatusReady},
		{ID: "s2", Name: "codex", Port: 7682, URL: "http://127.0.0.1:7682", Status: StatusStarting},
	}
	html := renderTabPage(sessions, "boot0")
	if !strings.Contains(html, "claude") || !strings.Contains(html, "codex") {
		t.Error("missing session names in output")
	}
}

func TestRenderTabPage_EscapesName(t *testing.T) {
	sessions := []statusView{
		{ID: "s1", Name: "<script>alert('xss')</script>", Port: 7681, URL: "http://127.0.0.1:7681", Status: StatusReady},
	}
	html := renderTabPage(sessions, "boot0")
	if strings.Contains(html, "<script>alert") {
		t.Error("script tag not escaped (XSS)")
	}
}

func TestRenderTabPage_EmbedsBootID(t *testing.T) {
	html := renderTabPage(nil, "abc123XY")
	if !strings.Contains(html, `const BOOT_ID = "abc123XY"`) {
		t.Error("boot id must be embedded for stale-tab reload + iframe cache-bust")
	}
}

func TestRenderTabPage_TimedOutReadinessVisible(t *testing.T) {
	sessions := []statusView{
		{ID: "s1", Name: "test", Port: 7681, URL: "http://127.0.0.1:7681", Status: StatusReady, Readiness: ReadinessTimedOut},
	}
	html := renderTabPage(sessions, "boot0")
	if !strings.Contains(html, "slow") {
		t.Error("expected 'slow' indicator for timed_out readiness")
	}
}

package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Bug J: StatusSnapshot/List iterated the sessions map, whose order Go randomizes
// per range — so the tab bar reordered every 1.5s poll ("rotating" tabs). Order
// must be stable and numeric by id (s2 before s10).
func TestStatusSnapshot_StableNumericOrder(t *testing.T) {
	sup, _ := newFakeSupervisor()
	for _, id := range []string{"s3", "s1", "s10", "s2"} {
		sup.sessions[id] = &Session{ID: id, Name: id, Port: 7000, Status: StatusReady}
	}
	want := []string{"s1", "s2", "s3", "s10"}
	for i := 0; i < 8; i++ {
		snap := sup.StatusSnapshot()
		got := make([]string, len(snap))
		for j, s := range snap {
			got[j] = s.ID
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("snapshot %d order = %v, want %v", i, got, want)
		}
	}
}

// Bug A: `finally cleanup` only ran `tmux kill-server`, leaving orphan ttyd HTTP
// servers alive and holding their ports. New sessions then fail PortAvailable and
// no tab appears. Cleanup must also sweep orphan ttyd processes.
func TestRunCleanup_SweepsOrphanTtyds(t *testing.T) {
	fc := &FakeCommander{RunResults: map[string]RunCallResult{}}
	runCleanup(fc)

	sawKillServer := false
	sawTtydSweep := false
	for _, c := range fc.RunCalls {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		if c.Name == "tmux" && strings.Contains(joined, "kill-server") {
			sawKillServer = true
		}
		if c.Name != "tmux" && strings.Contains(joined, "ttyd") && strings.Contains(joined, "finally") {
			sawTtydSweep = true
		}
	}
	if !sawKillServer {
		t.Error("cleanup must run tmux kill-server")
	}
	if !sawTtydSweep {
		t.Error("cleanup must sweep orphan ttyd processes scoped to finally (none seen)")
	}
}

// Bug B: tmux uses `-V` for its version, not `--version`. The generic checkBinary
// hardcoded `--version`, so tmux always reported unhealthy/empty version.
func TestCheckBinary_TmuxUsesDashV(t *testing.T) {
	fc := &FakeCommander{
		LookPaths:  map[string]string{"tmux": "/usr/bin/tmux"},
		RunResults: map[string]RunCallResult{"tmux -V": {Stdout: "tmux 3.6a", Exit: 0}},
	}
	r := checkBinary(fc, "tmux", "tmux")

	for _, c := range fc.RunCalls {
		for _, a := range c.Args {
			if a == "--version" {
				t.Error("tmux must not be version-probed with --version")
			}
		}
	}
	if !r.Healthy {
		t.Errorf("expected tmux healthy, got error=%q", r.Error)
	}
	if r.Version != "tmux 3.6a" {
		t.Errorf("expected version 'tmux 3.6a', got %q", r.Version)
	}
}

// Bug C: a non-zero exit code was rendered with string(rune(exit)), producing a
// raw control character instead of the decimal number.
func TestCheckBinary_NonZeroExitRendersDecimal(t *testing.T) {
	fc := &FakeCommander{
		LookPaths:  map[string]string{"ttyd": "/usr/bin/ttyd"},
		RunResults: map[string]RunCallResult{"ttyd --version": {Exit: 2}},
	}
	r := checkBinary(fc, "ttyd", "ttyd")

	if r.Healthy {
		t.Error("expected unhealthy on non-zero exit")
	}
	if !strings.Contains(r.Error, "2") {
		t.Errorf("expected decimal exit code in error, got %q", r.Error)
	}
	if strings.ContainsRune(r.Error, rune(2)) {
		t.Errorf("error still contains raw control rune from string(rune(exit)): %q", r.Error)
	}
}

// Bug D: StatusSnapshot returned a nil slice which json.Marshal renders as `null`.
// The tab page does `let sessions = null` then `sessions.some(...)` which throws,
// killing the script before polling starts — a permanently blank, unclickable page
// whenever there are zero live sessions.
func TestStatusSnapshot_EmptyIsNonNil(t *testing.T) {
	sup, _ := newFakeSupervisor()
	snap := sup.StatusSnapshot()
	if snap == nil {
		t.Fatal("StatusSnapshot must return a non-nil slice (nil marshals to null)")
	}
	b, _ := json.Marshal(map[string][]statusView{"sessions": snap})
	if strings.Contains(string(b), "null") {
		t.Errorf("status JSON contains null: %s", b)
	}
}

// Bug (panel-found): tickSession marked a starting+pending session ready the moment
// ttyd dialed, bypassing the two-phase glyph readiness gate that readinessPollLoop
// owns. Latent until the health loop is wired; wiring it activates the bypass.
// The health tick must NOT own readiness.
func TestTick_DoesNotShortCircuitReadiness(t *testing.T) {
	sup, fc := newFakeSupervisor()
	proc, _ := fc.Spawn("ttyd") // alive
	sup.sessions["s1"] = &Session{
		ID: "s1", Name: "x", Port: 7681,
		Status: StatusStarting, Readiness: ReadinessPending, ttyd: proc,
	}
	fc.Ports[7681] = true // ttyd dials fine; tmux has-session returns 0 (alive) by fake default

	sup.Tick()

	s := sup.sessions["s1"]
	if s.Readiness != ReadinessPending || s.Status != StatusStarting {
		t.Errorf("health tick must not mark readiness; got status=%s readiness=%s (readinessPollLoop owns it)", s.Status, s.Readiness)
	}
}

// Bug M: the readiness gate captured scrollback (-S -200), but agent TUIs run on
// the alternate screen where scrollback is empty — capture returned "" so the
// prompt glyph was never found and every session timed out to the "slow" badge.
// Readiness must capture the visible screen.
func TestReadinessCapture_VisibleNotScrollback(t *testing.T) {
	args := tmuxCaptureVisibleArgs("finally-s2")
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "-S") {
		t.Errorf("readiness capture must not use scrollback (-S); got %v", args)
	}
	if !strings.Contains(joined, "capture-pane") || !strings.Contains(joined, "-p") {
		t.Errorf("expected a printable capture-pane; got %v", args)
	}
}

// Bug O: isReady only checked the single trailing non-empty line, but agent TUIs
// render a status bar as the last line (e.g. "gpt-5.5 high · ~/...") with the
// prompt glyph above it → never matched → readiness always timed out ("slow").
func TestIsReady_GlyphAboveTrailingStatusBar(t *testing.T) {
	capture := "welcome\n• answer\n› \n  gpt-5.5 high · ~/src/finally"
	if !isReady(capture, defaultPromptMarkers) {
		t.Error("prompt glyph above a trailing status bar must count as ready")
	}
}

func TestIsReady_NoGlyphStillFalse(t *testing.T) {
	capture := "booting...\nloading model\n  please wait"
	if isReady(capture, defaultPromptMarkers) {
		t.Error("no prompt glyph anywhere must not be ready")
	}
}

// Bug H: docs and intuition use `finally check` / `finally cleanup` as
// subcommands, but only the --check/--cleanup flags existed, so a positional
// "check" was ignored and finally silently started the server instead.
func TestResolveMode_Subcommands(t *testing.T) {
	cases := []struct {
		name         string
		check, clean bool
		args         []string
		want         string
	}{
		{"check subcommand", false, false, []string{"check"}, "check"},
		{"cleanup subcommand", false, false, []string{"cleanup"}, "cleanup"},
		{"server subcommand serves", false, false, []string{"server"}, "serve"},
		{"check flag", true, false, nil, "check"},
		{"cleanup flag", false, true, nil, "cleanup"},
		{"no args shows usage", false, false, nil, "usage"},
		{"empty args shows usage", false, false, []string{}, "usage"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveMode(c.check, c.clean, c.args); got != c.want {
				t.Errorf("resolveMode(%v,%v,%v) = %q, want %q", c.check, c.clean, c.args, got, c.want)
			}
		})
	}
}

func TestRenderTabPage_EmptyEmitsArrayNotNull(t *testing.T) {
	html := renderTabPage(nil, "boot0")
	if !strings.Contains(html, "let sessions = []") {
		t.Error("empty snapshot must render 'let sessions = []'")
	}
	if strings.Contains(html, "let sessions = null") {
		t.Error("empty snapshot rendered 'let sessions = null' — breaks page JS")
	}
}

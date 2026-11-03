package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestValidInstanceName(t *testing.T) {
	for _, name := range []string{"default", "chameleon", "a-1", strings.Repeat("a", 32)} {
		if !validInstanceName(name) {
			t.Errorf("validInstanceName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "Epi", "a_b", "a/b", "a b", "a.b", strings.Repeat("a", 33)} {
		if validInstanceName(name) {
			t.Errorf("validInstanceName(%q) = true, want false", name)
		}
	}
}

func TestResolveInstance_DefaultIsLegacy(t *testing.T) {
	ic, err := resolveInstance("default")
	if err != nil {
		t.Fatalf("resolveInstance(default): %v", err)
	}
	want := instanceConfig{Name: "default", Socket: "finally", Port: 8088, PortBase: 7681, PortCount: 100}
	if ic != want {
		t.Errorf("resolveInstance(default) = %+v, want %+v", ic, want)
	}
}

func TestResolveInstance_NamedDerivesFromHash(t *testing.T) {
	cases := []instanceConfig{
		{Name: "chameleon", Socket: "finally-chameleon", Port: 18029, PortBase: 20725, PortCount: 25},
		{Name: "antelope", Socket: "finally-antelope", Port: 18279, PortBase: 26975, PortCount: 25},
	}
	for _, want := range cases {
		ic, err := resolveInstance(want.Name)
		if err != nil {
			t.Fatalf("resolveInstance(%q): %v", want.Name, err)
		}
		if ic != want {
			t.Errorf("resolveInstance(%q) = %+v, want %+v", want.Name, ic, want)
		}
	}
}

func TestResolveInstance_NamedRangesStayClear(t *testing.T) {
	taken := [][2]int{{7681, 7780}, {7881, 7885}, {8088, 8088}, {8098, 8098}}
	overlaps := func(lo, hi int) bool {
		for _, r := range taken {
			if lo <= r[1] && r[0] <= hi {
				return true
			}
		}
		return false
	}
	for i := 0; i < 2000; i++ {
		name := fmt.Sprintf("inst-%d", i)
		ic, err := resolveInstance(name)
		if err != nil {
			t.Fatalf("resolveInstance(%q): %v", name, err)
		}
		last := ic.PortBase + ic.PortCount - 1
		if ic.Port < 18000 || ic.Port > 18999 {
			t.Errorf("%s: HTTP port %d outside 18000-18999", name, ic.Port)
		}
		if ic.PortCount <= 0 || ic.PortBase < 20000 || last > 44999 {
			t.Errorf("%s: mirrors %d-%d outside 20000-44999", name, ic.PortBase, last)
		}
		if overlaps(ic.Port, ic.Port) || overlaps(ic.PortBase, last) {
			t.Errorf("%s: ports %d, %d-%d touch a taken port", name, ic.Port, ic.PortBase, last)
		}
	}
}

func TestResolveInstance_RejectsBadName(t *testing.T) {
	ic, err := resolveInstance("Epi")
	if err == nil {
		t.Fatalf("resolveInstance(Epi) = %+v, want error", ic)
	}
	want := `invalid finally instance "Epi": use 1-32 of [a-z0-9-]`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestTmuxSocketPath(t *testing.T) {
	if got := tmuxSocketPath("", 501, "finally"); got != "/tmp/tmux-501/finally" {
		t.Errorf(`tmuxSocketPath("", 501, finally) = %q`, got)
	}
	if got := tmuxSocketPath("/x/y/", 501, "finally-a"); got != "/x/y/tmux-501/finally-a" {
		t.Errorf(`tmuxSocketPath("/x/y/", 501, finally-a) = %q`, got)
	}
}

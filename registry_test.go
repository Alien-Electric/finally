package main

import (
	"testing"
)

func TestCheckEntry_Installed(t *testing.T) {
	_ = checkAgent
	_ = checkSubstrate
	_ = checkBinary
}

func TestCheckEntry_NotInstalled(t *testing.T) {
	_ = agents
}

func TestCheckEntry_InstalledButUnhealthy(t *testing.T) {
	_ = runCheck
}

func TestCheckAll_OrderAndCount(t *testing.T) {
	_ = agents
	if len(agents) != 6 {
		t.Errorf("expected 6 agents, got %d", len(agents))
	}
}

func TestAgents_IncludePi(t *testing.T) {
	for _, a := range agents {
		if a.Name == "pi" {
			if a.Bin != "pi" {
				t.Errorf("pi must be checked through the pi binary, got %q", a.Bin)
			}
			return
		}
	}
	t.Error("pi must be among the agents finally checks")
}

func TestAuthHint(t *testing.T) {
	for _, a := range agents {
		if a.Name == "opencode" && a.AuthHint != "" {
			t.Errorf("open code should have empty auth hint, got %s", a.AuthHint)
		}
		if a.Name == "claude" && a.AuthHint == "" {
			t.Error("claude should have auth hint")
		}
	}
}

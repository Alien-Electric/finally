package main

import (
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
)

type CheckResult struct {
	Name      string `json:"name"`
	Bin       string `json:"bin"`
	Installed bool   `json:"installed"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Healthy   bool   `json:"healthy"`
	AuthHint  string `json:"auth_hint"`
	Error     string `json:"error"`
}

var agents = []struct {
	Name, Bin, AuthHint string
}{
	{"claude", "claude", "ANTHROPIC_API_KEY"},
	{"codex", "codex", "OPENAI_API_KEY"},
	{"agy", "agy", "AGY_API_KEY"},
	{"grok", "grok", "XAI_API_KEY"},
	{"opencode", "opencode", ""},
	{"pi", "pi", ""},
}

func checkAgent(cmd Commander, entry struct{ Name, Bin, AuthHint string }) CheckResult {
	r := CheckResult{Name: entry.Name, Bin: entry.Bin}
	path, err := cmd.LookPath(entry.Bin)
	if err != nil {
		r.Installed = false
		r.Error = "not found: " + err.Error()
		return r
	}
	r.Installed = true
	r.Path = path

	ctx, cancel := context.WithTimeout(context.Background(), 5*1000*1000*1000)
	defer cancel()
	out, _, exit, err := cmd.Run(ctx, entry.Bin, "--version")
	if err != nil {
		r.Error = err.Error()
		return r
	}
	ver := strings.TrimSpace(out)
	if exit != 0 {
		r.Error = "non-zero exit: " + strconv.Itoa(exit)
		return r
	}
	r.Version = ver
	r.Healthy = true
	r.AuthHint = entry.AuthHint
	return r
}

func checkSubstrate(cmd Commander) []CheckResult {
	var results []CheckResult

	results = append(results, checkBinary(cmd, "tmux", "tmux"))
	results = append(results, checkBinary(cmd, "ttyd", "ttyd"))
	return results
}

func checkBinary(cmd Commander, name, bin string) CheckResult {
	r := CheckResult{Name: name, Bin: bin}
	path, err := cmd.LookPath(bin)
	if err != nil {
		r.Installed = false
		r.Error = "not found: " + err.Error()
		return r
	}
	r.Installed = true
	r.Path = path

	ctx, cancel := context.WithTimeout(context.Background(), 5*1000*1000*1000)
	defer cancel()

	versionFlag := "--version"
	if bin == "tmux" {
		versionFlag = "-V"
	}
	out, _, exit, err := cmd.Run(ctx, bin, versionFlag)
	if err != nil || exit != 0 {
		if err != nil {
			r.Error = err.Error()
		} else {
			r.Error = "non-zero exit: " + strconv.Itoa(exit)
		}
		return r
	}
	r.Version = strings.TrimSpace(out)
	r.Healthy = true
	return r
}

func runCheck(cmd Commander, w interface{ Write([]byte) (int, error) }, asJSON bool) {
	var results []CheckResult
	results = append(results, checkSubstrate(cmd)...)
	for _, a := range agents {
		results = append(results, checkAgent(cmd, a))
	}

	if asJSON {
		enc := json.NewEncoder(w)
		enc.Encode(map[string][]CheckResult{"checks": results})
		return
	}
	for _, r := range results {
		status := "❌"
		if r.Healthy {
			status = "✅"
		}
		w.Write([]byte(status + " " + r.Name + " (" + r.Bin + "): " + r.Version + " — " + r.Path + "\n"))
	}
}

type runEntry struct{ name string }

type runCollector struct {
	entries *[]runEntry
}

func (c *runCollector) Set(val string) error {
	*c.entries = append(*c.entries, runEntry{name: val})
	return nil
}
func (c *runCollector) String() string { return "" }
func (c *runCollector) Type() string   { return "string" }

func checkCommand(cmd *exec.Cmd) bool {
	_, err := exec.LookPath("ttyd")
	if err != nil {
		return false
	}
	for _, flag := range cmd.Args {
		if flag == "-W" {
			return true
		}
	}
	return false
}

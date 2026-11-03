package main

import (
	"fmt"
	"hash/fnv"
	"path/filepath"
	"regexp"
)

// instanceConfig is what an instance name derives: tmux socket name and default ports.
type instanceConfig struct {
	Name, Socket              string
	Port, PortBase, PortCount int
}

var instanceNameRe = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// validInstanceName reports whether name is 1-32 of [a-z0-9-].
func validInstanceName(name string) bool { return instanceNameRe.MatchString(name) }

// resolveInstance derives socket and ports: `default` keeps the legacy socket and ports,
// a named instance gets socket finally-<name> and ports from slot = fnv32a(name) % 1000.
func resolveInstance(name string) (instanceConfig, error) {
	if !validInstanceName(name) {
		return instanceConfig{}, fmt.Errorf("invalid finally instance %q: use 1-32 of [a-z0-9-]", name)
	}
	if name == "default" {
		return instanceConfig{Name: name, Socket: "finally", Port: 8088, PortBase: 7681, PortCount: 100}, nil
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	slot := int(h.Sum32() % 1000)
	return instanceConfig{Name: name, Socket: "finally-" + name, Port: 18000 + slot, PortBase: 20000 + 25*slot, PortCount: 25}, nil
}

// tmuxSocketPath is where tmux puts socket under tmpdir (TMUX_TMPDIR, "/tmp" when empty) for uid.
func tmuxSocketPath(tmpdir string, uid int, socket string) string {
	if tmpdir == "" {
		tmpdir = "/tmp"
	}
	return filepath.Join(tmpdir, fmt.Sprintf("tmux-%d", uid), socket)
}

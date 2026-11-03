package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// scratchTmuxDir is the integration suite's guard: tmux under TMUX_TMPDIR must run
// in a scratch directory strictly below /tmp, never on the live sockets in
// /tmp/tmux-<uid> (default and every instance) or anywhere else. `make
// test-integration` provides one; a bare `go test -tags integration` is refused.
func scratchTmuxDir(dir string) error {
	clean := filepath.Clean(dir)
	for _, root := range []string{"/tmp/", "/private/tmp/"} {
		if dir != "" && strings.HasPrefix(clean, root) {
			return nil
		}
	}
	return fmt.Errorf("TMUX_TMPDIR=%q is not a scratch directory under /tmp: run `make test-integration`, never against the live tmux sockets", dir)
}

func TestScratchTmuxDir(t *testing.T) {
	for _, dir := range []string{"", "/tmp", "/tmp/", "/private/tmp", "/private/tmp/", "/Users/x", "/tmp/../etc", "/tmpx/finally-itest.ab12cd", "tmp/finally-itest.ab12cd"} {
		if err := scratchTmuxDir(dir); err == nil {
			t.Errorf("TMUX_TMPDIR=%q must be refused", dir)
		}
	}
	for _, dir := range []string{"/tmp/finally-itest.ab12cd", "/private/tmp/finally-itest.ab12cd"} {
		if err := scratchTmuxDir(dir); err != nil {
			t.Errorf("TMUX_TMPDIR=%q must be accepted: %v", dir, err)
		}
	}
}

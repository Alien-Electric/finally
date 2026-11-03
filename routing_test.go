package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// runMain re-executes this test binary as `finally <args…>` (main() is only
// reachable that way: client commands exit through os.Exit). It returns the
// combined output and the exit code.
func runMain(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunMainHelper$")
	cmd.Env = append(os.Environ(), "FINALLY_MAIN_ARGS="+strings.Join(args, "\x1f"))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode()
	}
	if err != nil {
		t.Fatalf("re-exec failed: %v", err)
	}
	return string(out), 0
}

// TestRunMainHelper is not a test: it is main() for runMain's child process.
func TestRunMainHelper(t *testing.T) {
	raw, ok := os.LookupEnv("FINALLY_MAIN_ARGS")
	if !ok {
		return
	}
	os.Args = append([]string{"finally"}, strings.Split(raw, "\x1f")...)
	main()
	os.Exit(0)
}

func TestMain_RoutesStopServer(t *testing.T) {
	out, code := runMain(t, "stop-server")
	if code != 1 || !strings.Contains(out, "finally: stop-server needs --instance <name>") {
		t.Errorf("bare stop-server must refuse with exit 1, got exit %d:\n%s", code, out)
	}
	out, code = runMain(t, "stop-server", "--instance", "itest-none", "--port", "1")
	if code != 0 || !strings.Contains(out, "mode: DRY-RUN (pass --apply to execute)") ||
		!strings.Contains(out, "finally instance itest-none: nothing answers on 127.0.0.1:1; nothing to stop") {
		t.Errorf("stop-server dry run with nothing answering must say so and exit 0, got exit %d:\n%s", code, out)
	}
}

package main

import (
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	flag "github.com/spf13/pflag"
)

//go:embed USAGE.md
var usageText string

// helpText is the CLI-facing portion of USAGE.md: everything above the
// ~~~|||~~~ separator. The HTTP API reference below it stays documented in the
// file for development but is never printed by the CLI.
func helpText() string {
	cli := strings.TrimRight(strings.Split(usageText, "~~~|||~~~")[0], "\n") + "\n"
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "(current directory)"
	}
	return strings.ReplaceAll(cli, "{{CWD}}", cwd)
}

// resolveWritable decides whether browser tabs accept typing. Interactive is the
// default; --read-only forces a watch-only mirror and wins over --interactive.
func resolveWritable(interactive, readOnly bool) bool {
	return interactive && !readOnly
}

func resolveMode(check, cleanup bool, args []string) string {
	if check {
		return "check"
	}
	if cleanup {
		return "cleanup"
	}
	for _, a := range args {
		switch a {
		case "check":
			return "check"
		case "cleanup":
			return "cleanup"
		case "server":
			return "serve"
		}
	}
	return "usage"
}

func main() {
	// Client subcommands own their flags (--name/--new/--content); route them
	// before the server flag set so those flags don't collide.
	if rest := os.Args[1:]; len(rest) > 0 {
		switch rest[0] {
		case "run":
			runRunCommand(rest[1:])
			return
		case "prompt":
			runPromptCommand(rest[1:])
			return
		case "status":
			runStatusCommand(rest[1:])
			return
		case "capture":
			runCaptureCommand(rest[1:])
			return
		case "stop":
			runStopCommand(rest[1:])
			return
		}
	}

	port := flag.IntP("port", "p", 8088, "HTTP server port")
	portBase := flag.IntP("port-base", "b", 7681, "Base port for ttyd sessions")
	portCount := flag.IntP("port-count", "c", 100, "Number of ports in range")
	healthInterval := flag.DurationP("health-interval", "i", 1*time.Second, "Health check interval")
	readinessTimeout := flag.DurationP("readiness-timeout", "r", 15*time.Second, "Readiness gate timeout")
	token := flag.StringP("token", "t", "", "Bearer token for API auth")
	interactive := flag.BoolP("interactive", "I", true, "Browser terminals accept typing (the default). Use --read-only for a watch-only mirror")
	readOnly := flag.BoolP("read-only", "R", false, "Watch-only mirror: browser tabs cannot type. Overrides --interactive")
	cleanupStale := flag.BoolP("cleanup-stale", "C", false, "Kill sessions left on the tmux socket at startup instead of adopting them")
	killOnExit := flag.BoolP("kill-on-exit", "x", false, "Kill tmux sessions (agents) when the server exits. Default: they survive for the next server to adopt")
	jsonOutput := flag.BoolP("json", "j", false, "Output check as JSON")
	checkCmd := flag.BoolP("check", "k", false, "Run health check and exit")
	cleanupCmd := flag.BoolP("cleanup", "K", false, "Kill all finally-namespaced tmux sessions and exit")
	help := flag.BoolP("help", "h", false, "Show usage and exit")

	flag.Parse()

	if *help {
		fmt.Fprint(os.Stdout, helpText())
		return
	}

	cmd := &RealCommander{}

	switch resolveMode(*checkCmd, *cleanupCmd, flag.Args()) {
	case "usage":
		fmt.Fprint(os.Stdout, helpText())
		return
	case "check":
		runCheck(cmd, os.Stdout, *jsonOutput)
		return
	case "cleanup":
		runCleanup(cmd)
		fmt.Fprintln(os.Stdout, "finally cleanup complete")
		return
	}

	sup := NewSupervisor(cmd, *portBase, *portCount, *healthInterval, *readinessTimeout, 300*time.Millisecond, *token)
	sup.writable = resolveWritable(*interactive, *readOnly)
	sup.deadReapAfter = 3 * time.Second
	sup.bootID = randSuffix(8)

	if *cleanupStale {
		runCleanup(cmd)
	} else if n, _ := sup.Adopt(); n > 0 {
		fmt.Fprintf(os.Stdout, "adopted %d running session(s) from tmux\n", n)
	}

	mux := newMux(sup)
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	srv := &http.Server{Addr: addr, Handler: mux}

	// SIGHUP (terminal closed) takes the same path as SIGTERM/SIGINT: stop serving,
	// drop the mirrors, leave the agents running for the next server to adopt.
	sigCtx, sigCancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer sigCancel()

	// ListenAndServe returns as soon as Shutdown starts, so main must wait for the
	// teardown to finish or the process exits with mirrors still running.
	teardownDone := make(chan struct{})
	go func() {
		defer close(teardownDone)
		<-sigCtx.Done()
		sup.stopping.Store(true)
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		srv.Shutdown(shutdownCtx)
		if *killOnExit {
			sup.KillAll()
		} else {
			sup.Detach()
		}
	}()

	// Start the supervision health loop: restart dead ttyd mirrors, mark dead tmux
	// sessions. Without this the binary never actually supervises (the tool's job).
	go sup.Run(sigCtx, *healthInterval)

	fmt.Fprintf(os.Stdout, "finally serving on http://%s\n", addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
	<-teardownDone
}

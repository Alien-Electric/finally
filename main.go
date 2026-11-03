package main

import (
	"context"
	_ "embed"
	"fmt"
	"net"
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

// requireInstance refuses the two killing modes unless --instance was given: a
// bare `finally cleanup` or `server --cleanup-stale` would hit the legacy socket.
func requireInstance(mode string, cleanupStale, given bool) error {
	if given {
		return nil
	}
	switch {
	case mode == "cleanup":
		return fmt.Errorf("finally cleanup needs --instance <name> (default is the legacy socket)")
	case mode == "serve" && cleanupStale:
		return fmt.Errorf("finally server --cleanup-stale needs --instance <name> (default is the legacy socket)")
	}
	return nil
}

// serverInstance resolves the instance (no --instance = `default`; an explicit
// `--instance ""` is invalid, never `default`) and lets each port flag the user
// actually gave override its derived value.
func serverInstance(name string, changed func(string) bool, port, base, count int) (instanceConfig, error) {
	if name == "" && !changed("instance") {
		name = "default"
	}
	ic, err := resolveInstance(name)
	if err != nil {
		return instanceConfig{}, err
	}
	if changed("port") {
		ic.Port = port
	}
	if changed("port-base") {
		ic.PortBase = base
	}
	if changed("port-count") {
		ic.PortCount = count
	}
	return ic, nil
}

// listenThenAdopt binds addr before touching tmux or ttyd: a server that cannot
// listen (the port belongs to a live server) adopts nothing, kills nothing and
// spawns no mirror. Once bound it either cleans up its own instance
// (--cleanup-stale) or adopts the sessions on its socket, returning how many.
func listenThenAdopt(sup *Supervisor, addr string, cleanupStale bool) (net.Listener, int, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, 0, err
	}
	if cleanupStale {
		runCleanup(sup.cmd, sup.socket, ownMirrors(sup.cmd, sup.socketPath))
		return ln, 0, nil
	}
	n, _ := sup.Adopt()
	return ln, n, nil
}

// exitWith ends a server-side refusal: the message on stderr, exit 1.
func exitWith(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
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
		case "instances":
			runInstancesCommand(rest[1:])
			return
		case "capture":
			runCaptureCommand(rest[1:])
			return
		case "stop":
			runStopCommand(rest[1:])
			return
		case "stop-server":
			runStopServerCommand(rest[1:])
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
	cleanupCmd := flag.BoolP("cleanup", "K", false, "Kill one instance's tmux sessions and mirrors and exit (needs --instance; dry-run unless --apply)")
	instanceName := flag.String("instance", "", "finally instance: tmux socket finally-<name> and derived ports (no flag = default: socket finally, port 8088)")
	apply := flag.Bool("apply", false, "cleanup: act; without it cleanup only prints what it would do")
	help := flag.BoolP("help", "h", false, "Show usage and exit")

	flag.Parse()

	if *help {
		fmt.Fprint(os.Stdout, helpText())
		return
	}

	cmd := &RealCommander{}

	mode := resolveMode(*checkCmd, *cleanupCmd, flag.Args())
	switch mode {
	case "usage":
		fmt.Fprint(os.Stdout, helpText())
		return
	case "check":
		runCheck(cmd, os.Stdout, *jsonOutput)
		return
	}

	if err := requireInstance(mode, *cleanupStale, flag.CommandLine.Changed("instance")); err != nil {
		exitWith(err)
	}
	ic, err := serverInstance(*instanceName, flag.CommandLine.Changed, *port, *portBase, *portCount)
	if err != nil {
		exitWith(err)
	}
	socketPath := tmuxSocketPath(os.Getenv("TMUX_TMPDIR"), os.Getuid(), ic.Socket)

	if mode == "cleanup" {
		if err := runCleanupCommand(cmd, os.Stdout, ic, socketPath, *apply); err != nil {
			exitWith(err)
		}
		return
	}

	sup := NewSupervisor(cmd, ic.PortBase, ic.PortCount, *healthInterval, *readinessTimeout, 300*time.Millisecond, *token)
	sup.writable = resolveWritable(*interactive, *readOnly)
	sup.deadReapAfter = 3 * time.Second
	sup.bootID = randSuffix(8)
	sup.instance, sup.socket, sup.socketPath = ic.Name, ic.Socket, socketPath

	// SIGHUP (terminal closed) takes the same path as SIGTERM/SIGINT: stop serving,
	// drop the mirrors, leave the agents running for the next server to adopt.
	// POST /shutdown takes it too, through sup.stop.
	sigCtx, sigCancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer sigCancel()
	sup.stop = sigCancel

	addr := fmt.Sprintf("127.0.0.1:%d", ic.Port)
	ln, n, err := listenThenAdopt(sup, addr, *cleanupStale)
	if err != nil {
		exitWith(fmt.Errorf("finally instance %s cannot listen on %s: %v; nothing adopted, nothing spawned", ic.Name, addr, err))
	}
	if n > 0 {
		fmt.Fprintf(os.Stdout, "adopted %d running session(s) from tmux\n", n)
	}

	mux := newMux(sup)
	srv := &http.Server{Addr: addr, Handler: mux}

	// Serve returns as soon as Shutdown starts, so main must wait for the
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

	fmt.Fprintf(os.Stdout, "finally instance %s serving on http://%s (tmux socket %s)\n", ic.Name, addr, socketPath)
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
	<-teardownDone
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	flag "github.com/spf13/pflag"
)

// serverRow is one running finally server as `finally instances` shows it.
type serverRow struct {
	Instance, URL, Socket, Sessions string
	PID, Port                       int
}

// psUserArgs lists pid and full command of every process of uid.
func psUserArgs(uid int) []string {
	return []string{"-ww", "-U", strconv.Itoa(uid), "-o", "pid=,command="}
}

// lsofPidListenArgs lists the TCP ports pid listens on, one `n<addr>:<port>` line each.
func lsofPidListenArgs(pid int) []string {
	return []string{"-nP", "-a", "-p", strconv.Itoa(pid), "-iTCP", "-sTCP:LISTEN", "-Fn"}
}

// psEnvArgs prints pid's command followed by its environment.
func psEnvArgs(pid int) []string {
	return []string{"-E", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)}
}

// runQuiet runs name args with a 3 s budget and returns stdout, or ok=false on any failure.
func runQuiet(cmd Commander, name string, args []string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _, exit, err := cmd.Run(ctx, name, args...)
	return out, err == nil && exit == 0
}

// serverArgvInstance returns the instance a `finally server` command line names, ok=false
// when the line is not a finally server.
func serverArgvInstance(fields []string) (string, bool) {
	if len(fields) == 0 || filepath.Base(fields[0]) != "finally" {
		return "", false
	}
	isServer, name := false, "default"
	for i, f := range fields[1:] {
		switch {
		case f == "server":
			isServer = true
		case f == "--instance" && i+2 < len(fields):
			name = fields[i+2]
		case strings.HasPrefix(f, "--instance="):
			name = strings.TrimPrefix(f, "--instance=")
		}
	}
	return name, isServer
}

// listenPort is the first port in lsof -Fn output, 0 when there is none.
func listenPort(out string) int {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "n") {
			if i := strings.LastIndex(line, ":"); i >= 0 {
				if p, err := strconv.Atoi(line[i+1:]); err == nil {
					return p
				}
			}
		}
	}
	return 0
}

// serverSocket is the tmux socket path of pid's instance, "?" when its environment is unreadable.
func serverSocket(cmd Commander, pid, uid int, socket string) string {
	out, ok := runQuiet(cmd, "ps", psEnvArgs(pid))
	if !ok {
		return "?"
	}
	tmpdir := ""
	for _, f := range strings.Fields(out) {
		if strings.HasPrefix(f, "TMUX_TMPDIR=") {
			tmpdir = strings.TrimPrefix(f, "TMUX_TMPDIR=")
		}
	}
	return tmuxSocketPath(tmpdir, uid, socket)
}

// findServers lists every `finally server` process of uid, sorted by instance name.
func findServers(cmd Commander, uid int) []serverRow {
	out, ok := runQuiet(cmd, "ps", psUserArgs(uid))
	if !ok {
		return nil
	}
	var rows []serverRow
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		name, isServer := serverArgvInstance(fields[1:])
		if !isServer {
			continue
		}
		ic, err := resolveInstance(name)
		if err != nil {
			continue
		}
		lsofOut, _ := runQuiet(cmd, "lsof", lsofPidListenArgs(pid))
		port := listenPort(lsofOut)
		if port == 0 {
			continue
		}
		rows = append(rows, serverRow{
			Instance: name,
			URL:      fmt.Sprintf("http://127.0.0.1:%d", port),
			Socket:   serverSocket(cmd, pid, uid, ic.Socket),
			PID:      pid,
			Port:     port,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Instance < rows[j].Instance })
	return rows
}

// sessionsCell asks GET /status on port without a token and says what it answered.
func sessionsCell(port int) string {
	c := newAPIClient(port, "")
	c.http.Timeout = 2 * time.Second
	data, code, err := c.do("GET", "/status", nil)
	if err != nil {
		return "no answer"
	}
	if code == 403 {
		return "token required"
	}
	var st serverStatus
	if code != 200 || json.Unmarshal(data, &st) != nil {
		return "no answer"
	}
	return fmt.Sprintf("%d session(s)", len(st.Sessions))
}

// renderInstances is the `finally instances` text: a header and one line per server.
func renderInstances(rows []serverRow) string {
	if len(rows) == 0 {
		return "no finally server running\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d finally server(s) running:\n", len(rows))
	for _, r := range rows {
		fmt.Fprintf(&b, "  %s  %s  pid %d  socket %s  %s\n", r.Instance, r.URL, r.PID, r.Socket, r.Sessions)
	}
	return b.String()
}

// statusHint is the exact `finally status` command that reaches row.
func statusHint(row serverRow) string {
	hint := "finally status --instance " + row.Instance
	if ic, err := resolveInstance(row.Instance); err == nil && ic.Port != row.Port {
		hint += fmt.Sprintf(" -p %d", row.Port)
	}
	if row.Sessions == "token required" {
		hint += " -t <token>"
	}
	return hint
}

// statusWithoutTarget is what `finally status` prints with no target, and its exit code.
func statusWithoutTarget(rows []serverRow) (string, int) {
	if len(rows) == 0 {
		return "no finally server running — start one with `finally server --instance <name>`\n", 1
	}
	var b strings.Builder
	b.WriteString(renderInstances(rows))
	for _, r := range rows {
		b.WriteString("try: " + statusHint(r) + "\n")
	}
	return b.String(), 0
}

// statusListsInstances reports whether status was given neither --instance nor --port.
func statusListsInstances(fs *flag.FlagSet) bool {
	return !fs.Changed("instance") && !fs.Changed("port")
}

// liveServers is findServers on this machine for this user, each row's sessions cell filled.
func liveServers() []serverRow {
	rows := findServers(&RealCommander{}, os.Getuid())
	for i := range rows {
		rows[i].Sessions = sessionsCell(rows[i].Port)
	}
	return rows
}

// runInstancesCommand implements `finally instances`: the list, exit 0 even when empty.
func runInstancesCommand(args []string) {
	fs := flag.NewFlagSet("instances", flag.ExitOnError)
	fs.Parse(args)
	fmt.Print(renderInstances(liveServers()))
}

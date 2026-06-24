package main

import (
	"context"
	"net"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"
)

type RealCommander struct{}

func (rc *RealCommander) Spawn(name string, args ...string) (Proc, error) {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		return nil, err
	}
	p := &realProc{
		cmd:     c,
		pid:     c.Process.Pid,
		pgid:    c.Process.Pid,
		alive:   1,
		sysAttr: c.SysProcAttr,
	}
	go func() {
		p.cmd.Wait()
		atomic.StoreInt32(&p.alive, 0)
	}()
	return p, nil
}

func (rc *RealCommander) Run(ctx context.Context, name string, args ...string) (string, string, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c := exec.CommandContext(ctx, name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A probed child can spawn a grandchild that inherits and holds the stdout
	// pipe (e.g. codex's companion daemon). Default ctx-cancel kills only the
	// direct child, so c.Run() would block forever on pipe EOF. Kill the whole
	// process group on cancel, and bound the wait so Run always returns.
	c.Cancel = func() error {
		if c.Process != nil {
			return syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	c.WaitDelay = 2 * time.Second
	var stdoutBuf, stderrBuf stringsBuilder
	c.Stdout = &stdoutBuf
	c.Stderr = &stderrBuf
	err := c.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return stdoutBuf.String(), stderrBuf.String(), exitErr.ExitCode(), nil
		}
		return stdoutBuf.String(), stderrBuf.String(), -1, err
	}
	return stdoutBuf.String(), stderrBuf.String(), 0, nil
}

func (rc *RealCommander) LookPath(bin string) (string, error) {
	return exec.LookPath(bin)
}

func (rc *RealCommander) PortAvailable(port int) bool {
	addr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}
	l, err := net.ListenTCP("tcp", addr)
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func (rc *RealCommander) DialPort(ctx context.Context, port int, timeout time.Duration) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	addr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}
	var d net.Dialer
	d.Timeout = timeout
	conn, err := d.DialContext(ctx, "tcp", addr.String())
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (rc *RealCommander) Now() time.Time {
	return time.Now()
}

type realProc struct {
	cmd     *exec.Cmd
	pid     int
	pgid    int
	alive   int32
	sysAttr *syscall.SysProcAttr
}

func (p *realProc) Pid() int {
	return p.pid
}

func (p *realProc) Alive() bool {
	return atomic.LoadInt32(&p.alive) == 1
}

func (p *realProc) Terminate(grace time.Duration) error {
	_ = grace
	pgid := p.pgid
	syscall.Kill(-pgid, syscall.SIGTERM)
	time.Sleep(grace)
	if p.Alive() {
		syscall.Kill(-pgid, syscall.SIGKILL)
	}
	return nil
}

type stringsBuilder struct {
	inner []byte
}

func (b *stringsBuilder) Write(p []byte) (int, error) {
	b.inner = append(b.inner, p...)
	return len(p), nil
}

func (b *stringsBuilder) String() string {
	return string(b.inner)
}

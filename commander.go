package main

import (
	"context"
	"time"
)

type Commander interface {
	Spawn(name string, args ...string) (Proc, error)
	Run(ctx context.Context, name string, args ...string) (stdout, stderr string, exit int, err error)
	LookPath(bin string) (string, error)
	PortAvailable(port int) bool
	DialPort(ctx context.Context, port int, timeout time.Duration) bool
	Now() time.Time
}

type Proc interface {
	Pid() int
	Alive() bool
	Terminate(grace time.Duration) error
}

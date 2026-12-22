> [!CAUTION]
> **NEVER RUN THIS ON ANYTHING OTHER THAN A PROTECTED MACHINE, ON A LOCAL IP. NEVER EXPOSE IT TO THE PUBLIC INTERNET.**

# finally

A localhost process-supervisor for agent-CLI terminal tabs. Binds `127.0.0.1`, serves an HTTP JSON API + one dynamic tab page, and supervises child processes (tmux + ttyd) with explicit, test-backed guarantees.

## Preconditions

Required on this machine (install once):
```bash
brew install tmux ttyd go
```

Note: `brew autoremove` (triggered by `brew install ttyd`) can remove `go` — run `brew install go` to re-mark it install-on-request. Optional: `export HOMEBREW_NO_INSTALL_CLEANUP=1`.

All three are confirmed present on this machine.

## Usage

See **[USAGE.md](USAGE.md)** for full instructions — commands, server flags, the HTTP
API, and copy/paste recipes for running one agent or a debate phase 0. The same text is
printed by `finally` (no args) and `finally --help` (it is embedded into the binary).

## Build & Deploy

```bash
make build && ./finally check
make install   # symlink ./finally into ~/.local/bin (rebuilds update it automatically)
```

**Always `make build` after each completed change + passing test/verification.** USAGE.md
and the tab-page HTML are embedded into the binary at build time — a stale binary serves
old help text and an old page title until rebuilt.

Run as a server (interactive tabs by default; `--read-only` for watch-only mirrors). Name
the instance: several finally servers run on this machine, each on its own tmux socket
and ports (`demo` derives HTTP 18814):
```bash
./finally server --instance demo &
curl -s http://127.0.0.1:18814/check | jq
./finally stop-server --instance demo --apply   # never pkill/killall finally or ttyd
```

## Testing

```bash
make test              # unit suite (hermetic, no tmux/ttyd needed)
make test-integration  # real tmux + ttyd on a scratch TMUX_TMPDIR (mktemp -d /tmp/finally-itest.XXXXXX)
```

`go test -tags=integration` by hand refuses to run unless `TMUX_TMPDIR` is a scratch directory
strictly under `/tmp` (`scratchTmuxDir`, itestguard_test.go): the suite kills tmux servers and
mirrors, and must never reach the live sockets in `/tmp/tmux-<uid>`. Use the make target.

## Architecture

- **Language:** Go, flat `package main`
- **Instances:** `--instance <name>` (`[a-z0-9-]{1,32}`, instance.go) selects the tmux socket and ports. `default` (no flag) is the legacy pre-instance setup: socket `finally`, HTTP 8088, mirrors 7681–7780; a named instance = socket `finally-<name>`, `slot = fnv32a(name) % 1000`, HTTP `18000+slot`, mirrors `20000+25·slot` (25 ports). `-p/-b/-c` override. `/status` reports `instance`; every client command refuses a server that answers as another instance; `POST /shutdown {"instance"}` (`finally stop-server`) stops only its own
- **Substrate:** shells out to `tmux -L <socket>` + `ttyd`; no hand-written terminal server. Each ttyd mirror attaches by absolute path, `tmux -S <socket path>` (`$TMUX_TMPDIR/tmux-<uid>/<socket>`), and is identified in ps by that path only (`isMirrorOf`); nothing is ever pattern-killed
- **Restart policy:** ttyd auto-restart with linear backoff; tmux death = report-only
- **Persistence:** tmux is the registry. Sessions are stamped as `@finally_*` user options on their tmux session; a new server binds its port first, then adopts whatever runs on its instance's socket. Server exit (SIGTERM/SIGINT/SIGHUP/`stop-server`) detaches mirrors and leaves agents running; `--kill-on-exit`, `finally stop`, `finally cleanup --instance <n> --apply`, `--cleanup-stale` are the only kill paths
- **Seam:** `Commander` interface makes the supervisor pure-testable against a fake
- **Scrolling:** Claude seats get `CLAUDE_CODE_NO_FLICKER=1` (fullscreen renderer, wheel scrolls the conversation); the tmux server runs `mouse on` + `history-limit 10000`; ttyd sets `macOptionClickForcesSelection`; `SendKeys` runs `copy-mode -q` first. Evidence: `experiments/wheel-scroll/README.md`
- **Integration tests run on a scratch socket dir:** they `tmux kill-server` and kill mirrors, so `make test-integration` exports a fresh `TMUX_TMPDIR` under `/tmp` and the suite refuses to start without one. Never run them with `TMUX_TMPDIR` unset, and never pkill/killall finally or ttyd by hand: other live instances may be running on this machine
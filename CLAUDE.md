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

Run as a server (interactive tabs by default; `--read-only` for watch-only mirrors):
```bash
./finally server &
curl -s http://127.0.0.1:8088/check | jq
```

## Testing

```bash
make test              # unit suite (hermetic, no tmux/ttyd needed)
make test-integration  # real tmux + ttyd (fails loud if either missing)
```

## Architecture

- **Language:** Go, flat `package main`
- **Substrate:** shells out to `tmux -L finally` + `ttyd`; no hand-written terminal server
- **Port range:** `7681–7780` (configurable)
- **Restart policy:** ttyd auto-restart with linear backoff; tmux death = report-only
- **Persistence:** tmux is the registry. Sessions are stamped as `@finally_*` user options on their tmux session; a new server adopts whatever runs on the `finally` socket. Server exit (SIGTERM/SIGINT/SIGHUP) detaches mirrors and leaves agents running; `--kill-on-exit`, `finally stop`, `finally cleanup` are the only kill paths
- **Seam:** `Commander` interface makes the supervisor pure-testable against a fake
- **Scrolling:** Claude seats get `CLAUDE_CODE_NO_FLICKER=1` (fullscreen renderer, wheel scrolls the conversation); the tmux server runs `mouse on` + `history-limit 10000`; ttyd sets `macOptionClickForcesSelection`; `SendKeys` runs `copy-mode -q` first. Evidence: `experiments/wheel-scroll/README.md`
- **Integration tests kill the live server:** `make test-integration` runs `tmux -L finally kill-server`. Never run it while real sessions are on the `finally` socket
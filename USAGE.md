finally — a localhost process-supervisor for agent-CLI terminal tabs

Binds 127.0.0.1, serves an HTTP JSON API + one dynamic tab page, and supervises
child processes (tmux + ttyd) so you can run, drive, and WATCH coding-agent CLIs
(claude, codex, agy, grok, opencode, …) live in a browser — read-only by default.

USAGE
  finally                      Show this help and exit
  finally --help               Show this help and exit
  finally server [flags]       Start the supervisor (HTTP server on 127.0.0.1:PORT)
  finally run <cmd> [flags]    Create/list an agent session (human-friendly; talks to the server)
  finally prompt [seat] [flags]Send a prompt to a session (human-friendly)
  finally stop [seat] [flags]  Stop a session (human-friendly)
  finally check [--json]       Check substrate (tmux/ttyd) + agent CLIs are installed/healthy
  finally cleanup              Kill all finally-namespaced tmux sessions + orphan ttyds

RUN  (finally run <cmd> [--name N] [--new] [--env KEY] [--port P] [--token T])
  Human-friendly wrapper over POST /sessions. <cmd> is the agent launch command
  (quote it if it has flags: `finally run "codex -s read-only"`).
    --name N   Session name. Default: <cmd>-<2 random chars> (e.g. grok-3K, grok-fV).
    --new      Always create a new session.
    --env KEY  Forward env var KEY from your shell into the agent's environment
               (repeatable or comma-separated: --env A --env B  or  --env A,B).
               Missing vars are warned and skipped. Known seats auto-forward their
               key with no flag needed (opencode -> EUROUTER_API_KEY).
  Behavior:
    - no open session of this type   -> creates one
    - --new                          -> always creates a new one
    - sessions already exist         -> lists them (status), creates nothing
  Examples:
    finally run grok                 # first call creates grok-3K; later calls list grok sessions
    finally run grok --new           # force a second seat (grok-fV)
    finally run grok --name reviewer # explicit name
    finally run opencode             # auto-forwards $EUROUTER_API_KEY
    finally run codex --env OPENAI_API_KEY,HTTPS_PROXY

PROMPT  (finally prompt [seat] --content C   |   finally prompt --name N --content C)
  Human-friendly wrapper over POST /sessions/{id}/keys (sends text + Enter).
    --content C  Prompt text (required).
    --name N     Exact session name to target.
    [seat]       Seat type (e.g. grok): targets the ONLY open session of that type;
                 excludes --name; fails if zero or more than one match.
  Examples:
    finally prompt grok --content "what is this project?"   # the one grok seat
    finally prompt --name grok-fV --content "now critique it"

STOP  (finally stop [seat]   |   finally stop --name N)
  Human-friendly wrapper over DELETE /sessions/{id}. Same targeting as prompt:
    [seat]     Seat type (e.g. grok): stops the ONLY open session of that type;
               refuses if zero or more than one match.
    --name N   Exact session name to stop.
  Examples:
    finally stop grok                # the one grok seat
    finally stop --name grok-fV      # a specific seat

SERVER FLAGS (finally server …)
  --interactive, -I            Make the browser terminals interactive (type in the tab).
                               Default: read-only mirror (watch only).
  --port, -p <n>               HTTP server port (default 8088)
  --port-base, -b <n>          Base port for ttyd session mirrors (default 7681)
  --port-count, -c <n>         Number of ports in the range (default 100)
  --health-interval, -i <dur>  Supervision/health tick interval (default 1s)
  --readiness-timeout, -r <dur>Readiness gate timeout before a tab is marked "slow" (default 15s)
  --token, -t <str>            Optional bearer token required on every request
  --cleanup-stale, -C          Kill stale finally sessions on startup instead of warning

HTTP API (all on 127.0.0.1; POST/DELETE require Content-Type: application/json
and an Origin/Sec-Fetch-Site that is localhost — CSRF guard)
  GET    /                     The dynamic tab page (watch all sessions)
  GET    /status               JSON snapshot of all sessions
  GET    /sessions             JSON list of all sessions
  GET    /sessions/{id}        JSON for one session
  POST   /sessions             Create a session. Body:
                                 {"name":"grok","cmd":"grok","cwd":"/abs/dir",
                                  "env":{"KEY":"val"},"ready_marker":"optional"}
                               -> {"id":"s1","port":7681,"url":"http://127.0.0.1:7681", ...}
  POST   /sessions/{id}/keys   Type into a session. Body:
                                 {"text":"what is 2+2?","enter":true}
  DELETE /sessions/{id}        Stop + remove a session
  GET    /check                Same checks as `finally check`, as JSON

CONCEPT
  The server is the orchestrator. POST /sessions => it makes a tmux session, types
  your `cmd` into it + Enter, and starts a ttyd that mirrors that terminal to a
  localhost port. GET / (or the port) lets you watch. POST .../keys types for you.
  DELETE kills it. Agents run in-place in `cwd` (the live dirty tree) with your full
  local setup (auth, MCP, skills) and explore the repo themselves.

RUN ONE AGENT (copy/paste, one line each)
  ./finally server --interactive &
  curl -X POST http://127.0.0.1:8088/sessions -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:8088' -d '{"name":"grok","cmd":"grok","cwd":"/path/to/project"}'
  open http://127.0.0.1:8088
  curl -X POST http://127.0.0.1:8088/sessions/s1/keys -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:8088' -d '{"text":"what is 2+2?","enter":true}'
  ./finally cleanup ; pkill -f 'finally server'

RUN A DEBATE PHASE 0 (fan ONE prompt to N seats)
  1. ./finally server --interactive &
  2. POST /sessions once per seat (claude, codex, agy, grok) — note each returned id.
  3. open http://127.0.0.1:8088 and watch.
  4. POST the SAME {"text":<prompt>,"enter":true} to each /sessions/{id}/keys.
  5. ./finally cleanup ; pkill -f 'finally server'

GOTCHAS (per-CLI, proven)
  - grok / agy: a positional prompt (`grok "…"`) does NOT auto-submit in the TUI.
    Launch the bare CLI and send the prompt via POST .../keys instead.
  - codex: first run may pause on a "Hooks need review" menu. Click into the tab and
    pick "Trust all", or POST {"text":"2","enter":true}. Use `codex -s read-only` for
    a hard no-write seat.
  - `finally cleanup` kills the tmux sessions + ttyd mirrors, NOT the HTTP server you
    backgrounded. Stop the server separately: pkill -f 'finally server' (or kill %1).
  - Read-only is the default. Pass --interactive only when you need to type in the
    browser (e.g. answer an agent's permission menu).

PRECONDITIONS
  brew install tmux ttyd go

Finally - Agent Orchestration

Binds 127.0.0.1 and supervises child processes (tmux + ttyd) so you can run,
drive, and WATCH coding-agent CLIs (claude, codex, agy, grok, opencode, …) live
in a browser — interactive by default (pass --read-only to watch only). Everything
you need is a `finally` command.

USAGE
  finally                      Show this help and exit
  finally --help               Show this help and exit
  finally server [flags]       Start the supervisor (HTTP server on 127.0.0.1:PORT)
  finally run <seat> [flags]   Create/list an agent session (seat = agent name)
  finally status [flags]       Show server status + every session and its state
  finally prompt [seat] [flags]Send a prompt to a session
  finally capture [seat][flags]Print a session's current terminal output
  finally stop [seat] [flags]  Stop a session
  finally check [--json]       Check substrate (tmux/ttyd) + agent CLIs are installed/healthy
  finally cleanup              Kill all finally-namespaced tmux sessions + orphan ttyds

RUN  (finally run <seat> [--name N] [--new] [--env KEY] [--port P] [--token T])
  Create or list an agent session. <seat> is the bare agent name (grok, claude,
  codex, agy, opencode). Each agent runs in its own configured mode — finally
  passes NO launch flags. Custom launch commands go through the server API (dev).
    --name N   Session name. Default: <cmd>-<2 random chars> (e.g. grok-3K, grok-fV).
    --new      Always create a new session.
    --dir D    Working directory the agent runs in (its cwd). Default: the folder
               finally was launched from — launched here, the default CWD is
               {{CWD}}
               The agent explores the repo from there.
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
  Send text + Enter to a session, then VERIFY it landed. After sending, finally polls
  the pane for the text and resends (with backoff) if it never appears — an agent that
  refuses stdin at boot (e.g. codex's startup update-check, which drops keystrokes while
  already showing its input box) no longer swallows your prompt silently. On a resend
  the output notes the attempt: `sent to s2 (attempt 2)`. If it never lands, prints an
  explicit error and exits nonzero (inspect with `finally capture`).
    --content C  Prompt text (required).
    --name N     Exact session name to target.
    [seat]       Seat type (e.g. grok): targets the ONLY open session of that type;
                 excludes --name; fails if zero or more than one match.
    --no-verify  Fire-and-forget: send once, don't verify. Use for menu answers or
                 control keys that don't echo as text (e.g. --content "2"). Very short
                 content auto-skips verification anyway.
  Examples:
    finally prompt grok --content "what is this project?"   # the one grok seat
    finally prompt --name grok-fV --content "now critique it"
    finally prompt --name codex-Jz --content "2" --no-verify # answer a menu, no verify

STATUS  (finally status [--json])
  Show the server line (up, interactive vs read-only, boot id) then every session
  with its id, status/readiness, mirror URL, and exact tmux handle. Read-only —
  creates nothing. The trailing tmux:<socket>:<session> field is the literal
  `tmux -L <socket> ... -t <session>` coordinates, so you can drive the pane with
  zero guessing (or just use `finally capture`). --json adds tmux_socket +
  tmux_session fields to every session.
    --json   Emit the raw /status payload instead of the text summary.
  Example:
    finally status
      finally server: up on http://127.0.0.1:8088  (interactive, boot Z6RdWdYe)
        2 session(s):
        claude-3K  [s1]  ready/observed    http://127.0.0.1:7681  tmux:finally:finally-s1
        codex-fV   [s2]  starting/pending  http://127.0.0.1:7682  tmux:finally:finally-s2

CAPTURE  (finally capture [seat] [--lines N] [--history] [--ansi]   |   finally capture --name N)
  Print a session's current terminal output to stdout — no shelling out to tmux by
  hand. Same targeting as prompt:
    [seat]       Seat type (e.g. grok): captures the ONLY open session of that type;
                 excludes --name; fails if zero or more than one match.
    --name N     Exact session name to capture.
    --lines N    Only the last N lines (default: full visible pane).
    --history    Include scrollback, not just the visible pane.
    --ansi       Keep colour and dim attributes (tmux -e). Dim text in an agent's input box is the
                 TUI's grey suggestion, not something the human typed; only the attributes tell.
  Examples:
    finally capture grok                 # the one grok seat's visible pane
    finally capture --name codex-Jz      # a specific seat
    finally capture grok --lines 40      # last 40 lines only
    finally capture grok --history       # everything, scrollback included

STOP  (finally stop [seat]   |   finally stop --name N)
  Stop + remove a session. Same targeting as prompt:
    [seat]     Seat type (e.g. grok): stops the ONLY open session of that type;
               refuses if zero or more than one match.
    --name N   Exact session name to stop.
  Examples:
    finally stop grok                # the one grok seat
    finally stop --name grok-fV      # a specific seat

SERVER FLAGS (finally server …)
  --read-only, -R              Watch-only mirror: browser tabs cannot type.
                               Default: interactive (click a tab and type).
  --interactive, -I            Browser terminals accept typing. This is the DEFAULT;
                               the flag is kept for explicitness. --read-only overrides it.
  --port, -p <n>               HTTP server port (default 8088)
  --port-base, -b <n>          Base port for ttyd session mirrors (default 7681)
  --port-count, -c <n>         Number of ports in the range (default 100)
  --health-interval, -i <dur>  Supervision/health tick interval (default 1s)
  --readiness-timeout, -r <dur>Readiness gate timeout before a tab is marked "slow" (default 15s)
  --token, -t <str>            Optional bearer token required on every request
  --cleanup-stale, -C          Kill sessions left on the tmux socket at startup instead of adopting them
  --kill-on-exit, -x           Kill tmux sessions (agents) when the server exits. Default: they
                               survive and the next `finally server` adopts them

SESSIONS OUTLIVE THE SERVER
  tmux is the registry. Every session is stamped on its tmux session (@finally_name,
  @finally_cmd, @finally_cwd, @finally_port, @finally_created). Stop, crash, or
  upgrade `finally server`, start it again: it lists the finally tmux socket, reads
  the stamps, rebuilds its session table, and respawns the browser mirrors. The
  agents never pause. Closing the terminal that started the server (SIGHUP) behaves
  the same way. Only `finally stop`, `finally cleanup`, or --kill-on-exit kill agents.
  A reboot or logout kills the tmux server itself; after that there is nothing to
  adopt and `finally status` honestly shows 0 sessions.

SCROLLING AND COPYING IN A TAB
  Claude seats start with CLAUDE_CODE_NO_FLICKER=1 (Claude's fullscreen renderer):
  the mouse wheel scrolls the conversation, the input box stays fixed, and a plain
  drag copies to the clipboard. Pass CLAUDE_CODE_NO_FLICKER=0 in the session env to
  keep the classic renderer. Its conversation then stays in tmux scrollback, so
  `capture --history` sees it; in fullscreen, only the visible screen exists.
  The finally tmux server runs with mouse on and history-limit 10000, so in other
  seats the wheel scrolls tmux history. Option+drag always gives a native browser
  selection (Cmd+C). A prompt first leaves tmux copy-mode, so a tab left scrolled
  back never swallows the text.

CONCEPT
  The server is the orchestrator. `finally run` makes a tmux session, types your
  `cmd` into it + Enter, and starts a ttyd that mirrors that terminal to a
  localhost port. Open http://127.0.0.1:8088 to watch. `finally prompt` types for
  you. `finally stop` kills it. Agents run in-place in `cwd` (the live dirty tree)
  with your full local setup (auth, MCP, skills) and explore the repo themselves.

RUN ONE AGENT (copy/paste, one line each)
  finally server &
  finally run grok
  open http://127.0.0.1:8088
  finally prompt grok --content "what is this project?"
  finally cleanup ; pkill -f 'finally server'

RUN A DEBATE PHASE 0 (fan ONE prompt to N seats)
  1. finally server &
  2. finally run <seat> once per seat (claude, codex, agy, grok).
  3. open http://127.0.0.1:8088 and watch.
  4. finally prompt <seat> --content "<the same prompt>" for each seat.
  5. finally cleanup ; pkill -f 'finally server'

GOTCHAS (per-CLI, proven)
  - grok / agy: a positional prompt (`grok "…"`) does NOT auto-submit in the TUI.
    `finally run` the bare CLI and send the prompt via `finally prompt` instead.
  - codex: first run may pause on a "Hooks need review" menu. Click into the tab and
    pick "Trust all", or `finally prompt --name <seat> --content "2" --no-verify`
    (a menu digit doesn't echo, so verify would retry needlessly — --no-verify sends once).
  - codex also runs an update-check at boot that briefly refuses stdin. `finally prompt`
    verifies delivery and resends, so this is handled automatically (you may see
    "(attempt 2)"); no action needed.
  - `finally cleanup` kills the tmux sessions + ttyd mirrors, NOT the HTTP server you
    backgrounded. Stop the server separately: pkill -f 'finally server' (or kill %1).
    The reverse is also true: stopping the server does NOT kill the agents (they are
    adopted by the next server). Want everything gone: `finally cleanup` first.
  - Interactive is the default — click into a tab and type (e.g. answer an agent's
    permission menu). Pass --read-only for a watch-only mirror (tabs cannot type).

PRECONDITIONS
  brew install tmux ttyd go

~~~|||~~~
MANDATORY: KEEP THIS SEPARATOR. Everything ABOVE it is the CLI help embedded into
the binary and printed by `finally` / `finally --help`. Everything BELOW it is the
HTTP API reference — for development only, NEVER shown in the CLI help. Do not
remove or reorder the `~~~|||~~~` line.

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
  POST   /sessions/{id}/keys   Type into a session, verify it landed, resend on drop.
                               Body: {"text":"what is 2+2?","enter":true}
                               Add "no_verify":true to send once without verifying.
                               -> {"sent":true,"attempts":N}  (409 if never confirmed)
  GET    /sessions/{id}/capture Current pane output as {"content":"..."}. Query:
                                 ?lines=N (last N lines) &history=true (scrollback)
  DELETE /sessions/{id}        Stop + remove a session
  GET    /check                Same checks as `finally check`, as JSON

RAW API — RUN ONE AGENT (curl, equivalent to the CLI recipe above)
  ./finally server &
  curl -X POST http://127.0.0.1:8088/sessions -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:8088' -d '{"name":"grok","cmd":"grok","cwd":"/path/to/project"}'
  open http://127.0.0.1:8088
  curl -X POST http://127.0.0.1:8088/sessions/s1/keys -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:8088' -d '{"text":"what is 2+2?","enter":true}'
  ./finally cleanup ; pkill -f 'finally server'

RAW API — RUN A DEBATE PHASE 0 (fan ONE prompt to N seats)
  1. ./finally server &
  2. POST /sessions once per seat (claude, codex, agy, grok) — note each returned id.
  3. open http://127.0.0.1:8088 and watch.
  4. POST the SAME {"text":<prompt>,"enter":true} to each /sessions/{id}/keys.
  5. ./finally cleanup ; pkill -f 'finally server'

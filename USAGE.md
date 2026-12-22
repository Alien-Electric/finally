Finally - Agent Orchestration

!!! NEVER pkill / killall finally or ttyd, and NEVER `tmux kill-server` by hand: several finally
!!! instances may be running on this machine and a pattern kill takes all of them down.
!!! Always target ONE instance:  finally stop-server --instance <name> --apply
!!!                              finally cleanup     --instance <name> --apply

Binds 127.0.0.1 and supervises child processes (tmux + ttyd) so you can run,
drive, and WATCH coding-agent CLIs (claude, codex, agy, grok, opencode, pi, …) live
in a browser — interactive by default (pass --read-only to watch only). Everything
you need is a `finally` command.

USAGE
  finally                      Show this help and exit
  finally --help               Show this help and exit
  finally server [flags]       Start the supervisor (HTTP server on 127.0.0.1:PORT)
  finally run <seat> [flags]   Create/list an agent session (seat = agent name)
  finally status [flags]       Show server status + every session and its state
  finally instances            List every finally server running on this machine (read-only)
  finally prompt [seat] [flags]Send a prompt to a session
  finally capture [seat][flags]Print a session's current terminal output
  finally stop [seat] [flags]  Stop a session
  finally check [--json]       Check substrate (tmux/ttyd) + agent CLIs are installed/healthy
  finally stop-server --instance <name> [--apply]
                               Stop ONE instance's server (dry-run unless --apply)
  finally cleanup --instance <name> [--apply]
                               Kill ONE instance's tmux sessions + ttyd mirrors (dry-run unless --apply)

INSTANCES (--instance <name>, 1-32 of [a-z0-9-])
  Several finally servers can run side by side; each is an instance with its own tmux
  socket and ports, and none of them sees or kills another's sessions.
    default        legacy (pre-instance) tmux socket `finally`, HTTP 8088, mirrors 7681-7780
                   (100). No flag = this.
    <name>         tmux socket `finally-<name>`, ports derived from the name:
                   slot = fnv32a(name) % 1000, HTTP 18000+slot, mirrors 20000+25*slot (25 ports).
                   e.g. chameleon -> 18029, mirrors 20725-20749; demo -> 18814, 40350-40374.
  --port/-p, --port-base/-b, --port-count/-c override the derived values.
  The tmux socket lives at $TMUX_TMPDIR/tmux-<uid>/<socket> (/tmp when TMUX_TMPDIR is unset).
  Every client command (run, status, prompt, capture, stop, stop-server) takes:
    --instance <name>  Instance to talk to (default: the legacy `default`; `finally status`
                       with neither --instance nor --port lists the running servers instead;
                       required for stop-server, which refuses without it).
    --port, -p <n>     HTTP port (default 0 = derived from --instance).
    --token, -t <str>  Bearer token if the server requires one.
  It first GETs /status and refuses unless the server answers as that instance
  (a server that reports no instance counts as `default`):
    finally: 127.0.0.1:<p> answers as finally instance "Y", not "X": refusing
  Nothing listening:
    finally: no finally server on http://127.0.0.1:<p> — start one with `finally server --instance <name>`
  (plain `finally server` when the target is `default`). An invalid name is refused
  before any request. Every refusal exits 1.
  The examples below that pass no --instance talk to the legacy `default` instance.

RUN  (finally run <seat> [--name N] [--new] [--env KEY] [--instance I] [--port P] [--token T])
  Create or list an agent session. <seat> is the bare agent name (grok, claude,
  codex, agy, opencode, pi). Each agent runs in its own configured mode — finally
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
    finally run pi                   # Pi with its own configured provider and model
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

STATUS  (finally status [--instance I] [--port P] [--json])
  Show the server line (up, instance, interactive vs read-only, boot id) then every session
  with its id, status/readiness, mirror URL, and exact tmux handle. Read-only —
  creates nothing. The trailing tmux:<socket>:<session> field is the literal
  `tmux -L <socket> ... -t <session>` coordinates, so you can drive the pane with
  zero guessing (or just use `finally capture`). --json adds tmux_socket +
  tmux_session fields to every session.
    --json   Emit the raw /status payload instead of the text summary.
  With neither --instance nor --port it does not guess: it prints the `finally instances`
  list and, per server, the exact command that reaches it (exit 0):
    try: finally status --instance <name> [-p <port>] [-t <token>]
  (-p when the server listens on another port than its name derives, -t <token> when /status
  needs a token; the token itself is never printed), or `no finally server running` (exit 1).
  Example:
    finally status --instance default
      finally server: up on http://127.0.0.1:8088  (instance default, interactive, boot Z6RdWdYe)
        2 session(s):
        claude-3K  [s1]  ready/observed    http://127.0.0.1:7681  tmux:finally:finally-s1
        codex-fV   [s2]  starting/pending  http://127.0.0.1:7682  tmux:finally:finally-s2

INSTANCES  (finally instances)
  One row per finally server of this user: instance name, HTTP URL, pid, tmux socket path,
  and its session count (or `token required` / `no answer`). Read-only, exit 0.
  Example:
    finally instances
      2 finally server(s) running:
        default  http://127.0.0.1:8088  pid 4100  socket /tmp/tmux-501/finally  2 session(s)
        demo  http://127.0.0.1:18814  pid 4200  socket /tmp/tmux-501/finally-demo  token required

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

STOP-SERVER  (finally stop-server --instance <name> [--port P] [--token T] [--apply])
  Stop ONE instance's HTTP server. Its mirrors are detached; its agents keep running
  (unless the server runs with --kill-on-exit) and the next
  `finally server --instance <name>` adopts them. Dry-run unless --apply.
  --instance is required (no flag = refusal, so a bare call never hits `default`).
  The first line says the mode: `mode: DRY-RUN (pass --apply to execute)` or `mode: APPLY`.
    - nothing answers      -> finally instance <name>: nothing answers on 127.0.0.1:<p>;
                              nothing to stop   (exit 0)
    - another instance     -> refusal, exit 1
    - dry run              -> would: POST http://127.0.0.1:<p>/shutdown {"instance":"<name>"}
                              (mirrors detached, agents keep running)
    - --apply              -> POST /shutdown, then polls /status every 500ms for up to 15s:
                              `stopped finally instance <name>` (exit 0), or exit 1 if it
                              still answers. A server older than instances has no
                              /shutdown: "does not support stop-server (HTTP <code>): it
                              predates instances; stop it by pid", exit 1.
  Under launchd (KeepAlive SuccessfulExit=false) a clean stop stays stopped.
  Examples:
    finally stop-server --instance demo            # dry run: what would be stopped
    finally stop-server --instance demo --apply

CLEANUP  (finally cleanup --instance <name> [--apply])
  Kill ONE instance: `tmux -L <socket> kill-server` (every session on its socket) and
  one `kill -TERM <pid>` per ttyd mirror attached to that socket's path. Mirrors are
  found in ps by `tmux -S <socket path>`; nothing is ever pattern-killed, so other
  instances and pre-instance `-L finally` mirrors are never touched. --instance is
  required (`--instance ""` is invalid, never `default`). Dry-run unless --apply:
    mode: DRY-RUN (pass --apply to execute)
    would: tmux -L finally-demo kill-server   (socket /tmp/tmux-501/finally-demo)
    would: kill -TERM 4242   # ttyd -i 127.0.0.1 -p 40350 … tmux -S /tmp/tmux-501/finally-demo
  (`no ttyd mirror attached to <path>` when there is none). --apply prints `did:` lines
  and ends with `finally cleanup complete: instance <name>`. `--cleanup`/`-K` is the
  same command. It does not stop the HTTP server: use stop-server for that.

SERVER FLAGS (finally server …)
  --instance <name>            Instance to serve (no flag = the legacy `default`). Derives the tmux
                               socket and the ports below (see INSTANCES).
  --read-only, -R              Watch-only mirror: browser tabs cannot type.
                               Default: interactive (click a tab and type).
  --interactive, -I            Browser terminals accept typing. This is the DEFAULT;
                               the flag is kept for explicitness. --read-only overrides it.
  --port, -p <n>               HTTP server port (default: derived; 8088 for default)
  --port-base, -b <n>          Base port for ttyd session mirrors (default: derived; 7681 for default)
  --port-count, -c <n>         Number of ports in the range (default: derived; 100 for default, 25 named)
  --health-interval, -i <dur>  Supervision/health tick interval (default 1s)
  --readiness-timeout, -r <dur>Readiness gate timeout before a tab is marked "slow" (default 15s)
  --token, -t <str>            Optional bearer token required on every request
  --cleanup-stale, -C          Kill this instance's sessions and mirrors at startup instead of
                               adopting them. Needs --instance (refused before binding without it)
  --kill-on-exit, -x           Kill tmux sessions (agents) when the server exits. Default: they
                               survive and the next `finally server` adopts them
  The server binds its port FIRST. If the port is taken it adopts nothing, spawns nothing
  and exits 1: `finally instance <n> cannot listen on 127.0.0.1:<p>: <err>; nothing
  adopted, nothing spawned`. Once up: `finally instance <n> serving on
  http://127.0.0.1:<p> (tmux socket <path>)`.

SESSIONS OUTLIVE THE SERVER
  tmux is the registry. Every session is stamped on its tmux session (@finally_name,
  @finally_cmd, @finally_cwd, @finally_port, @finally_created). Stop, crash, or
  upgrade `finally server`, start it again with the same --instance: it lists that
  instance's tmux socket, reads the stamps, rebuilds its session table, and respawns
  the browser mirrors. The agents never pause. Closing the terminal that started the
  server (SIGHUP) and `finally stop-server` behave the same way. Only `finally stop`,
  `finally cleanup --apply`, --cleanup-stale, or --kill-on-exit kill agents.
  A reboot or logout kills the tmux server itself; after that there is nothing to
  adopt and `finally status` honestly shows 0 sessions.

SCROLLING AND COPYING IN A TAB
  Claude seats start with CLAUDE_CODE_NO_FLICKER=1 (Claude's fullscreen renderer):
  the mouse wheel scrolls the conversation, the input box stays fixed, and a plain
  drag copies to the clipboard. Pass CLAUDE_CODE_NO_FLICKER=0 in the session env to
  keep the classic renderer. Its conversation then stays in tmux scrollback, so
  `capture --history` sees it; in fullscreen, only the visible screen exists.
  Each finally tmux server runs with mouse on and history-limit 10000, so in other
  seats the wheel scrolls tmux history. Option+drag always gives a native browser
  selection (Cmd+C). A prompt first leaves tmux copy-mode, so a tab left scrolled
  back never swallows the text.

CONCEPT
  The server is the orchestrator. `finally run` makes a tmux session, types your
  `cmd` into it + Enter, and starts a ttyd that mirrors that terminal to a
  localhost port. Open the server's URL (http://127.0.0.1:8088 for `default`) to
  watch. `finally prompt` types for you. `finally stop` kills it. Agents run in-place
  in `cwd` (the live dirty tree) with your full local setup (auth, MCP, skills) and
  explore the repo themselves.

RUN ONE AGENT (copy/paste, one line each; instance `demo` serves on 18814)
  finally server --instance demo &
  finally run grok --instance demo
  open http://127.0.0.1:18814
  finally prompt grok --instance demo --content "what is this project?"
  finally stop-server --instance demo --apply ; finally cleanup --instance demo --apply

RUN A DEBATE PHASE 0 (fan ONE prompt to N seats)
  1. finally server --instance demo &
  2. finally run <seat> --instance demo once per seat (claude, codex, agy, grok).
  3. open http://127.0.0.1:18814 and watch.
  4. finally prompt <seat> --instance demo --content "<the same prompt>" for each seat.
  5. finally stop-server --instance demo --apply ; finally cleanup --instance demo --apply

GOTCHAS (per-CLI, proven)
  - grok / agy: a positional prompt (`grok "…"`) does NOT auto-submit in the TUI.
    `finally run` the bare CLI and send the prompt via `finally prompt` instead.
  - codex: first run may pause on a "Hooks need review" menu. Click into the tab and
    pick "Trust all", or `finally prompt --name <seat> --content "2" --no-verify`
    (a menu digit doesn't echo, so verify would retry needlessly — --no-verify sends once).
  - codex also runs an update-check at boot that briefly refuses stdin. `finally prompt`
    verifies delivery and resends, so this is handled automatically (you may see
    "(attempt 2)"); no action needed.
  - `finally cleanup --instance <name> --apply` kills that instance's tmux sessions +
    ttyd mirrors, NOT its HTTP server: `finally stop-server --instance <name> --apply`
    stops the server. The reverse is also true: stopping the server does NOT kill the
    agents (the next server of that instance adopts them). Want everything gone:
    stop-server, then cleanup.
  - Interactive is the default — click into a tab and type (e.g. answer an agent's
    permission menu). Pass --read-only for a watch-only mirror (tabs cannot type).

PRECONDITIONS
  brew install tmux ttyd go

~~~|||~~~
MANDATORY: KEEP THIS SEPARATOR. Everything ABOVE it is the CLI help embedded into
the binary and printed by `finally` / `finally --help`. Everything BELOW it is the
HTTP API reference — for development only, NEVER shown in the CLI help. Do not
remove or reorder the `~~~|||~~~` line.

HTTP API (all on 127.0.0.1; POST/DELETE require Content-Type: application/json;
an Origin, if present, must be localhost, and Sec-Fetch-Site cross-site is refused — CSRF guard)
  GET    /                     The dynamic tab page (watch all sessions)
  GET    /status               {"instance":"<name>","sessions":[…],"boot_id":"…","writable":bool}
                               A server without "instance" predates instances: treat it as default.
  POST   /shutdown             Body {"instance":"<name>"} (unknown fields refused). Stops this
                               server only if <name> is its own instance:
                               -> 200 {"stopping":true,"instance":"<name>"}, then mirrors are
                                  detached and the server exits 0 (agents keep running
                                  unless the server runs with --kill-on-exit)
                               -> 409 {"error":"this is finally instance \"A\", not \"B\""}
                               403 forbidden (Host/token/Content-Type/Origin), 400 bad body.
                               A pre-instance server has no such route (405).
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

RAW API — RUN ONE AGENT (curl, equivalent to the CLI recipe above; instance demo = 18814)
  ./finally server --instance demo &
  curl -X POST http://127.0.0.1:18814/sessions -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:18814' -d '{"name":"grok","cmd":"grok","cwd":"/path/to/project"}'
  open http://127.0.0.1:18814
  curl -X POST http://127.0.0.1:18814/sessions/s1/keys -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:18814' -d '{"text":"what is 2+2?","enter":true}'
  curl -X POST http://127.0.0.1:18814/shutdown -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:18814' -d '{"instance":"demo"}'
  ./finally cleanup --instance demo --apply

RAW API — RUN A DEBATE PHASE 0 (fan ONE prompt to N seats)
  1. ./finally server --instance demo &
  2. POST /sessions once per seat (claude, codex, agy, grok) — note each returned id.
  3. open http://127.0.0.1:18814 and watch.
  4. POST the SAME {"text":<prompt>,"enter":true} to each /sessions/{id}/keys.
  5. POST /shutdown {"instance":"demo"}, then ./finally cleanup --instance demo --apply

# Wheel-scroll experiment (2026-10-31)

Question: in a finally browser tab, why does the mouse wheel step through Claude's prompt
history instead of scrolling the conversation, and what makes it scroll only the
conversation with the input box fixed?

Isolated from the real deployment: each arm has its own tmux socket (`finally-exp-<arm>`)
and ttyd port (7791-7794, outside finally's 7681-7780), and reproduces finally's exact launch
sequence (`tmux new-session -d -s .. -x 200 -y 50 [-e K=V] -c ..`, `send-keys -l` + `Enter`,
same ttyd flags). Agent: `claude --model haiku` (Claude Code 2.1.316). Workload: one bracketed
paste of 100 numbered lines, "respond back with exactly these lines".

```bash
./run.sh --apply up       # start all arms (dry-run without --apply)
./run.sh --apply prompt   # paste the 100-line prompt into every arm
./run.sh probe            # read-only pane state
./run.sh --apply down     # tear down
```

## Design (2x2)

| Arm | tmux mouse | Claude renderer |
|-----|-----------|-----------------|
| A | off (finally today) | classic |
| B | on, history-limit 10000 | classic |
| C | off | fullscreen (`CLAUDE_CODE_NO_FLICKER=1` via `tmux -e`) |
| D | on, history-limit 10000 | fullscreen |

## Results: 6 wheel-up ticks, Playwright Chromium (`navigator.platform = MacIntel`)

| Arm | What happened |
|-----|---------------|
| A | Wheel became arrow keys. Input box recalled prompt history (`History 1/2`), Claude printed `Scroll wheel is sending arrow keys · use PgUp/PgDn to scroll`. The reported bug. |
| B | tmux copy-mode, scrolled 25 lines. The whole screen moved, input box and footer included. Plain drag selects into a tmux buffer; Option+drag gives a native browser selection. |
| C | Conversation scrolled inside Claude, input box fixed, `Jump to bottom (click) ↓` shown. |
| D | Same as C. |

A earlier control run with `cat -v` in place of Claude confirmed the mechanism for A: 10
ticks produced 80 `^[[A` / `^[OA` sequences on stdin.

## Findings

1. The behaviour remembered as "only the content pane scrolls, the input stays put" is
   Claude Code's fullscreen renderer (https://code.claude.com/docs/en/fullscreen.md), not
   tmux. tmux copy-mode (arm B) scrolls the whole screen.
2. Fullscreen works through finally's tmux even with `mouse off` (arm C). The docs say tmux
   needs `set -g mouse on`; observed here, tmux 3.6a forwarded the wheel to the pane that
   requested mouse reporting.
3. Fullscreen keeps the conversation on the alternate screen, so the tmux pane has no
   scrollback (`history=0`): `finally capture --history` returns only the visible screen for
   such sessions. The readiness gate reads the visible screen and is unaffected.
4. Likely origin of the one-off "magical" session: something switched that Claude to
   fullscreen (the startup "switch to fullscreen" dialog, `/tui fullscreen`, or agent view /
   an attached background session, which always render fullscreen).

## Options for finally

- Per session: launch Claude with `CLAUDE_CODE_NO_FLICKER=1` (finally already supports `env`).
- Globally: `/tui fullscreen` once in any Claude session saves the `tui` setting for every
  Claude session on this machine, inside finally or not.
- tmux `mouse on` is not needed for fullscreen Claude; it only helps classic-renderer agents
  (codex, agy, ...), at the cost of plain-drag copying going to tmux instead of the clipboard.

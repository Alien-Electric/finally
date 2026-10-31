#!/usr/bin/env bash
# Wheel-scroll experiment for finally, isolated from the real deployment.
# Each arm reproduces finally's exact launch sequence (tmuxargs.go / supervisor.go):
#   tmux new-session -d -s <s> -x 200 -y 50 [-e K=V] -c <cwd>
#   tmux send-keys -t =<s>:0.0 -l -- <cmd> ; tmux send-keys -t =<s>:0.0 Enter
#   ttyd -i 127.0.0.1 -p <port> -t fontSize=13 -t theme=... -W tmux -L <sock> attach -t =<s>
# Only socket names and ports differ (7791-7794, outside finally's 7681-7780).
#
# 2x2 design: tmux mouse (off = finally today | on) x Claude renderer (classic | fullscreen).
#   a: mouse off, classic      (= finally today)
#   b: mouse on,  classic
#   c: mouse off, fullscreen   (CLAUDE_CODE_NO_FLICKER=1 via tmux -e, as finally's env field)
#   d: mouse on,  fullscreen
# Mouse-on arms also get history-limit 10000 and ttyd -t macOptionClickForcesSelection=true.
#
# usage: run.sh [--apply] up|down|prompt   (mutating; dry-run unless --apply)
#        run.sh probe                      (read-only: pane state of every arm)
set -euo pipefail

STATE=/tmp/finally-exp
SESSION=finally-exp
TARGET="=$SESSION:0.0"
CWD=$(cd "$(dirname "$0")" && pwd)
AGENT_CMD="claude --model haiku"
THEME='theme={"background":"#000000"}'
ARMS="a b c d"

APPLY=0
ARGS=()
for a in "$@"; do
  if [[ $a == --apply ]]; then APPLY=1; else ARGS+=("$a"); fi
done
ACTION=${ARGS[0]:-}

port_of() { case $1 in a) echo 7791 ;; b) echo 7792 ;; c) echo 7793 ;; d) echo 7794 ;; esac; }
mouse_on() { [[ $1 == b || $1 == d ]]; }
fullscreen() { [[ $1 == c || $1 == d ]]; }

run() {
  if [[ $APPLY == 1 ]]; then "$@"; else printf '  would run:'; printf ' %q' "$@"; echo; fi
}

spawn_ttyd() {
  local arm=$1; shift
  if [[ $APPLY == 1 ]]; then
    nohup ttyd "$@" >"$STATE/ttyd-$arm.log" 2>&1 &
    echo $! >"$STATE/ttyd-$arm.pid"
    echo "  ttyd pid $! -> http://127.0.0.1:$(port_of "$arm")"
  else
    printf '  would spawn:'; printf ' %q' ttyd "$@"; echo
  fi
}

up_arm() {
  local arm=$1 sock=finally-exp-$1 port
  port=$(port_of "$arm")
  local new_session=(new-session -d -s "$SESSION" -x 200 -y 50)
  local ttyd_opts=(-i 127.0.0.1 -p "$port" -t fontSize=13 -t "$THEME")
  if fullscreen "$arm"; then new_session+=(-e CLAUDE_CODE_NO_FLICKER=1); fi
  new_session+=(-c "$CWD")
  echo "arm $arm: socket $sock port $port mouse=$(mouse_on "$arm" && echo on || echo off) renderer=$(fullscreen "$arm" && echo fullscreen || echo classic)"
  if mouse_on "$arm"; then
    run tmux -L "$sock" start-server \; set -g history-limit 10000 \; set -g mouse on \; "${new_session[@]}"
    ttyd_opts+=(-t macOptionClickForcesSelection=true)
  else
    run tmux -L "$sock" "${new_session[@]}"
  fi
  run tmux -L "$sock" send-keys -t "$TARGET" -l -- "$AGENT_CMD"
  run tmux -L "$sock" send-keys -t "$TARGET" Enter
  spawn_ttyd "$arm" "${ttyd_opts[@]}" -W tmux -L "$sock" attach -t "=$SESSION"
}

up() {
  run mkdir -p "$STATE"
  for arm in $ARMS; do up_arm "$arm"; done
}

prompt_text() {
  echo "Respond back with exactly the 100 numbered lines below, one per line, nothing else."
  seq -f 'line %g' 1 100
}

prompt() {
  for arm in $ARMS; do
    echo "arm $arm: paste 100-line prompt + Enter"
    if [[ $APPLY == 1 ]]; then prompt_text | tmux -L "finally-exp-$arm" load-buffer -b exp -; fi
    run tmux -L "finally-exp-$arm" paste-buffer -p -d -b exp -t "$TARGET"
    run sleep 1
    run tmux -L "finally-exp-$arm" send-keys -t "$TARGET" Enter
  done
}

down() {
  for arm in $ARMS; do
    if [[ -f $STATE/ttyd-$arm.pid ]]; then run kill "$(cat "$STATE/ttyd-$arm.pid")"; fi
    if tmux -L "finally-exp-$arm" has-session 2>/dev/null; then run tmux -L "finally-exp-$arm" kill-server; fi
  done
  run rm -rf "$STATE"
}

probe() {
  for arm in $ARMS; do
    local sock=finally-exp-$arm
    echo "== arm $arm (http://127.0.0.1:$(port_of "$arm"))"
    tmux -L "$sock" display -p -t "$TARGET" \
      '   mouse=#{mouse} in_mode=#{pane_in_mode} scroll_pos=#{scroll_position} history=#{history_size}/#{history_limit} alt=#{alternate_on} mouse_any=#{mouse_any_flag}'
    echo "   claude wheel hint visible: $(tmux -L "$sock" capture-pane -p -t "$TARGET" | grep -c 'Scroll wheel is sending arrow keys' || true)"
    echo "   prompt-history recalled:   $(tmux -L "$sock" capture-pane -p -t "$TARGET" | grep -c 'History [0-9]' || true)"
    echo "   visible numbered lines:    $(tmux -L "$sock" capture-pane -p -t "$TARGET" | grep -oE 'line [0-9]+' | sed -n '1p;$p' | tr '\n' ' ')"
  done
}

case $ACTION in
  probe) echo "mode: READ-ONLY"; probe ;;
  up | down | prompt)
    if [[ $APPLY == 1 ]]; then echo "mode: APPLY"; else echo "mode: DRY-RUN (pass --apply to execute)"; fi
    "$ACTION"
    ;;
  *) echo "usage: $0 [--apply] up|down|prompt | probe" >&2; exit 2 ;;
esac

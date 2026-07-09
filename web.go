package main

import (
	"bytes"
	"encoding/json"
	"html/template"
)

const tabPageTemplate = `<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Finally - Agent Orchestration</title>
<style>
  :root { color-scheme: dark; }
  html, body { height: 100%; }
  body {
    margin: 0;
    overflow: hidden;
    background: #000;
    color: #e8e8e8;
    font: 13px ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  }
  #bar {
    position: absolute;
    inset: 0 0 auto 0;
    height: 45px;
    display: flex;
    align-items: center;
    gap: 6px;
    box-sizing: border-box;
    padding: 6px 8px;
    overflow-x: auto;
    overflow-y: hidden;
    background: #101010;
    border-bottom: 1px solid #282828;
  }
  .tab {
    height: 32px;
    max-width: 260px;
    min-width: 110px;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    box-sizing: border-box;
    padding: 0 11px;
    border: 1px solid #303030;
    border-radius: 5px;
    background: #171717;
    color: #bcbcbc;
    font: inherit;
    white-space: nowrap;
    cursor: pointer;
  }
  .tab:hover { border-color: #545454; color: #f0f0f0; }
  .tab.active { background: #252525; border-color: #7a7a7a; color: #fff; }
  .dot {
    width: 8px;
    height: 8px;
    flex: 0 0 8px;
    border-radius: 999px;
    background: #d84a4a;
  }
  .dot.green { background: #31c46a; }
  .dot.yellow { background: #d7b83f; }
  .label {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .meta {
    color: #858585;
    font-size: 12px;
  }
  #wrap {
    position: absolute;
    inset: 45px 0 0 0;
    background: #000;
  }
  .frame {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    border: 0;
    background: #000;
  }
  #empty {
    height: 100%;
    display: none;
    place-items: center;
    color: #777;
  }
  #wrap.empty #empty { display: grid; }
  @media (max-width: 700px) {
    .tab { min-width: 92px; max-width: 180px; }
    .meta { display: none; }
  }
</style>
</head>
<body>
<div id="bar"></div>
<div id="wrap">
  <div id="empty">No sessions</div>
</div>
<script>
const BASE = window.location.origin;
const BOOT_ID = {{.BootID}};
let sessions = {{.InitialSessions}};
let activeId = null;
const frames = {};

function statusText(session) {
  if (session.readiness === 'timed_out') return 'slow';
  if (session.last_error) return 'error';
  return session.status || '';
}

function dotClass(session) {
  if (session.tmux_alive && session.ttyd_alive) return 'green';
  if (session.tmux_alive) return 'yellow';
  return 'red';
}

function chooseActiveSession() {
  if (sessions.some((s) => s.id === activeId)) return;
  activeId = sessions.length ? sessions[0].id : null;
}

// syncFrames keeps one persistent iframe per session, loaded ONCE. Switching
// tabs only toggles visibility, so the live terminal never reloads (no white
// flash) and every agent's terminal stays connected in the background.
function syncFrames() {
  const wrap = document.getElementById('wrap');
  for (const s of sessions) {
    if (!frames[s.id]) {
      const f = document.createElement('iframe');
      f.className = 'frame';
      f.title = s.name || s.id;
      // BOOT_ID busts a stale iframe across server restarts: a new server has a new
      // boot id, so the src differs and the browser loads a fresh ttyd connection
      // instead of reusing a dead websocket from the previous server on the same port.
      f.src = s.url + (s.url.indexOf('?') < 0 ? '?' : '&') + 'b=' + encodeURIComponent(BOOT_ID);
      f.style.visibility = 'hidden';
      wrap.appendChild(f);
      frames[s.id] = f;
    }
  }
  for (const id of Object.keys(frames)) {
    if (!sessions.some((s) => s.id === id)) {
      frames[id].remove();
      delete frames[id];
    } else {
      // visibility (not display) keeps every iframe at full layout size, so the
      // terminal inside (ttyd/xterm) renders correctly even while hidden — no
      // blank-until-second-click when a tab is first shown.
      frames[id].style.visibility = (id === activeId) ? 'visible' : 'hidden';
    }
  }
}

function renderTabs() {
  chooseActiveSession();
  const bar = document.getElementById('bar');
  const wrap = document.getElementById('wrap');
  bar.innerHTML = '';
  wrap.classList.toggle('empty', sessions.length === 0);
  for (const s of sessions) {
    const tab = document.createElement('button');
    tab.className = 'tab' + (activeId === s.id ? ' active' : '');
    tab.type = 'button';
    tab.onclick = function() { activeId = s.id; renderTabs(); };
    const dot = document.createElement('span');
    dot.className = 'dot ' + dotClass(s);
    const label = document.createElement('span');
    label.className = 'label';
    label.textContent = s.name || s.id;
    const meta = document.createElement('span');
    meta.className = 'meta';
    meta.textContent = statusText(s);
    tab.append(dot, label, meta);
    bar.appendChild(tab);
  }
  syncFrames();
}

async function pollStatus() {
  try {
    const resp = await fetch(BASE + '/status');
    if (resp.ok) {
      const data = await resp.json();
      // Server restarted under this open tab → its session ids/ports are stale.
      // Reload the whole page so every iframe rebinds to the new server.
      if (data.boot_id && BOOT_ID && data.boot_id !== BOOT_ID) {
        location.reload();
        return;
      }
      sessions = data.sessions || [];
      renderTabs();
    }
  } catch (e) {}
}

renderTabs();
pollStatus();
setInterval(pollStatus, 1500);
</script>
</body>
</html>`

var tabTemplate = template.Must(template.New("tabpage").Parse(tabPageTemplate))

func renderTabPage(snapshot []statusView, bootID string) string {
	var buf bytes.Buffer
	if snapshot == nil {
		snapshot = []statusView{}
	}
	initial, _ := json.Marshal(snapshot)
	boot, _ := json.Marshal(bootID)
	tabTemplate.Execute(&buf, map[string]interface{}{
		"InitialSessions": template.JS(string(initial)),
		"BootID":          template.JS(string(boot)),
	})
	return buf.String()
}

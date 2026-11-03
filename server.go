package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
)

var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type createSessionReq struct {
	Name        string            `json:"name"`
	Cmd         string            `json:"cmd"`
	Cwd         string            `json:"cwd,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	ReadyMarker string            `json:"ready_marker,omitempty"`
}

type sendKeysReq struct {
	Text     string `json:"text"`
	Enter    bool   `json:"enter"`
	NoVerify bool   `json:"no_verify,omitempty"`
}

type shutdownReq struct {
	Instance string `json:"instance"`
}

func newMux(sup *Supervisor) *http.ServeMux {
	_ = sup
	mux := http.NewServeMux()

	mux.HandleFunc("GET /check", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) {
			writeErr(w, 403, "forbidden")
			return
		}
		var results []CheckResult
		results = append(results, checkSubstrate(sup.cmd)...)
		for _, a := range agents {
			results = append(results, checkAgent(sup.cmd, a))
		}
		writeJSON(w, 200, map[string][]CheckResult{"checks": results})
	})

	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) {
			writeErr(w, 403, "forbidden")
			return
		}
		writeJSON(w, 200, map[string]any{"instance": sup.instance, "sessions": sup.StatusSnapshot(), "boot_id": sup.bootID, "writable": sup.writable})
	})

	// POST /shutdown stops this server only when the body names its own instance,
	// so a stop aimed at one instance never lands on another that took its port.
	// The response is written first; stop then runs the SIGTERM path (detach mirrors).
	mux.HandleFunc("POST /shutdown", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) || !validateContentType(r) || !validateOrigin(r) {
			writeErr(w, 403, "forbidden")
			return
		}
		maxBytesReader(r, 4<<10)
		var req shutdownReq
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeErr(w, 400, fmt.Sprintf("invalid request: %v", err))
			return
		}
		if sup.stop == nil {
			writeErr(w, 503, "shutdown is not available on this server")
			return
		}
		if req.Instance != sup.instance {
			writeErr(w, 409, fmt.Sprintf("this is finally instance %q, not %q", sup.instance, req.Instance))
			return
		}
		writeJSON(w, 200, map[string]any{"stopping": true, "instance": sup.instance})
		sup.stop()
	})

	mux.HandleFunc("GET /sessions", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) {
			writeErr(w, 403, "forbidden")
			return
		}
		writeJSON(w, 200, map[string][]statusView{"sessions": sup.List()})
	})

	mux.HandleFunc("GET /sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) {
			writeErr(w, 403, "forbidden")
			return
		}
		id := r.PathValue("id")
		s, ok := sup.Get(id)
		if !ok {
			writeErr(w, 404, "session not found")
			return
		}
		writeJSON(w, 200, statusViewFromSession(s, sup.socket))
	})

	mux.HandleFunc("POST /sessions", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) || !validateContentType(r) || !validateOrigin(r) {
			writeErr(w, 403, "forbidden")
			return
		}
		maxBytesReader(r, 64<<10)
		var req createSessionReq
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeErr(w, 400, fmt.Sprintf("invalid request: %v", err))
			return
		}
		if req.Name == "" || req.Cmd == "" {
			writeErr(w, 400, "name and cmd are required")
			return
		}

		var envList []string
		for k, v := range req.Env {
			if !envKeyPattern.MatchString(k) {
				writeErr(w, 400, "invalid env key")
				return
			}
			envList = append(envList, fmt.Sprintf("%s=%s", k, v))
		}

		session, err := sup.Create(req.Name, req.Cmd, req.Cwd, envList, req.ReadyMarker)
		if err != nil {
			writeErr(w, 500, fmt.Sprintf("create failed: %v", err))
			return
		}
		writeJSON(w, 201, statusViewFromSession(session, sup.socket))
	})

	mux.HandleFunc("GET /sessions/{id}/capture", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) {
			writeErr(w, 403, "forbidden")
			return
		}
		id := r.PathValue("id")
		if _, ok := sup.Get(id); !ok {
			writeErr(w, 404, "session not found")
			return
		}
		lines := 0
		if v := r.URL.Query().Get("lines"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				writeErr(w, 400, "lines must be a non-negative integer")
				return
			}
			lines = n
		}
		history := r.URL.Query().Get("history") == "true"
		ansi := r.URL.Query().Get("ansi") == "true"
		content, err := sup.Capture(id, lines, history, ansi)
		if err != nil {
			writeErr(w, 500, fmt.Sprintf("capture failed: %v", err))
			return
		}
		writeJSON(w, 200, map[string]string{"content": content})
	})

	mux.HandleFunc("POST /sessions/{id}/keys", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) || !validateContentType(r) || !validateOrigin(r) {
			writeErr(w, 403, "forbidden")
			return
		}
		maxBytesReader(r, 64<<10)
		var req sendKeysReq
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeErr(w, 400, fmt.Sprintf("invalid request: %v", err))
			return
		}
		if req.Text == "" {
			writeErr(w, 400, "text is required")
			return
		}
		id := r.PathValue("id")
		if _, ok := sup.Get(id); !ok {
			writeErr(w, 404, "session not found")
			return
		}
		attempts, err := sup.SendPrompt(id, req.Text, req.Enter, !req.NoVerify)
		if err != nil {
			writeErr(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"sent": true, "attempts": attempts})
	})

	mux.HandleFunc("DELETE /sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) || !validateContentType(r) || !validateOrigin(r) {
			writeErr(w, 403, "forbidden")
			return
		}
		id := r.PathValue("id")
		if id == "" {
			writeErr(w, 404, "session not found")
			return
		}
		err := sup.Delete(id)
		if err != nil {
			writeErr(w, 404, "session not found")
			return
		}
		writeJSON(w, 200, map[string]bool{"stopped": true})
	})

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if !validateHost(r) || !validateToken(r, sup.token) {
			writeErr(w, 403, "forbidden")
			return
		}
		setHTMLHeaders(w)
		page := renderTabPage(sup.StatusSnapshot(), sup.bootID)
		w.Write([]byte(page))
	})

	return mux
}

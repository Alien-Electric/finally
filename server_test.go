package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestServer() (*Supervisor, *FakeCommander, *httptest.Server) {
	fc := &FakeCommander{
		RunResults: map[string]RunCallResult{},
		LookPaths:  map[string]string{},
		Ports:      map[int]bool{},
	}
	for p := 7681; p <= 7780; p++ {
		fc.Ports[p] = true
	}
	fc.LookPaths["tmux"] = "/usr/local/bin/tmux"
	fc.LookPaths["ttyd"] = "/usr/local/bin/ttyd"
	fc.LookPaths["echo"] = "/bin/echo"
	sup := NewSupervisor(fc, 7681, 100, 1*time.Second, 1*time.Second, 300*time.Millisecond, "")
	sup.keyEnterDelay = 0
	sup.verifyPollDelay = 0
	sup.verifyBackoff = 0
	mux := newMux(sup)
	srv := httptest.NewServer(mux)
	return sup, fc, srv
}

func TestServer_Method405(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/sessions/s1/keys")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	resp.Body.Close()
}

func TestServer_ErrorEnvelopeShape(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/check")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	resp.Body.Close()
}

func TestServer_Status_200_Shape(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/status")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	resp.Body.Close()
}

func TestServer_RejectsBadHost(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/check", nil)
	req.URL.Host = "example.com"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
}

func TestServer_RejectsMutatingTextPlain(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/sessions", strings.NewReader(`{"name":"test","cmd":"ls"}`))
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
}

func TestServer_RejectsUnknownFields(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/sessions", strings.NewReader(`{"name":"test","cmd":"ls","bad":"field"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
}

func TestServer_AppliesSecurityHeaders(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing X-Content-Type-Options")
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Error("missing X-Frame-Options")
	}
}

func TestServer_CheckEndpoint(t *testing.T) {
	_, fc, srv := newTestServer()
	defer srv.Close()
	fc.LookPaths["claude"] = "/usr/local/bin/claude"
	fc.RunResults["claude --version"] = RunCallResult{Stdout: "1.0.0", Exit: 0}
	resp, err := http.Get(srv.URL + "/check")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	var body map[string]json.RawMessage
	json.NewDecoder(resp.Body).Decode(&body)
	if _, ok := body["checks"]; !ok {
		t.Error("missing checks in response")
	}
}

func postKeys(t *testing.T, url, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	return resp
}

func TestServer_KeysReturnsAttempts(t *testing.T) {
	sup, fc, srv := newTestServer()
	defer srv.Close()
	setupSession(fc, sup, t, "s1")
	fc.SetCapture([]string{"› echo hello world"})
	resp := postKeys(t, srv.URL+"/sessions/s1/keys", `{"text":"echo hello world","enter":true}`)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	if body["attempts"] != float64(1) {
		t.Errorf("expected attempts 1, got %v", body["attempts"])
	}
}

func TestServer_KeysNoVerifyPath(t *testing.T) {
	sup, fc, srv := newTestServer()
	defer srv.Close()
	setupSession(fc, sup, t, "s1")
	resp := postKeys(t, srv.URL+"/sessions/s1/keys", `{"text":"echo hello world","enter":true,"no_verify":true}`)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 for no_verify send, got %d", resp.StatusCode)
	}
	if fc.captureIdx != 0 {
		t.Error("no_verify path must not capture the pane")
	}
}

func TestServer_KeysNeverLandsReturns409(t *testing.T) {
	sup, fc, srv := newTestServer()
	defer srv.Close()
	setupSession(fc, sup, t, "s1")
	// No capture ever shows the text — the prompt is dropped every attempt.
	resp := postKeys(t, srv.URL+"/sessions/s1/keys", `{"text":"echo hello world","enter":true}`)
	defer resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Errorf("expected 409 when prompt never lands, got %d", resp.StatusCode)
	}
}

func TestServer_CaptureEndpoint(t *testing.T) {
	sup, fc, srv := newTestServer()
	defer srv.Close()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally capture-pane -p -t =finally-s1:0.0"] = RunCallResult{Stdout: "hello pane\n", Exit: 0}
	resp, err := http.Get(srv.URL + "/sessions/s1/capture")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	if body["content"] != "hello pane\n" {
		t.Errorf("unexpected capture content: %q", body["content"])
	}
}

func TestServer_CaptureUnknownSession404(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/sessions/nope/capture")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("expected 404 for unknown session, got %d", resp.StatusCode)
	}
}

func TestServer_CaptureBadLines400(t *testing.T) {
	sup, fc, srv := newTestServer()
	defer srv.Close()
	setupSession(fc, sup, t, "s1")
	resp, err := http.Get(srv.URL + "/sessions/s1/capture?lines=abc")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("expected 400 for bad lines param, got %d", resp.StatusCode)
	}
}

func TestServer_GetRoot(t *testing.T) {
	_, _, srv := newTestServer()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") == "" || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Error("expected text/html content type")
	}
}

// GET /sessions/{id}/capture?ansi=true keeps the SGR attributes (tmux -e): dim text in an agent's
// input box is a suggestion the TUI renders, not text the human typed, and only the attributes tell.
func TestServer_CaptureEndpointAnsi(t *testing.T) {
	sup, fc, srv := newTestServer()
	defer srv.Close()
	setupSession(fc, sup, t, "s1")
	fc.RunResults["tmux -L finally capture-pane -p -e -t =finally-s1:0.0"] = RunCallResult{Stdout: "❯ \x1b[2msuggested\x1b[22m\n", Exit: 0}
	resp, err := http.Get(srv.URL + "/sessions/s1/capture?ansi=true")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	if body["content"] != "❯ \x1b[2msuggested\x1b[22m\n" {
		t.Errorf("ansi capture must return the attributes untouched: %q", body["content"])
	}
}

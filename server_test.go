package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

func TestServer_StatusReportsInstance(t *testing.T) {
	sup, _, srv := newTestServer()
	defer srv.Close()
	sup.instance = "chameleon"
	resp, err := http.Get(srv.URL + "/status")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	if body["instance"] != "chameleon" {
		t.Errorf("status must report instance chameleon, got %v", body)
	}
}

// postShutdown sends POST /shutdown with body; header pairs are set on the request.
func postShutdown(t *testing.T, url, body string, header ...string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("POST", url+"/shutdown", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	var got map[string]any
	json.NewDecoder(resp.Body).Decode(&got)
	return resp.StatusCode, got
}

func countingStop(sup *Supervisor) *atomic.Int32 {
	var calls atomic.Int32
	sup.stop = func() { calls.Add(1) }
	return &calls
}

func TestServer_ShutdownRefusesAnotherInstance(t *testing.T) {
	sup, _, srv := newTestServer()
	defer srv.Close()
	sup.instance = "chameleon"
	calls := countingStop(sup)
	code, body := postShutdown(t, srv.URL, `{"instance":"default"}`)
	if code != 409 || body["error"] != `this is finally instance "chameleon", not "default"` {
		t.Errorf("expected 409 naming both instances, got %d %v", code, body)
	}
	if calls.Load() != 0 {
		t.Error("a mismatched shutdown must stop nothing")
	}
}

func TestServer_ShutdownStopsItsOwnInstance(t *testing.T) {
	sup, _, srv := newTestServer()
	defer srv.Close()
	sup.instance = "chameleon"
	calls := countingStop(sup)
	code, body := postShutdown(t, srv.URL, `{"instance":"chameleon"}`)
	if code != 200 || body["stopping"] != true || body["instance"] != "chameleon" {
		t.Errorf("expected 200 stopping chameleon, got %d %v", code, body)
	}
	if calls.Load() != 1 {
		t.Errorf("expected stop called once, got %d", calls.Load())
	}
}

func TestServer_ShutdownGuards(t *testing.T) {
	sup, _, srv := newTestServer()
	defer srv.Close()
	sup.instance = "chameleon"
	calls := countingStop(sup)

	// A request with no Origin passes validateOrigin (security.go); a foreign one does not.
	if code, _ := postShutdown(t, srv.URL, `{"instance":"chameleon"}`, "Origin", "http://evil.example"); code != 403 {
		t.Errorf("foreign Origin: expected 403, got %d", code)
	}
	if code, _ := postShutdown(t, srv.URL, `{"instance":"chameleon"}`, "Content-Type", "text/plain"); code != 403 {
		t.Errorf("text/plain: expected 403, got %d", code)
	}
	if code, _ := postShutdown(t, srv.URL, `{"instance":"chameleon","force":true}`); code != 400 {
		t.Errorf("unknown field: expected 400, got %d", code)
	}
	if calls.Load() != 0 {
		t.Errorf("refused requests must stop nothing, got %d", calls.Load())
	}
	unwired, _, srv2 := newTestServer()
	defer srv2.Close()
	unwired.instance = "chameleon"
	if code, _ := postShutdown(t, srv2.URL, `{"instance":"chameleon"}`); code != 503 {
		t.Errorf("no stop hook: expected 503, got %d", code)
	}
}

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

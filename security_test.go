package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestValidateHost_Localhost(t *testing.T) {
	r, _ := http.NewRequest("GET", "http://localhost:8088/test", nil)
	if !validateHost(r) {
		t.Error("expected localhost to be valid")
	}
}

func TestValidateHost_External(t *testing.T) {
	r, _ := http.NewRequest("GET", "http://example.com:8088/test", nil)
	if validateHost(r) {
		t.Error("expected external host to be rejected")
	}
}

func TestValidateContentType_Json(t *testing.T) {
	r, _ := http.NewRequest("POST", "/test", nil)
	r.Header.Set("Content-Type", "application/json")
	if !validateContentType(r) {
		t.Error("expected application/json to be valid")
	}
}

func TestValidateContentType_NotJson(t *testing.T) {
	r, _ := http.NewRequest("POST", "/test", nil)
	r.Header.Set("Content-Type", "text/plain")
	if validateContentType(r) {
		t.Error("expected text/plain to be rejected")
	}
}

func TestValidateOrigin_CrossSite(t *testing.T) {
	r, _ := http.NewRequest("POST", "/test", nil)
	r.Header.Set("Origin", "http://evil.com")
	if validateOrigin(r) {
		t.Error("expected cross-site origin to be rejected")
	}
	r2, _ := http.NewRequest("POST", "/test", nil)
	r2.Header.Set("Sec-Fetch-Site", "cross-site")
	if validateOrigin(r2) {
		t.Error("expected cross-site Sec-Fetch-Site to be rejected")
	}
}

func TestMaxBytesReader(t *testing.T) {
	r, _ := http.NewRequest("POST", "/test", nil)
	maxBytesReader(r, 64<<10)
	if r.Body == nil {
		t.Error("body should not be nil")
	}
}

func TestSetSecurityHeaders(t *testing.T) {
	rec := &testResponseWriter{headers: make(http.Header)}
	setSecurityHeaders(rec)
	if rec.headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing X-Content-Type-Options")
	}
	if rec.headers.Get("X-Frame-Options") != "DENY" {
		t.Error("missing X-Frame-Options")
	}
}

// Bug I: the tab page (web.go) serves inline <script> and <style>. A CSP that
// falls back to default-src 'self' blocks both — the JS never runs (no tabs, no
// polling) and the CSS never applies, leaving a dead "No sessions" page. The CSP
// must explicitly permit inline script + style.
func TestSecurityHeaders_CSPAllowsInlineScriptAndStyle(t *testing.T) {
	rec := &testResponseWriter{headers: make(http.Header)}
	setSecurityHeaders(rec)
	csp := rec.headers.Get("Content-Security-Policy")
	for _, want := range []string{"script-src 'self' 'unsafe-inline'", "style-src 'self' 'unsafe-inline'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP missing %q (inline page assets would be blocked); got %q", want, csp)
		}
	}
}

func TestWriteJSON(t *testing.T) {
	rec := &testResponseWriter{headers: make(http.Header)}
	writeJSON(rec, 200, map[string]string{"key": "value"})
	if rec.status != 200 {
		t.Errorf("expected status 200, got %d", rec.status)
	}
	if rec.headers.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("unexpected content type: %s", rec.headers.Get("Content-Type"))
	}
}

func TestWriteErr(t *testing.T) {
	rec := &testResponseWriter{headers: make(http.Header)}
	writeErr(rec, 400, "bad request")
	if rec.status != 400 {
		t.Errorf("expected status 400, got %d", rec.status)
	}
}

func TestValidateToken_NoToken(t *testing.T) {
	r, _ := http.NewRequest("GET", "/test", nil)
	if !validateToken(r, "") {
		t.Error("expected no-token mode to pass validation")
	}
}

func TestValidateToken_WrongToken(t *testing.T) {
	r, _ := http.NewRequest("GET", "/test", nil)
	r.Header.Set("Authorization", "Bearer wrong")
	if validateToken(r, "secret") {
		t.Error("expected wrong token to fail")
	}
}

func TestValidateToken_RightToken(t *testing.T) {
	r, _ := http.NewRequest("GET", "/test", nil)
	r.Header.Set("Authorization", "Bearer secret")
	if !validateToken(r, "secret") {
		t.Error("expected correct token to pass")
	}
}

type testResponseWriter struct {
	headers http.Header
	status  int
	body    []byte
}

func (w *testResponseWriter) Header() http.Header        { return w.headers }
func (w *testResponseWriter) WriteHeader(statusCode int) { w.status = statusCode }
func (w *testResponseWriter) Write(data []byte) (int, error) {
	w.body = append(w.body, data...)
	return len(data), nil
}

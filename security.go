package main

import (
	"encoding/json"
	"mime"
	"net/http"
	"strings"
)

func validateHost(r *http.Request) bool {
	host := strings.Split(r.Host, ":")[0]
	return host == "127.0.0.1" || host == "localhost"
}

func validateContentType(r *http.Request) bool {
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	return ct == "application/json"
}

func validateOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin != "" {
		host := strings.Split(strings.TrimPrefix(origin, "http://"), ":")[0]
		return host == "127.0.0.1" || host == "localhost"
	}
	secFetchSite := r.Header.Get("Sec-Fetch-Site")
	if secFetchSite == "cross-site" {
		return false
	}
	return true
}

func maxBytesReader(r *http.Request, limit int64) {
	r.Body = http.MaxBytesReader(nil, r.Body, limit)
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self' ws://127.0.0.1:*; frame-src 'self' http://127.0.0.1:*")
}

func setHTMLHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	setSecurityHeaders(w)
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func validateToken(r *http.Request, token string) bool {
	if token == "" {
		return true
	}
	auth := r.Header.Get("Authorization")
	return strings.HasPrefix(auth, "Bearer ") && strings.TrimPrefix(auth, "Bearer ") == token
}

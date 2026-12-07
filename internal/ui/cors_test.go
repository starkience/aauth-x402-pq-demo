package ui

import (
	"net/http"
	"strings"
	"testing"
)

func TestCORSAllowedOrigin(t *testing.T) {
	const site = "https://demo.example"
	srv := newTestServer(t, Options{AllowedOrigins: []string{site}})

	// Preflight for the JSON POST.
	req, _ := http.NewRequest(http.MethodOptions, srv.URL+"/api/run", nil)
	req.Header.Set("Origin", site)
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent || res.Header.Get("Access-Control-Allow-Origin") != site ||
		!strings.Contains(res.Header.Get("Access-Control-Allow-Methods"), "POST") ||
		!strings.Contains(strings.ToLower(res.Header.Get("Access-Control-Allow-Headers")), "content-type") {
		t.Fatalf("preflight: %d %v", res.StatusCode, res.Header)
	}

	// Simple GET from the site.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/api/config", nil)
	req.Header.Set("Origin", site)
	res, _ = http.DefaultClient.Do(req)
	res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != site || !strings.Contains(res.Header.Get("Vary"), "Origin") {
		t.Fatalf("GET from site: %v", res.Header)
	}
	if res.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("credentials must not be allowed")
	}

	// Any other origin gets no CORS grant.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/api/config", nil)
	req.Header.Set("Origin", "https://evil.example")
	res, _ = http.DefaultClient.Do(req)
	res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("other origin granted: %v", res.Header)
	}
}

func TestNoCORSByDefault(t *testing.T) {
	srv := newTestServer(t, Options{})
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/config", nil)
	req.Header.Set("Origin", "https://demo.example")
	res, _ := http.DefaultClient.Do(req)
	res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("CORS granted without AllowedOrigins: %v", res.Header)
	}
}

func TestPageHasAPIBaseMeta(t *testing.T) {
	srv := newTestServer(t, Options{})
	_, body := get(t, srv.URL+"/")
	if !strings.Contains(body, `<meta name="api-base" content="">`) {
		t.Fatal("page lacks an empty api-base meta (same origin by default)")
	}
}

package ui

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestPageServed(t *testing.T) {
	srv := newTestServer(t, Options{})
	res, body := get(t, srv.URL+"/")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET /: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	for _, id := range []string{`id="run"`, `id="steps"`, `id="lanes"`, `id="detail"`, `value="live-hosted"`} {
		if !strings.Contains(body, id) {
			t.Errorf("page lacks %s", id)
		}
	}
	all := body
	for _, p := range []string{"/static/app.js", "/static/app.css"} {
		r, b := get(t, srv.URL+p)
		if r.StatusCode != 200 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
		all += b
	}
	// Offline rule: no external hosts except the block explorer and plain
	// links to GitHub (the spec PR and this repo); the page loads nothing
	// from either, and its CSP would block it.
	for _, u := range regexp.MustCompile(`https?://[^\s"'<>)]+`).FindAllString(all, -1) {
		if !strings.HasPrefix(u, "https://sepolia.basescan.org/") && !strings.HasPrefix(u, "https://github.com/") {
			t.Errorf("external URL in page: %s", u)
		}
	}
}

func TestConfigListsSteps(t *testing.T) {
	srv := newTestServer(t, Options{})
	_, body := get(t, srv.URL+"/api/config")
	var cfg struct {
		Steps []Step `json:"steps"`
	}
	if err := json.Unmarshal([]byte(body), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Steps) != 11 {
		t.Fatalf("config lists %d steps, want 11", len(cfg.Steps))
	}
	for i, s := range cfg.Steps {
		if s.N != i+1 || s.Title == "" || s.From == "" || s.To == "" || s.Tag == "" {
			t.Errorf("step %d incomplete: %+v", i+1, s)
		}
	}
}

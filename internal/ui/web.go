package ui

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
)

//go:embed web
var webFS embed.FS

// registerPage serves the page at / and its assets under /static/.
// UI_WEB_DIR, when set, serves the page from that directory instead of
// the embedded copy, so edits show on reload (local development only).
func registerPage(mux *http.ServeMux) {
	sub, _ := fs.Sub(webFS, "web")
	if dir := os.Getenv("UI_WEB_DIR"); dir != "" {
		sub = os.DirFS(dir)
	}
	static := http.StripPrefix("/static/", http.FileServerFS(sub))
	mux.Handle("GET /static/", noCache(static))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, sub, "index.html")
	})
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

// stepList is every step as planned, for the page to show before a run.
func stepList() []Step {
	out := make([]Step, 0, len(steps))
	for n := 1; n <= len(steps); n++ {
		out = append(out, newStep(n, "planned"))
	}
	return out
}

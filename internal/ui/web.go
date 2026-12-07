package ui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web
var webFS embed.FS

// registerPage serves the page at / and its assets under /static/.
func registerPage(mux *http.ServeMux) {
	sub, _ := fs.Sub(webFS, "web")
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

// Package spa serves the built React app from the binary.
package spa

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// The build emits static CSS and module scripts, so no 'unsafe-inline' is needed.
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
	"form-action 'self'; frame-ancestors 'none'"

// Handler serves files from dist and falls back to index.html for client
// routes. index.html is always revalidated so users get a new build after a deploy.
func Handler(dist fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			web.WriteProblem(w, http.StatusMethodNotAllowed, "", otel.TraceID(r.Context()))
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")

		if name != "" && name != "index.html" {
			if f, err := fs.Stat(dist, name); err == nil && !f.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				http.ServeFileFS(w, r, dist, name) //nolint:gosec // name is cleaned and fs.FS refuses paths with ".."
				return
			}
			if strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r) // a missing chunk must not be answered with HTML
				return
			}
		}

		index, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			index = []byte("<!doctype html><title>keelson</title><p>Frontend not built. Run <code>make web</code>.</p>")
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", csp)
		_, _ = w.Write(index)
	})
}

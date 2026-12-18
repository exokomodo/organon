// Package web embeds and serves the compiled TypeScript live visualizer SPA.
package web

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed dist/*
var distFS embed.FS

// Handler returns an http.Handler that serves the embedded Organon live web visualizer SPA.
// It serves index.html on "/" and "/runs/{run_id}", serves static assets under "/assets/*"
// (as well as top-level "/app.js" and "/styles.css") with explicit Content-Type and cache
// headers, and returns 404 for unknown "/api/*" paths or missing assets.
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic("embedded dist filesystem unavailable: " + err.Error())
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		cleanPath := path.Clean("/" + r.URL.Path)

		// Never fall back to index.html for API or internal control paths.
		if cleanPath == "/api" || strings.HasPrefix(cleanPath, "/api/") ||
			cleanPath == "/internal" || strings.HasPrefix(cleanPath, "/internal/") {
			http.NotFound(w, r)
			return
		}

		// SPA shell routes: "/" and "/runs/{run_id}".
		if cleanPath == "/" || isRunRoute(cleanPath) {
			serveEmbeddedFile(w, r, sub, "index.html")
			return
		}

		// Static asset routes: "/assets/<file>" or top-level "/app.js", "/styles.css".
		var assetName string
		switch {
		case strings.HasPrefix(cleanPath, "/assets/"):
			assetName = strings.TrimPrefix(cleanPath, "/assets/")
		case cleanPath == "/app.js", cleanPath == "/styles.css":
			assetName = strings.TrimPrefix(cleanPath, "/")
		default:
			http.NotFound(w, r)
			return
		}

		if assetName == "" || strings.Contains(assetName, "..") || strings.HasPrefix(assetName, "/") {
			http.NotFound(w, r)
			return
		}

		serveEmbeddedFile(w, r, sub, assetName)
	})
}

func isRunRoute(cleanPath string) bool {
	if !strings.HasPrefix(cleanPath, "/runs/") {
		return false
	}
	rest := strings.TrimPrefix(cleanPath, "/runs/")
	// Match "/runs/{run_id}" strictly (non-empty single segment, no asset extension).
	return rest != "" && !strings.Contains(rest, "/") && !strings.Contains(rest, ".")
}

func serveEmbeddedFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", contentTypeFor(name))
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func contentTypeFor(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json; charset=utf-8"
	case ".map":
		return "application/json; charset=utf-8"
	default:
		if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
			return ct
		}
		return "application/octet-stream"
	}
}

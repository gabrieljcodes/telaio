package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed placeholder.html all:dist
var assets embed.FS

// Handler serves the embedded compiled Vite SPA in web/dist, falling back cleanly
// to placeholder.html when web/dist has not been built yet (e.g. fresh checkouts).
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Never mask missing /api/* endpoints with the SPA HTML shell.
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
			http.NotFound(w, r)
			return
		}

		indexBytes, err := assets.ReadFile("dist/index.html")
		distFS, subErr := fs.Sub(assets, "dist")
		if err != nil || subErr != nil {
			servePlaceholder(w, r)
			return
		}

		cleanPath := path.Clean("/" + r.URL.Path)
		rel := strings.TrimPrefix(cleanPath, "/")

		if rel == "" || rel == "index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(indexBytes)
			}
			return
		}

		// Serve static files from dist/ if present and not a directory.
		if f, oerr := distFS.Open(rel); oerr == nil {
			fi, serr := f.Stat()
			_ = f.Close()
			if serr == nil && !fi.IsDir() && rel != "keep.txt" {
				if strings.HasPrefix(rel, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "public, max-age=3600")
				}
				http.FileServer(http.FS(distFS)).ServeHTTP(w, r)
				return
			}
		}

		// Missing file with an explicit extension (e.g. .js/.css/.woff2/.map) must 404.
		if path.Ext(rel) != "" {
			http.NotFound(w, r)
			return
		}

		// SPA fallback for client routes without extensions.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(indexBytes)
		}
	})
}

func servePlaceholder(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	data, err := assets.ReadFile("placeholder.html")
	if err != nil {
		http.Error(w, "missing embedded shell", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

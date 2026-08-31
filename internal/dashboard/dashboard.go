// Package dashboard contains the dependency-free browser dashboard.
package dashboard

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"net/http"
	"strconv"
)

//go:embed index.html dashboard.css dashboard.js
var files embed.FS

type asset struct {
	body        []byte
	contentType string
	cache       string
	etag        string
}

var assets = loadAssets()

func loadAssets() map[string]asset {
	specs := map[string]struct {
		file, contentType, cache string
	}{
		"/dashboard":               {"index.html", "text/html; charset=utf-8", "no-store"},
		"/dashboard/":              {"index.html", "text/html; charset=utf-8", "no-store"},
		"/dashboard/dashboard.css": {"dashboard.css", "text/css; charset=utf-8", "public, max-age=86400"},
		"/dashboard/dashboard.js":  {"dashboard.js", "text/javascript; charset=utf-8", "public, max-age=86400"},
	}
	out := make(map[string]asset, len(specs))
	for path, spec := range specs {
		body, err := files.ReadFile(spec.file)
		if err != nil {
			panic(fmt.Sprintf("dashboard: read embedded %s: %v", spec.file, err))
		}
		sum := sha256.Sum256(body)
		out[path] = asset{
			body:        body,
			contentType: spec.contentType,
			cache:       spec.cache,
			etag:        fmt.Sprintf(`"%x"`, sum),
		}
	}
	return out
}

// Handler serves the dashboard shell and its embedded, same-origin assets.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		resource, ok := assets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Cache-Control", resource.cache)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Content-Type", resource.contentType)
		w.Header().Set("ETag", resource.etag)
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Header.Get("If-None-Match") == resource.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(resource.body)))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(resource.body)
	})
}

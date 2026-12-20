// Package moduleui serves module-owned pages and shared skin assets.
package moduleui

import (
	"embed"
	"net/http"
)

//go:embed skin.js base.css
var shared embed.FS

// Mount must be called on the module's authenticated mux.
func Mount(mux *http.ServeMux, assets embed.FS) {
	for name, mime := range map[string]string{"index.html": "text/html", "app.js": "text/javascript", "app.css": "text/css", "skin.js": "text/javascript", "base.css": "text/css"} {
		files := assets
		if name == "skin.js" || name == "base.css" {
			files = shared
		}
		data, err := files.ReadFile(name)
		if err != nil {
			panic(err)
		}
		path := "/ui/" + name
		if name == "index.html" {
			path = "/ui/{$}"
		}
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", mime+"; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(data)
		})
	}
	mux.HandleFunc("GET /ui", func(w http.ResponseWriter, r *http.Request) {
		// Keep the module proxy prefix when resolving asset paths.
		location := "ui/"
		if r.URL.RawQuery != "" {
			location += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
}

package server

import (
	"net/http"

	"github.com/kooler/consolelogserver/web"
)

func staticHandler() http.Handler {
	// Serve /static/* from the embedded web assets.
	// Example: /static/cls.js -> web/cls.js
	fs := http.StripPrefix("/static/", http.FileServer(http.FS(web.Assets)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// cls.js is embedded by other sites, and a <script crossorigin="anonymous">
		// tag (needed for readable error stacks) is refused without this header.
		// Static files are public, so any origin may read them.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		fs.ServeHTTP(w, r)
	})
}

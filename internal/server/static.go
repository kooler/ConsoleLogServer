package server

import (
	"net/http"

	"github.com/kooler/consolelogserver/web"
)

func staticHandler() http.Handler {
	// Serve /static/* from the embedded web assets.
	// Example: /static/cls.js -> web/cls.js
	return http.StripPrefix("/static/", http.FileServer(http.FS(web.Assets)))
}

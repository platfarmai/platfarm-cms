package main

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// web/dist is produced by the Vite build stage and embedded into the binary.
// Served behind the gateway at /api/cms/console/ (see plugin.yaml admin_ui).
//
//go:embed all:web/dist
var distFS embed.FS

const consolePrefix = "/api/cms/console"

// mountConsole serves the embedded SPA. Any unknown sub-path falls back to
// index.html so client-side routing works. Auth is enforced by the gateway
// (JWT plugin + SSO cookie), so these routes need no extra middleware.
func mountConsole(r *gin.Engine) {
	sub, err := fs.Sub(distFS, "web/dist")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))

	serve := func(c *gin.Context) {
		rel := strings.TrimPrefix(c.Request.URL.Path, consolePrefix)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			rel = "index.html"
		}
		if _, err := fs.Stat(sub, rel); err != nil {
			rel = "index.html" // SPA fallback
		}
		req := c.Request.Clone(c.Request.Context())
		req.URL.Path = "/" + rel
		fileServer.ServeHTTP(c.Writer, req)
	}

	r.GET(consolePrefix, func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, consolePrefix+"/")
	})
	r.GET(consolePrefix+"/*filepath", serve)
}

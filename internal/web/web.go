// Package web contains HTTP middleware (headers, logging) and serving of the embedded UI.
package web

import (
	"log/slog"
	"mime"
	"net/http"
	"time"
)

func init() { _ = mime.AddExtensionType(".webmanifest", "application/manifest+json") }

// img-src: the snapshots of přehraj.to that preview the seek bar of the player. media-src: the player of the catalog may load a video straight from the CDN of přehraj.to (VIDEOSAT_STREAM).
const csp = "default-src 'self'; img-src 'self' data: https://thumb.prehrajto.cz; media-src 'self' https://*.premiumcdn.net"

// SecurityHeaders sets the security headers of all responses.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// RequestLog writes one line per request (without the query, headers and cookies).
func RequestLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration", time.Since(start).Round(time.Microsecond))
	})
}

// Static serves the embedded UI files; they must refresh after a binary change, hence no-cache.
func Static(fsys http.FileSystem) http.Handler {
	files := http.FileServer(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		// iOS asks for the icon of the home screen at the root when it does not find (or cannot read) the link of the page
		if r.URL.Path == "/apple-touch-icon.png" || r.URL.Path == "/apple-touch-icon-precomposed.png" {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/icons/apple-touch-icon.png"
			files.ServeHTTP(w, r2)
			return
		}
		files.ServeHTTP(w, r)
	})
}

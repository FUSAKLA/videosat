package api

import (
	_ "embed"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"videosat/internal/auth"
)

//go:embed openapi.yaml
var openapiSpec []byte

func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	_, _ = w.Write(openapiSpec)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PIN string `json:"pin"`
	}
	if !decode(w, r, &body) {
		return
	}
	id, err := s.auth.Login(auth.ClientIP(r), body.PIN)
	switch err {
	case nil:
		http.SetCookie(w, auth.Secure(s.auth.Cookie(id), r))
		w.WriteHeader(http.StatusNoContent)
	case auth.ErrRateLimited:
		writeErrorf(w, http.StatusTooManyRequests, "rate_limited", "Příliš mnoho pokusů, zkus to později.")
	case auth.ErrBadPIN:
		writeErrorf(w, http.StatusUnauthorized, "unauthorized", "Nesprávný PIN.")
	default:
		s.fail(w, r, err)
	}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(s.auth.SessionOf(r))
	http.SetCookie(w, auth.Secure(auth.ClearCookie(), r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Stats(r.Context(), s.cfg.DataDir)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"titles": st.Titles, "media_files": st.MediaFiles, "media_bytes": st.MediaBytes,
		"disk_free_bytes": st.DiskFree, "version": s.version,
		"limits": map[string]map[string]any{
			"poster":     {"bytes": s.cfg.MaxPosterBytes, "px": s.cfg.MaxPosterPx, "formats": "JPEG, PNG, WebP"},
			"preview":    {"bytes": s.cfg.MaxPreviewBytes, "px": s.cfg.MaxPreviewPx, "formats": "GIF"},
			"background": {"bytes": s.cfg.MaxBackgroundBytes, "px": s.cfg.MaxBackgroundPx, "upload_bytes": s.cfg.MaxBackgroundUploadBytes, "formats": "JPEG, PNG, WebP", "resized": true},
		},
	})
}

func (s *Server) backup(w http.ResponseWriter, r *http.Request) {
	dir, err := os.MkdirTemp("", "videosat-backup-")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer os.RemoveAll(dir)
	dest := filepath.Join(dir, "catalog.db")
	if err := s.store.Backup(r.Context(), dest); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="catalog-`+time.Now().Format("2006-01-02")+`.db"`)
	http.ServeFile(w, r, dest)
}

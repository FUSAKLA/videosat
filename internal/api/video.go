package api

import (
	"net/http"
	"os"
	"path/filepath"
	"time"

	"videosat/internal/db"
	"videosat/internal/playback"
	"videosat/internal/videodl"
)

// Videos is the local video storage the API serves from and controls (nil = the feature is off).
type Videos interface {
	Path(name string) string
	Remove(files []string) error
	Wake()
	// Stored: a directory for the videos is set and exists. Downloading: the downloader runs.
	Stored() bool
	Downloading() bool
}

// SetPlayback attaches the tracker that is told when a stored video is being served.
func (s *Server) SetPlayback(t *playback.Tracker) { s.playback = t }

// SetVideos attaches the local video storage.
func (s *Server) SetVideos(v Videos) { s.videos = v }

func (s *Server) serveVideo(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if s.videos == nil || !s.videos.Stored() || !videodl.ValidName(file) {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	ok, err := s.store.LocalFileExists(r.Context(), file)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := os.Open(s.videos.Path(file))
	if !ok || err != nil {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	s.playback.Beat()
	// A film takes longer than the server's write timeout; the deadline applies to this response only.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, file, st.ModTime(), f)
}

// serveVideoThumb serves a snapshot for the preview of the seek bar of a stored video (see videodl.MakeThumbs).
func (s *Server) serveVideoThumb(w http.ResponseWriter, r *http.Request) {
	file, img := r.PathValue("file"), r.PathValue("img")
	if s.videos == nil || !s.videos.Stored() || !videodl.ValidName(file) || !videodl.ValidThumb(img) {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	ok, err := s.store.LocalFileExists(r.Context(), file) // only the snapshots of a video the catalog serves
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := os.Open(videodl.ThumbPath(filepath.Dir(s.videos.Path(file)), file, img))
	if !ok || err != nil {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // the name of a video is never reused
	http.ServeContent(w, r, img, st.ModTime(), f)
}

func (s *Server) videosOr404(w http.ResponseWriter) bool {
	if s.videos == nil || !s.videos.Downloading() {
		writeErrorf(w, http.StatusNotFound, "not_found", "Stahování videí je vypnuté (Nastavení v administraci).")
		return false
	}
	return true
}

func (s *Server) startDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok || !s.videosOr404(w) {
		if !ok {
			s.fail(w, r, db.ErrNotFound)
		}
		return
	}
	if err := s.store.SetDownload(r.Context(), id, true); err != nil {
		s.fail(w, r, err)
		return
	}
	s.videos.Wake()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) stopDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok || !s.videosOr404(w) {
		if !ok {
			s.fail(w, r, db.ErrNotFound)
		}
		return
	}
	if err := s.store.SetDownload(r.Context(), id, false); err != nil {
		s.fail(w, r, err)
		return
	}
	files, err := s.store.DeleteLocal(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.videos.Remove(files); err != nil {
		s.log.Warn("removing the video files", "title", id, "err", err)
	}
	w.WriteHeader(http.StatusNoContent)
}

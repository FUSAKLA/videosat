package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"videosat/internal/db"
	"videosat/internal/media"
	"videosat/internal/model"
)

const multipartOverhead = 64 << 10

func (s *Server) serveMedia(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if !media.ValidName(file) {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFile(w, r, s.media.Path(file))
}

func (s *Server) listMedia(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListMedia(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type out struct {
		db.MediaInfo
		URL string `json:"url"`
	}
	res := make([]out, len(items))
	for i, m := range items {
		res[i] = out{m, "/media/" + m.File}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": res})
}

// uploadMedia accepts multipart; the kind field must precede the file (or be given in the ?kind= query).
func (s *Server) uploadMedia(w http.ResponseWriter, r *http.Request) {
	limit := s.cfg.MaxUploadBytes() + multipartOverhead
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	mr, err := r.MultipartReader()
	if err != nil {
		s.fail(w, r, &media.InvalidError{Msg: "očekává se multipart/form-data"})
		return
	}
	kind := r.URL.Query().Get("kind")
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			s.fail(w, r, model.FieldErrors{"file": "chybí soubor (pole file)"})
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		switch part.FormName() {
		case "kind":
			b, _ := io.ReadAll(io.LimitReader(part, 32))
			kind = strings.TrimSpace(string(b))
		case "file":
			if kind == "" {
				s.fail(w, r, model.FieldErrors{"kind": "pole kind musí předcházet souboru"})
				return
			}
			mf, err := s.media.Save(r.Context(), part, kind)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{
				"file": mf.File, "kind": mf.Kind, "bytes": mf.Bytes, "width": mf.Width, "height": mf.Height,
				"url": "/media/" + mf.File,
			})
			return
		}
	}
}

func (s *Server) importMedia(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Files []media.ImportRequest `json:"files"`
	}
	if r.ContentLength != 0 {
		if !decode(w, r, &body) {
			return
		}
	}
	res, err := s.media.Import(r.Context(), body.Files)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) deleteMedia(w http.ResponseWriter, r *http.Request) {
	if err := s.media.Delete(r.Context(), r.PathValue("file")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

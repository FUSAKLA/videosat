package api

import (
	"errors"
	"net/http"

	"katalog/internal/db"
	"katalog/internal/importer"
)

// SetImporter attaches the importer that fills the catalog from the wanted list (nil = the feature is off).
func (s *Server) SetImporter(svc *importer.Service) { s.importer = svc }

func (s *Server) importerOr404(w http.ResponseWriter) (*importer.Service, bool) {
	if s.importer == nil {
		writeErrorf(w, http.StatusNotFound, "not_found", "Import obsahu je vypnutý.")
		return nil, false
	}
	return s.importer, true
}

// wantedView returns the entry with the key as the list shows it.
func wantedView(svc *importer.Service, key string) (importer.WantedView, bool) {
	for _, v := range svc.List() {
		if v.Key == key {
			return v, true
		}
	}
	return importer.WantedView{}, false
}

func (s *Server) listWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	items := svc.List()
	if items == nil {
		items = []importer.WantedView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

// saveWanted writes an entry to the wanted list: POST adds (or replaces the entry with the same key), PUT replaces the entry
// {key} (and may rename it).
func (s *Server) saveWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in importer.Wanted
	if !decode(w, r, &in) {
		return
	}
	oldKey := r.PathValue("key") // empty for POST
	saved, err := svc.Wanted().Save(r.Context(), oldKey, in)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		writeErrorf(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	status := http.StatusCreated
	if oldKey != "" {
		status = http.StatusOK
	}
	v, _ := wantedView(svc, saved.Key())
	writeJSON(w, status, v)
}

func (s *Server) deleteWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	if err := svc.Wanted().Delete(r.Context(), r.PathValue("key")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// processWanted queues titles of the wanted list for the importer: the given keys (also finished ones, to complete what is
// missing) or, without keys, everything that is not finished.
func (s *Server) processWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in struct {
		Keys  []string `json:"keys"`
		Fresh bool     `json:"fresh"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"queued": svc.Process(in.Keys, in.Fresh)})
}

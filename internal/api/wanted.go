package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"katalog/internal/db"
	"katalog/internal/importer"
)

// SetImporter attaches the importer that fills the catalog with the titles queued for import (nil = the feature is off).
func (s *Server) SetImporter(svc *importer.Service) { s.importer = svc }

func (s *Server) importerOr404(w http.ResponseWriter) (*importer.Service, bool) {
	if s.importer == nil {
		writeErrorf(w, http.StatusNotFound, "not_found", "Import obsahu je vypnutý.")
		return nil, false
	}
	return s.importer, true
}

// wantedView returns the import with the key as the list shows it.
func wantedView(svc *importer.Service, key string) (importer.ImportView, bool) {
	for _, v := range svc.ImportViews() {
		if v.Key == key {
			return v, true
		}
	}
	return importer.ImportView{}, false
}

func (s *Server) listWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	items := svc.ImportViews()
	if items == nil {
		items = []importer.ImportView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

// mergeFound takes what was read from the page, and over it whatever the request sets by itself: a value the request leaves
// empty does not wipe what the page gave (the episode counts, the description), and the other names are added together.
func mergeFound(found, given importer.Wanted) importer.Wanted {
	out := found
	if given.Name != "" && given.Name != found.Name {
		out.Aka = unionNames(out.Aka, []string{found.Name}) // the name of the page is still a name to search for
		out.Name = given.Name
	}
	if given.Title != "" {
		out.Title = given.Title
	}
	out.Aka = unionNames(out.Aka, given.Aka)
	if given.Year != 0 {
		out.Year = given.Year
	}
	if len(given.Exclude) > 0 {
		out.Exclude = given.Exclude
	}
	if len(given.Tags) > 0 {
		out.Tags = given.Tags
	}
	if given.Collection != "" {
		out.Collection = given.Collection
	}
	if given.Lang != "" {
		out.Lang = given.Lang
	}
	if given.Desc != "" {
		out.Desc = given.Desc
	}
	if given.Age != 0 {
		out.Age = given.Age
	}
	out.Dub = out.Dub || given.Dub
	if given.Eps != "" {
		out.Eps = given.Eps
	}
	if given.MinMin != 0 {
		out.MinMin = given.MinMin
	}
	if given.Source != "" {
		out.Source = given.Source
	}
	return out
}

// unionNames is the names of a followed by the ones of b that a does not have yet (compared without the letter case).
func unionNames(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range append(append([]string{}, a...), b...) {
		if k := strings.ToLower(strings.TrimSpace(n)); k != "" && !seen[k] {
			seen[k] = true
			out = append(out, strings.TrimSpace(n))
		}
	}
	return out
}

// tmdbSearch finds films and series on TMDB by the typed text: the addresses in the result are what POST /wanted takes as
// `link`.
func (s *Server) tmdbSearch(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	items, err := svc.SearchTMDB(r.Context(), r.URL.Query().Get("q"))
	if errors.Is(err, importer.ErrNoTMDB) {
		writeErrorf(w, http.StatusConflict, "no_tmdb", "Chybí klíč k TMDB (KATALOG_TMDB_KEY).")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

// importerLog returns the importer log, the whole history kept in the file (newest last). ?level= is the lowest level (debug, info, warn, error),
// ?q= keeps the lines that contain the text (e.g. the name of a title), ?since= only newer lines (RFC 3339),
// ?limit= the newest n lines (default 200).
func (s *Server) importerLog(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	q := r.URL.Query()
	level := q.Get("level")
	switch level {
	case "", importer.LevelDebug, importer.LevelInfo, importer.LevelWarn, importer.LevelError:
	default:
		writeErrorf(w, http.StatusBadRequest, "validation_failed", "level musí být debug, info, warn nebo error.")
		return
	}
	limit := 200
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErrorf(w, http.StatusBadRequest, "validation_failed", "limit musí být kladné číslo.")
			return
		}
		limit = n
	}
	var since time.Time
	if v := q.Get("since"); v != "" {
		var err error
		if since, err = time.Parse(time.RFC3339, v); err != nil {
			writeErrorf(w, http.StatusBadRequest, "validation_failed", "since musí být čas ve formátu RFC 3339.")
			return
		}
	}
	items := svc.SearchLog(level, q.Get("q"), since, limit)
	writeJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

// saveWanted writes an entry to the wanted list: POST adds (or replaces the entry with the same key), PUT replaces the entry
// {key} (and may rename it).
func (s *Server) saveWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in struct {
		importer.Wanted
		// Link is the address of the title on TMDB: the name, kind, year and other names are read from there (what the
		// request gives besides it, e.g. tags or lang, is kept)
		Link string `json:"link"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Link != "" {
		found, err := svc.FromLink(r.Context(), in.Link)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, importer.ErrNoTMDB) {
				status = http.StatusConflict
			}
			writeErrorf(w, status, "validation_failed", err.Error())
			return
		}
		in.Wanted = mergeFound(found, in.Wanted)
	}
	oldKey := r.PathValue("key") // empty for POST
	if oldKey != "" {
		if _, ok := svc.WantedOf(oldKey); !ok {
			s.fail(w, r, db.ErrNotFound)
			return
		}
	}
	saved, err := svc.ReplaceImport(oldKey, in.Wanted)
	if err != nil {
		if errors.Is(err, importer.ErrBusy) {
			writeErrorf(w, http.StatusConflict, "in_use", "Titul se právě importuje, zkus to za chvíli.")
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
	if !svc.DismissImport(r.PathValue("key")) {
		s.fail(w, r, db.ErrNotFound) // there is none, or it is being imported right now
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// processWanted queues the imports that failed, need a look or are paused again: the given keys or, without keys, all of them.
// (fresh stays for the callers: a repeated attempt always searches without the cache.)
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
	writeJSON(w, http.StatusAccepted, map[string]int{"queued": svc.RetryImports(in.Keys)})
}

func (s *Server) rescanStatus(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	st := svc.RescanStatus()
	tasks := svc.Tasks()
	for _, t := range tasks {
		st.Running = st.Running || t.Status == "queued" || t.Status == "running"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"running": st.Running, "finished": st.Finished, "broken": st.Broken,
		"tasks": tasks, // waiting, running and failed (the successful ones are gone)
	})
}

func (s *Server) startRescan(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in struct {
		TitleIDs []int64 `json:"title_ids"`
		Links    *bool   `json:"links"`
		Images   bool    `json:"images"`
		Metadata bool    `json:"metadata"`
		Prehraj  bool    `json:"prehraj"` // look the titles up on prehraj.to and switch their links there
		Refresh  bool    `json:"refresh"` // the old form: links, images and metadata
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	o := importer.RescanOptions{TitleIDs: in.TitleIDs, Links: in.Links == nil || *in.Links || in.Refresh, Images: in.Images || in.Refresh, Metadata: in.Metadata || in.Refresh}
	if !o.Links && !o.Images && !o.Metadata && !in.Prehraj {
		writeErrorf(w, http.StatusBadRequest, "validation", "Vyber aspoň jednu akci.")
		return
	}
	var kinds []string
	for kind, on := range map[string]bool{importer.TaskLinks: o.Links, importer.TaskImages: o.Images, importer.TaskMetadata: o.Metadata, importer.TaskPrehraj: in.Prehraj} {
		if on {
			kinds = append(kinds, kind)
		}
	}
	n, err := svc.EnqueueTasks(r.Context(), kinds, o.TitleIDs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true, "queued": n})
}

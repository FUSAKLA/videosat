package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"videosat/internal/tasks"

	"videosat/internal/db"
	"videosat/internal/importer"
)

// SetImporter attaches the importer that fills the catalog with the titles queued for import (nil = the feature is off).
func (s *Server) SetImporter(svc *importer.Service) { s.importer = svc }

func (s *Server) importerOr404(w http.ResponseWriter) (*importer.Service, bool) {
	if s.importer == nil || !s.importer.Enabled() {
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
	items := []importer.ImportView{}
	statuses := r.URL.Query()["status"] // ?status=review&status=failed keeps only those
	for _, it := range svc.ImportViews() {
		if len(statuses) == 0 || slices.Contains(statuses, it.Status) {
			items = append(items, it)
		}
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
		writeErrorf(w, http.StatusConflict, "no_tmdb", "Chybí klíč k TMDB (VIDEOSAT_TMDB_KEY).")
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
// ?limit= the newest n lines (default 1000; 0 or "all" = every matching line). "total" is the number of matching lines, "truncated" tells
// that limit cut some off, "oldest" is the time of the oldest line the log still holds (older ones were rotated out or the server was restarted).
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
	limit := 1000
	if v := q.Get("limit"); v == "all" {
		limit = 0
	} else if v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErrorf(w, http.StatusBadRequest, "validation_failed", "limit musí být číslo (0 nebo all = všechny řádky).")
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
	items := svc.SearchLog(level, q.Get("q"), since, 0)
	total := len(items)
	if limit > 0 && total > limit {
		items = items[total-limit:]
	}
	var oldest *time.Time
	if first := svc.OldestLog(); !first.IsZero() {
		oldest = &first
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "returned": len(items), "truncated": len(items) < total, "oldest": oldest, "items": items})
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

// acceptWanted takes the given imports that need a look as fine: they leave the list and what they reported is not reported again.
func (s *Server) acceptWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in struct {
		Keys []string `json:"keys"`
	}
	if !decode(w, r, &in) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"accepted": svc.AcceptTasks(importIDs(in.Keys))})
}

// discardWanted gives the given imports up: they leave the list and the titles they made are deleted (a locked one stays).
func (s *Server) discardWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in struct {
		Keys []string `json:"keys"`
	}
	if !decode(w, r, &in) {
		return
	}
	res, err := svc.DiscardTasks(r.Context(), importIDs(in.Keys))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": res.Removed, "deleted": nonNil(res.Deleted), "kept": nonNil(res.Kept)})
}

// pickWanted is the owner's choice of a recording for an import (see importer.Service.PickRecording); the import runs again.
func (s *Server) pickWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in struct {
		URL     string `json:"url"`
		Episode string `json:"episode"`
		Reject  bool   `json:"reject"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.URL) == "" {
		writeErrorf(w, http.StatusBadRequest, "validation_failed", "Chybí adresa nahrávky (url).")
		return
	}
	err := svc.PickRecording(tasks.ID(importer.TaskImport, r.PathValue("key")), strings.TrimSpace(in.URL), in.Episode, in.Reject)
	switch {
	case errors.Is(err, importer.ErrBusy):
		writeErrorf(w, http.StatusConflict, "in_use", "Titul se právě importuje, zkus to za chvíli.")
	case errors.Is(err, importer.ErrBadEpisode):
		writeErrorf(w, http.StatusBadRequest, "validation_failed", "Díl zadej jako 1x05.")
	case err != nil && strings.Contains(err.Error(), "no such import"):
		s.fail(w, r, db.ErrNotFound)
	case err != nil:
		writeErrorf(w, http.StatusBadRequest, "validation_failed", err.Error())
	default:
		writeJSON(w, http.StatusAccepted, map[string]bool{"queued": true})
	}
}

func importIDs(keys []string) []string {
	ids := make([]string, len(keys))
	for i, k := range keys {
		ids[i] = tasks.ID(importer.TaskImport, k)
	}
	return ids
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
		Update   bool    `json:"update"`   // complete the metadata and the images
		Images   bool    `json:"images"`   // the old form of update
		Metadata bool    `json:"metadata"` // the old form of update
		Sources  bool    `json:"sources"`  // search the recordings of the grey episodes (known by name only); without title_ids for all titles that have some
		Reimport bool    `json:"reimport"` // search the titles again and replace their recordings (needs title_ids)
		Prehraj  bool    `json:"prehraj"`  // the old name of reimport
		Refresh  bool    `json:"refresh"`  // the old form: links and update
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	update := in.Update || in.Images || in.Metadata || in.Refresh
	reimport := in.Reimport || in.Prehraj
	links := in.Links == nil && !update && !reimport || in.Links != nil && *in.Links || in.Refresh
	if in.Sources && !update && !reimport && in.Links == nil {
		links = false
	}
	if !links && !update && !reimport && !in.Sources {
		writeErrorf(w, http.StatusBadRequest, "validation", "Vyber aspoň jednu akci.")
		return
	}
	if reimport && len(in.TitleIDs) == 0 {
		writeErrorf(w, http.StatusBadRequest, "validation", "Reimport potřebuje vybrané tituly (title_ids).")
		return
	}
	var kinds []string
	for kind, on := range map[string]bool{importer.TaskLinks: links, importer.TaskUpdate: update, importer.TaskReimport: reimport, importer.TaskSources: in.Sources} {
		if on {
			kinds = append(kinds, kind)
		}
	}
	o := importer.RescanOptions{TitleIDs: in.TitleIDs}
	n, err := svc.EnqueueTasks(r.Context(), kinds, o.TitleIDs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true, "queued": n})
}

// undoReimport puts the title back as it was before its last reimport.
func (s *Server) undoReimport(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	id, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	if err := svc.UndoReimport(r.Context(), id); err != nil {
		if errors.Is(err, importer.ErrNoSnapshot) {
			writeErrorf(w, http.StatusConflict, "no_snapshot", "Titul nemá reimport, který by šlo vrátit.")
			return
		}
		s.fail(w, r, err)
		return
	}
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// dropKeptWanted deletes the episodes the given reimports did not find again; the reimports leave the list.
func (s *Server) dropKeptWanted(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.importerOr404(w)
	if !ok {
		return
	}
	var in struct {
		Keys []string `json:"keys"`
	}
	if !decode(w, r, &in) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"handled": svc.DropKeptTasks(r.Context(), importIDs(in.Keys))})
}

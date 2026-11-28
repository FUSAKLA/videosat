package api

import (
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"

	"videosat/internal/catalog"
	"videosat/internal/db"
	"videosat/internal/model"
)

const maxList = 2000

var sorts = map[string]bool{"": true, "name": true, "-created": true, "-year": true, "-csfd": true}

func parseQuery(r *http.Request) (catalog.Query, model.FieldErrors) {
	v := r.URL.Query()
	fe := model.FieldErrors{}
	q := catalog.Query{Type: v.Get("type"), Lang: v.Get("lang"), Dur: v.Get("dur"), Q: v.Get("q"), Sort: v.Get("sort")}
	for _, t := range v["tag"] {
		if n := model.NormalizeTag(t); n != "" {
			q.Tags = append(q.Tags, n)
		}
	}
	switch q.Type {
	case "", model.TypeFilm, model.TypeSeries, model.TypeVideo:
	default:
		fe["type"] = "musí být film, series nebo video"
	}
	if _, ok := model.ParseBand(q.Dur); q.Dur != "" && !ok {
		fe["dur"] = "musí být short nebo long"
	}
	if !sorts[q.Sort] {
		fe["sort"] = "musí být name, -created, -year nebo -csfd"
	}
	return q, fe
}

func intParam(r *http.Request, name string, def int, fe model.FieldErrors) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		fe[name] = "musí být nezáporné celé číslo"
		return def
	}
	return n
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) listTitles(w http.ResponseWriter, r *http.Request) {
	q, fe := parseQuery(r)
	limit := intParam(r, "limit", maxList, fe)
	offset := intParam(r, "offset", 0, fe)
	if len(fe) > 0 {
		s.fail(w, r, fe)
		return
	}
	items := s.cat.Snapshot().List(q)
	total := len(items)
	if offset > total {
		offset = total
	}
	items = items[offset:]
	if limit > maxList {
		limit = maxList
	}
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]titleSummary, len(items))
	for i, it := range items {
		out[i] = summaryOf(it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": out})
}

// randomEpisode redirects to a random episode of a series (optionally within a duration band).
func (s *Server) randomEpisode(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	it := s.cat.Snapshot().Get(id)
	if !ok || it == nil || it.Type != model.TypeSeries {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	dur := r.URL.Query().Get("dur")
	var band uint8
	if dur != "" {
		var valid bool
		if band, valid = model.ParseBand(dur); !valid {
			s.fail(w, r, model.FieldErrors{"dur": "musí být short nebo long"})
			return
		}
	}
	var eps []model.Episode
	for _, se := range it.Seasons {
		for _, e := range se.Episodes {
			if !e.Missing() && (dur == "" || model.BandOf(e.RuntimeMin)&band != 0) {
				eps = append(eps, e)
			}
		}
	}
	if len(eps) == 0 {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ep := eps[rand.IntN(len(eps))]
	if err := s.store.MarkPlayed(r.Context(), ep.ID); err != nil {
		s.log.Warn("mark played", "episode", ep.ID, "error", err) // playing matters more than the mark
	} else if err := s.Reload(r.Context()); err != nil {
		s.log.Warn("reload after play", "error", err)
	}
	http.Redirect(w, r, ep.URL, http.StatusFound)
}

// suggest is the autocomplete: titles and episodes by the beginning or a part of the name.
func (s *Server) suggest(w http.ResponseWriter, r *http.Request) {
	fe := model.FieldErrors{}
	limit := intParam(r, "limit", 8, fe)
	if len(fe) > 0 || limit < 1 || limit > 20 {
		s.fail(w, r, model.FieldErrors{"limit": "musí být 1–20"})
		return
	}
	type item struct {
		Kind      string  `json:"kind"`
		ID        int64   `json:"id"`
		Title     string  `json:"title"`
		Subtitle  string  `json:"subtitle"`
		PosterURL *string `json:"poster_url"`
		URL       *string `json:"url"`
	}
	items := []item{}
	watch, err := s.store.WatchProgress(r.Context())
	if err != nil {
		s.log.Warn("watch progress", "error", err) // the order then ignores what is being watched
	}
	for _, sg := range s.cat.Snapshot().Suggest(r.URL.Query().Get("q"), limit, watch) {
		items = append(items, item{Kind: sg.Kind, ID: sg.ID, Title: sg.Title, Subtitle: sg.Subtitle, PosterURL: mediaURL(sg.Poster), URL: sg.URL})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// searchHistory returns the latest successful searches (shared by the household), newest first.
func (s *Server) searchHistory(w http.ResponseWriter, r *http.Request) {
	fe := model.FieldErrors{}
	limit := intParam(r, "limit", 8, fe)
	if len(fe) > 0 || limit < 1 || limit > 50 {
		s.fail(w, r, model.FieldErrors{"limit": "musí být 1–50"})
		return
	}
	items, err := s.store.RecentSearches(r.Context(), limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// clearSearchHistory removes one query (?q=) or, with all=1, the whole history. Open like the history itself (the household
// shares it, as it shares the pins); a browser page of another origin cannot send it, because it needs the X-Videosat header.
func (s *Server) clearSearchHistory(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Videosat") != "1" {
		writeErrorf(w, http.StatusBadRequest, "bad_request", "Chybí hlavička X-Videosat: 1.")
		return
	}
	var err error
	switch q := r.URL.Query(); {
	case q.Get("all") == "1":
		err = s.store.ClearSearches(r.Context())
	case strings.TrimSpace(q.Get("q")) != "":
		err = s.store.DeleteSearch(r.Context(), q.Get("q"))
	default:
		s.fail(w, r, model.FieldErrors{"q": "zadej dotaz nebo all=1"})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) filters(w http.ResponseWriter, r *http.Request) {
	q, fe := parseQuery(r)
	if len(fe) > 0 {
		s.fail(w, r, fe)
		return
	}
	writeJSON(w, http.StatusOK, s.cat.Snapshot().Facets(q))
}

func (s *Server) getTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	it := s.cat.Snapshot().Get(id)
	if !ok || it == nil {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	d := detailOf(it)
	if dur := r.URL.Query().Get("dur"); dur != "" {
		band, valid := model.ParseBand(dur)
		if !valid {
			s.fail(w, r, model.FieldErrors{"dur": "musí být short nebo long"})
			return
		}
		d.Seasons = filterEpisodes(d.Seasons, band)
	}
	writeJSON(w, http.StatusOK, d)
}

// filterEpisodes keeps only the episodes in the duration band (episodes without a runtime drop out).
func filterEpisodes(seasons []seasonDTO, band uint8) []seasonDTO {
	out := make([]seasonDTO, len(seasons))
	for i, se := range seasons {
		out[i] = se
		out[i].Episodes = []episodeDTO{}
		for _, e := range se.Episodes {
			if model.BandOf(e.RuntimeMin)&band != 0 {
				out[i].Episodes = append(out[i].Episodes, e)
			}
		}
	}
	return out
}

// respondTitle refreshes the snapshot after a write and responds with the title detail.
func (s *Server) respondTitle(w http.ResponseWriter, r *http.Request, status int, id int64) {
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	it := s.cat.Snapshot().Get(id)
	if it == nil {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	writeJSON(w, status, detailOf(it))
}

func (s *Server) createTitle(w http.ResponseWriter, r *http.Request) {
	var in model.TitleInput
	if !decode(w, r, &in) {
		return
	}
	id, err := s.store.CreateTitle(r.Context(), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondTitle(w, r, http.StatusCreated, id)
}

func (s *Server) patchTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	cur, err := s.store.GetTitle(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in := cur.Input()
	if !decode(w, r, &in) {
		return
	}
	if err := s.store.UpdateTitle(r.Context(), id, in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondTitle(w, r, http.StatusOK, id)
}

// deleteThenReload is the common body of the delete handlers.
func (s *Server) deleteThenReload(w http.ResponseWriter, r *http.Request, del func(int64) error) {
	id, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	if err := del(id); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteTitle(w http.ResponseWriter, r *http.Request) {
	s.deleteThenReload(w, r, func(id int64) error { return s.store.DeleteTitle(r.Context(), id) })
}

func (s *Server) addSeason(w http.ResponseWriter, r *http.Request) {
	titleID, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	var in model.SeasonInput
	if !decode(w, r, &in) {
		return
	}
	sid, err := s.store.AddSeason(r.Context(), titleID, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondSeason(w, r, http.StatusCreated, titleID, sid)
}

func (s *Server) respondSeason(w http.ResponseWriter, r *http.Request, status int, titleID, seasonID int64) {
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	if it := s.cat.Snapshot().Get(titleID); it != nil {
		for _, se := range it.Seasons {
			if se.ID == seasonID {
				writeJSON(w, status, seasonOf(se))
				return
			}
		}
	}
	s.fail(w, r, db.ErrNotFound)
}

func (s *Server) patchSeason(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	cur, titleID, err := s.store.GetSeason(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in := cur.Input()
	if !decode(w, r, &in) {
		return
	}
	if err := s.store.UpdateSeason(r.Context(), id, in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondSeason(w, r, http.StatusOK, titleID, id)
}

func (s *Server) deleteSeason(w http.ResponseWriter, r *http.Request) {
	s.deleteThenReload(w, r, func(id int64) error { return s.store.DeleteSeason(r.Context(), id) })
}

func (s *Server) addEpisodes(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	var body struct {
		Episodes []model.EpisodeInput `json:"episodes"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Episodes) == 0 {
		s.fail(w, r, model.FieldErrors{"episodes": "musí obsahovat aspoň jednu epizodu"})
		return
	}
	q := r.URL.Query()
	dryRun := q.Get("dry_run") == "true"
	res, err := s.store.AddEpisodes(r.Context(), id, body.Episodes, q.Get("skip_duplicates") == "true", dryRun)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if dryRun {
		writeJSON(w, http.StatusOK, map[string]any{"created": res.Created, "conflicts": res.Conflicts, "errors": res.Errors})
		return
	}
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	created := make([]episodeDTO, len(res.Created))
	for i, e := range res.Created {
		created[i] = episodeOf(e)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"created": created, "skipped": res.Skipped})
}

func (s *Server) patchEpisode(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	cur, err := s.store.GetEpisode(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in := cur.Input()
	if !decode(w, r, &in) {
		return
	}
	if err := s.store.UpdateEpisode(r.Context(), id, in); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	upd, err := s.store.GetEpisode(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, episodeOf(*upd))
}

func (s *Server) deleteEpisode(w http.ResponseWriter, r *http.Request) {
	s.deleteThenReload(w, r, func(id int64) error { return s.store.DeleteEpisode(r.Context(), id) })
}

func (s *Server) listTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.store.ListTags(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tags})
}

func (s *Server) renameTag(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		s.fail(w, r, db.ErrNotFound)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.store.RenameTag(r.Context(), id, body.Name); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteTag(w http.ResponseWriter, r *http.Request) {
	s.deleteThenReload(w, r, func(id int64) error { return s.store.DeleteTag(r.Context(), id) })
}

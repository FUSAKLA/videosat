package importer

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
	"videosat/internal/tasks"
)

// wantFor describes an existing title as a search on prehraj.to.
func wantFor(t model.Title) prehraj.Want {
	w := prehraj.Want{Name: t.Name, Title: t.Name, Kind: "film", Dub: t.IsDubbed}
	if t.Type == model.TypeSeries {
		w.Kind = "series"
	}
	if t.Year != nil {
		w.Year = *t.Year
	}
	if hasText(t.OriginalName) {
		w.Aka = []string{*t.OriginalName}
	}
	if hasText(t.AudioLang) {
		w.Lang = *t.AudioLang
	}
	if w.Kind == "film" && t.RuntimeMin != nil { // a short film must not be rejected by the default minimum of a feature
		w.MinMin = max(5, *t.RuntimeMin*7/10)
		w.RunMin = *t.RuntimeMin // the length in the catalog is the true one: a recording much longer is another film
	}
	return w
}

// ReimportOf is the import that searches a title of the catalog again and puts what it finds into it (a reimport): the description the
// title was imported with, or one made from the title when it has none.
func (s *Service) ReimportOf(ctx context.Context, t model.Title) Wanted {
	var w Wanted
	if st, ok := s.p.sink.(SpecStore); ok {
		if spec, err := st.ImportSpec(ctx, t.ID); err == nil && spec != "" {
			_ = json.Unmarshal([]byte(spec), &w)
		}
	}
	if w.Name == "" {
		w = Wanted{Want: wantFor(t)}
		if hasText(t.CsfdURL) {
			w.Link = *t.CsfdURL
		}
		if t.TmdbID != nil {
			w.TMDB = *t.TmdbID
		}
	}
	w.Title = t.Name // the title keeps its name, and the queue shows it
	w.Replace, w.TitleID, w.Source = true, t.ID, ""
	w.normalize()
	return w
}

// ErrLocked means the title is locked against the import, so it cannot be reimported.
var ErrLocked = errors.New("the title is locked against the import")

// EnqueueReimport queues the reimport of the given titles; locked titles and titles whose import is waiting or running are left out.
// It returns how many were queued.
func (s *Service) EnqueueReimport(ctx context.Context, ids []int64) (int, error) {
	n := 0
	for _, id := range ids {
		t, err := s.p.sink.Get(ctx, id)
		if err != nil {
			return n, err
		}
		if t.Locked {
			continue
		}
		w := s.ReimportOf(ctx, t)
		if err := w.validate(); err != nil {
			return n, err
		}
		if s.tasks.EnqueueWith(TaskImport, w.Key(), w.DisplayName(), w) {
			s.tasks.SetTitle(tasks.ID(TaskImport, w.Key()), id, false)
			n++
		}
	}
	return n, nil
}

// PickRecording is the owner's choice in the review of an import: url becomes the recording of the film, or of the episode code ("1x05")
// of a series; with reject the recording is refused instead and never chosen again. The import then runs again. When it completed a
// title that was in the catalog before, it runs as a reimport of that title (only a reimport changes a link that is there).
func (s *Service) PickRecording(taskID, url, episode string, reject bool) error {
	t, ok := s.tasks.Get(taskID)
	if !ok || t.Kind != TaskImport {
		return errors.New("no such import")
	}
	if t.Status == tasks.Running {
		return ErrBusy
	}
	var w Wanted
	if err := json.Unmarshal(t.Payload, &w); err != nil {
		return err
	}
	switch {
	case reject:
		if !containsString(w.Reject, url) {
			w.Reject = append(w.Reject, url)
		}
		if w.Recording == url {
			w.Recording = ""
		}
		for code, u := range w.Picks {
			if u == url {
				delete(w.Picks, code)
			}
		}
	case episode != "":
		if w.Kind != "series" {
			return errors.New("an episode can be chosen only for a series")
		}
		code, ok := normalizeCode(episode)
		if !ok {
			return ErrBadEpisode
		}
		if w.Picks == nil {
			w.Picks = map[string]string{}
		}
		w.Picks[code] = url
		w.Reject = removeString(w.Reject, url)
	default:
		if w.Kind != "film" {
			return errors.New("a series needs the episode the recording is for")
		}
		w.Recording = url
		w.Reject = removeString(w.Reject, url)
	}
	if t.TitleID != 0 && !t.Created {
		w.Replace, w.TitleID = true, t.TitleID
	}
	if !s.tasks.UpdatePayload(taskID, w) {
		return ErrBusy
	}
	s.tasks.Retry([]string{taskID})
	return nil
}

// ErrBadEpisode means the episode of a choice is not a code like "1x05".
var ErrBadEpisode = errors.New("the episode must be given as 1x05")

// normalizeCode reads "1x5", "1x05" or "S01E05" and writes it as the notes do ("1x05").
func normalizeCode(c string) (string, bool) {
	m := reCode.FindStringSubmatch(c)
	if m == nil {
		if m2 := reSxE.FindStringSubmatch(c); m2 != nil {
			m = m2
		} else {
			return "", false
		}
	}
	se, _ := strconv.Atoi(m[1])
	ep, _ := strconv.Atoi(m[2])
	if se < 1 || ep < 1 {
		return "", false
	}
	return code(se, ep), true
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func removeString(list []string, s string) []string {
	var out []string
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

// hasGrey tells whether the title has an episode that is known by its name only.
func hasGrey(t model.Title) bool {
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			if e.Missing() {
				return true
			}
		}
	}
	return false
}

// EnqueueFillMissing queues a search for the recordings of the grey episodes (known by name, no source yet) of the given titles, or of all
// titles that have some when ids is empty. It is an import that completes the title: it adds recordings to the grey episodes and nothing
// else is replaced. Locked titles and titles whose import is waiting or running are left out. It returns how many were queued.
func (s *Service) EnqueueFillMissing(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		all, err := s.p.sink.Catalog(ctx)
		if err != nil {
			return 0, err
		}
		for _, t := range all {
			if t.Type == model.TypeSeries && hasGrey(t) {
				ids = append(ids, t.ID)
			}
		}
	}
	n := 0
	for _, id := range ids {
		t, err := s.p.sink.Get(ctx, id)
		if err != nil {
			return n, err
		}
		if t.Locked || t.Type != model.TypeSeries || !hasGrey(t) {
			continue
		}
		w := s.ReimportOf(ctx, t)
		w.Replace = false // a title is completed, nothing is replaced
		if err := w.validate(); err != nil {
			return n, err
		}
		if s.tasks.EnqueueWith(TaskImport, w.Key(), w.DisplayName(), w) {
			s.tasks.SetTitle(tasks.ID(TaskImport, w.Key()), id, false)
			n++
		}
	}
	return n, nil
}

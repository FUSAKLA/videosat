package importer

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"katalog/internal/db"
	"katalog/internal/importer/prehraj"
	"katalog/internal/model"
	"katalog/internal/tasks"
)

// TaskPrehraj looks a title up on prehraj.to and switches its link there: the catalog plays and stores what comes from
// prehraj.to itself, a link to DAFilms only leads away.
const TaskPrehraj = "prehraj"

// LinkStore is implemented by a sink that can change the link of a title or of an episode (StoreSink does).
type LinkStore interface {
	// SetTitleURL changes the link of a film; runtime (minutes) is stored only when the film has none, 0 leaves it.
	SetTitleURL(ctx context.Context, id int64, url string, runtime int) error
	SetEpisodeURL(ctx context.Context, titleID, episodeID int64, url string) error
}

// linkItem is a link of a title that points to DAFilms: the film itself (episodeID 0) or an episode.
type linkItem struct {
	episodeID      int64
	season, number int
}

func (it linkItem) where() string {
	if it.episodeID == 0 {
		return "film"
	}
	return fmt.Sprintf("%dx%02d", it.season, it.number)
}

// dafilmsLinks lists what of the title still links to DAFilms.
func dafilmsLinks(t model.Title) []linkItem {
	var out []linkItem
	if t.URL != nil && model.SourceOf(*t.URL) == "dafilms" {
		out = append(out, linkItem{})
	}
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			if model.SourceOf(e.URL) == "dafilms" {
				out = append(out, linkItem{episodeID: e.ID, season: se.Number, number: e.Number})
			}
		}
	}
	return out
}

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
	}
	return w
}

// duplicateOf says which title already has a link that was refused as a duplicate ("" when the error is another one).
func duplicateOf(err error) string {
	var dup *db.DuplicateError
	if errors.As(err, &dup) {
		return dup.Existing.Name
	}
	return ""
}

// findOnPrehraj is the handler of TaskPrehraj. Nothing is switched when the match is unsure: that goes to the list with the
// candidate to be decided by a person. A title that has no link to DAFilms is done at once.
func (s *Service) findOnPrehraj(ctx context.Context, id int64) tasks.Result {
	store, ok := s.p.sink.(LinkStore)
	if !ok {
		return tasks.Result{Err: errors.New("this catalog cannot change links")}
	}
	t, err := s.p.sink.Get(ctx, id)
	if err != nil {
		return tasks.Result{Err: err}
	}
	items := dafilmsLinks(t)
	if len(items) == 0 {
		return tasks.Result{}
	}
	var res tasks.Result
	if t.Type == model.TypeSeries {
		res = s.switchSeries(ctx, store, t, items)
	} else {
		res = s.switchFilm(ctx, store, t)
	}
	if res.Err == nil && res.Review == "" {
		s.log.Infof("prehraj.to: %q now links to prehraj.to", t.Name)
	}
	s.p.catalog.Refresh(ctx)
	return res
}

func (s *Service) switchFilm(ctx context.Context, store LinkStore, t model.Title) tasks.Result {
	f, err := s.findFilm(wantFor(t))
	if err != nil {
		if strings.Contains(err.Error(), "nothing suitable") {
			return tasks.Result{Review: "not found on prehraj.to"}
		}
		return tasks.Result{Err: err}
	}
	if m := f.Title.Meta; m != nil && len(m.Review) > 0 {
		return tasks.Result{Review: strings.Join(m.Review, "; ") + " (candidate: " + f.Title.URL + ")"}
	}
	runtime := 0
	if t.RuntimeMin == nil && f.Title.RuntimeMin != nil {
		runtime = *f.Title.RuntimeMin
	}
	if err := store.SetTitleURL(ctx, t.ID, f.Title.URL, runtime); err != nil {
		if name := duplicateOf(err); name != "" {
			return tasks.Result{Review: fmt.Sprintf("the recording %s is already the link of %q", f.Title.URL, name)}
		}
		return tasks.Result{Err: err}
	}
	return tasks.Result{}
}

// switchSeries switches the episodes that link to DAFilms and that prehraj.to has under the same season and number. The match
// must be sure (every season complete); the episodes that stay on DAFilms are listed.
func (s *Service) switchSeries(ctx context.Context, store LinkStore, t model.Title, items []linkItem) tasks.Result {
	f, err := s.findSeries(wantFor(t))
	if err != nil {
		if strings.Contains(err.Error(), "nothing suitable") || strings.Contains(err.Error(), "no recordings") {
			return tasks.Result{Review: "not found on prehraj.to"}
		}
		return tasks.Result{Err: err}
	}
	if m := f.Title.Meta; m == nil || m.Confidence != "high" || len(m.Review) > 0 {
		why := "the episodes on prehraj.to do not add up to a whole series"
		if m != nil && len(m.Review) > 0 {
			why = strings.Join(m.Review, "; ")
		}
		return tasks.Result{Review: "unsure match, nothing was switched: " + why}
	}
	urls := map[[2]int]string{}
	for _, se := range f.Title.Seasons {
		for _, e := range se.Episodes {
			urls[[2]int{se.Number, e.Number}] = e.URL
		}
	}
	var stay, clash []string
	for _, it := range items {
		u := urls[[2]int{it.season, it.number}]
		if u == "" {
			stay = append(stay, it.where())
			continue
		}
		if err := store.SetEpisodeURL(ctx, t.ID, it.episodeID, u); err != nil {
			if name := duplicateOf(err); name != "" {
				clash = append(clash, fmt.Sprintf("%s (already the link of %q)", it.where(), name))
				continue
			}
			return tasks.Result{Err: fmt.Errorf("episode %s: %w", it.where(), err)}
		}
	}
	var notes []string
	if len(stay) > 0 {
		notes = append(notes, "not on prehraj.to, still on DAFilms: "+strings.Join(stay, ", "))
	}
	if len(clash) > 0 {
		notes = append(notes, "not switched: "+strings.Join(clash, ", "))
	}
	return tasks.Result{Review: strings.Join(notes, "; ")}
}

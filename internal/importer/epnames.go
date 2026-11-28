package importer

import (
	"context"
	"errors"
	"strings"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

// EpisodeNamer is implemented by a sink that can rename an episode of the catalog.
type EpisodeNamer interface {
	SetEpisodeName(ctx context.Context, episodeID int64, name string) error
}

// A TMDB name is taken only when the length of the episode in the catalog is within this range of the length TMDB gives:
// the numbering of a series on TMDB may differ from the one of the recordings, and the length tells the two apart.
const (
	minLengthShare = 0.4
	maxLengthShare = 2.5
)

// episodeNeedsName tells whether the name of an episode is only made up from its number, is a leftover of a file name, or
// is the same as the names of many other episodes (an uploader, a language) - and so should be replaced by a real one.
func episodeNeedsName(name *string, shared map[string]int) bool {
	if name == nil || fallbackName(*name) {
		return true
	}
	return prehraj.LooksLikeFileName(*name) || shared[strings.ToLower(*name)] >= 3
}

type nameCandidate struct {
	id                 int64
	current, clean     string // a real name with junk words before it ("06 1988 FHD Sebevědomí a Mindrák") and the name without them
	english            bool   // the real name is the English name of the episode on TMDB, and the title is Czech: a Czech name replaces it
	season, number     int    // where the episode is on the sites: from the code in its link or name, else as it is in the catalog
	runtime            int
	catalogS, catalogN int
}

// fillEpisodeNames gives the episodes of the series in scope that lack a real name the name from ČSFD (the page of the title
// is linked) or TMDB (the title has its id, or is found by its name). Real names are never replaced. It returns how many
// episodes were renamed.
func (s *Service) fillEpisodeNames(ctx context.Context, scope []model.Title) int {
	namer, ok := s.p.sink.(EpisodeNamer)
	if !ok {
		return 0
	}
	total := 0
	for _, t := range scope {
		if ctx.Err() != nil {
			break
		}
		if t.Type != model.TypeSeries || t.Locked { // the lock keeps the episodes the owner put together, their names too
			continue
		}
		total += s.fillNamesOf(ctx, namer, t)
	}
	if total > 0 {
		s.log.Infof("episode names: %d filled in", total)
		s.p.catalog.Refresh(ctx)
	}
	return total
}

func (s *Service) fillNamesOf(ctx context.Context, namer EpisodeNamer, t model.Title) int {
	full, err := s.p.sink.Get(ctx, t.ID)
	if err != nil {
		s.log.Warnf("episode names of %q: %v", t.Name, err)
		return 0
	}
	shared := map[string]int{}
	for _, se := range full.Seasons {
		for _, e := range se.Episodes {
			if e.Name != nil {
				shared[strings.ToLower(*e.Name)]++
			}
		}
	}
	var need, named []nameCandidate // named: the episodes with a real name, which may be the English one
	for _, se := range full.Seasons {
		for _, e := range se.Episodes {
			c := nameCandidate{id: e.ID, season: se.Number, number: e.Number, catalogS: se.Number, catalogN: e.Number}
			if e.RuntimeMin != nil {
				c.runtime = *e.RuntimeMin
			}
			if sn, en, ok := prehraj.EpisodeCode(e.URL); ok {
				c.season, c.number = sn, en
			}
			if !episodeNeedsName(e.Name, shared) {
				c.current, c.clean = *e.Name, prehraj.StripJunk(*e.Name)
				if c.clean == c.current {
					named = append(named, c)
					continue
				}
			}
			need = append(need, c)
		}
	}
	if czechTitle(full) {
		named = append(named, need...)
		need = s.markEnglish(ctx, full, named, need)
	}
	if len(need) == 0 {
		return 0
	}
	names := map[int]string{} // episode id -> the name
	s.namesFromCSFD(ctx, full, need, names)
	s.namesFromTMDB(ctx, full, need, names)
	renamed := 0
	for _, c := range need {
		name := names[int(c.id)]
		switch {
		case c.english && name != "" && prehraj.Fold(name) != prehraj.Fold(c.clean):
			// the English name told the number is right: the Czech name of the episode replaces it
		case c.clean != "" && (name == "" || c.english || !strings.Contains(prehraj.Fold(c.current), prehraj.Fold(name))):
			name = c.clean // the name of a database is taken only when the episode has it already: the numbering may differ
		}
		if name == c.current {
			continue
		}
		if name == "" {
			continue
		}
		if err := namer.SetEpisodeName(ctx, c.id, name); err != nil {
			s.log.Warnf("episode name of %q %dx%d: %v", t.Name, c.catalogS, c.catalogN, err)
			continue
		}
		renamed++
	}
	if renamed > 0 {
		s.log.Infof("episode names of %q: %d of %d filled in", t.Name, renamed, len(need))
	}
	return renamed
}

// czechTitle tells whether the audio of the title is Czech (or not given, which is Czech in this catalog).
func czechTitle(t model.Title) bool {
	return t.AudioLang == nil || *t.AudioLang == "" || *t.AudioLang == "cs"
}

// markEnglish finds among the episodes with a real name the ones named by the English name TMDB gives their episode ("Timeslides" of
// Červený trpaslík 3x05) and adds them to need, marked, so a Czech name replaces it. The match of the name also tells that the number
// of the episode is the one of TMDB. Nothing is marked without TMDB.
func (s *Service) markEnglish(ctx context.Context, t model.Title, named, need []nameCandidate) []nameCandidate {
	client := s.p.tmdb.Load()
	if client == nil || len(named) == 0 {
		return need
	}
	id := s.tmdbIDOf(ctx, client, t)
	if id == 0 {
		return need
	}
	inNeed := map[int64]int{}
	for i, c := range need {
		inNeed[c.id] = i
	}
	bySeason := map[int]map[int]tmdb.EpisodeInfo{}
	for _, c := range named {
		eps, done := bySeason[c.season]
		if !done {
			eps, _ = client.SeasonEpisodesEnglish(ctx, id, c.season)
			bySeason[c.season] = eps
		}
		en, ok := eps[c.number]
		if !ok || prehraj.Fold(en.Name) != prehraj.Fold(c.clean) {
			continue
		}
		c.english = true
		if i, ok := inNeed[c.id]; ok {
			need[i].english = true
		} else {
			need = append(need, c)
		}
	}
	return need
}

// tmdbIDOf is the id of the series on TMDB: the one the title has, or the one its names find (0 when none or more).
func (s *Service) tmdbIDOf(ctx context.Context, client *tmdb.Client, t model.Title) int {
	if t.TmdbID != nil {
		return *t.TmdbID
	}
	year := 0
	if t.Year != nil {
		year = *t.Year
	}
	found, err := client.MatchID(ctx, tmdb.Query{Series: true, Names: searchNamesOf(t), Year: year}) // not Find: a series without a description is fine here
	if err != nil {
		if !errors.Is(err, tmdb.ErrNoMatch) && !errors.Is(err, tmdb.ErrAmbiguous) {
			s.log.Warnf("episode names of %q on TMDB: %v", t.Name, err)
		}
		return 0
	}
	return found
}

// namesFromCSFD reads the pages of the seasons on ČSFD for the title that is linked to it.
func (s *Service) namesFromCSFD(ctx context.Context, t model.Title, need []nameCandidate, names map[int]string) {
	if t.CsfdURL == nil || !csfdLink(*t.CsfdURL) || s.p.csfd == nil {
		return
	}
	show, err := s.p.csfd.Title(ctx, *t.CsfdURL)
	if err != nil {
		s.log.Warnf("episode names of %q on ČSFD: %v", t.Name, err)
		return
	}
	if len(show.Seasons) == 0 { // one season: the page lists the episodes itself
		byNum := map[int]string{}
		for _, e := range show.Episodes {
			byNum[e.Number] = e.Name
		}
		for _, c := range need {
			if c.season == 1 && byNum[c.number] != "" {
				names[int(c.id)] = byNum[c.number]
			}
		}
		return
	}
	byNumber := map[int]map[int]string{} // season -> episode names by number (each page is read once)
	for _, c := range need {
		if _, done := byNumber[c.season]; !done {
			byNumber[c.season] = nil
			for _, se := range show.Seasons {
				if se.Number != c.season {
					continue
				}
				eps, err := s.p.csfd.Season(ctx, se.URL)
				if err != nil {
					s.log.Warnf("season %d of %q on ČSFD: %v", se.Number, t.Name, err)
					break
				}
				byNumber[c.season] = map[int]string{}
				for _, e := range eps {
					byNumber[c.season][e.Number] = e.Name
				}
			}
		}
		if name := byNumber[c.season][c.number]; name != "" {
			names[int(c.id)] = name
		}
	}
}

// namesFromTMDB fills the names that are still missing from TMDB (only where the length agrees).
func (s *Service) namesFromTMDB(ctx context.Context, t model.Title, need []nameCandidate, names map[int]string) {
	client := s.p.tmdb.Load()
	if client == nil {
		return
	}
	id := s.tmdbIDOf(ctx, client, t)
	if id == 0 {
		return
	}
	bySeason := map[int]map[int]tmdb.EpisodeInfo{}
	season := func(n int) map[int]tmdb.EpisodeInfo {
		if _, done := bySeason[n]; !done {
			eps, err := client.SeasonEpisodes(ctx, id, n)
			if err != nil {
				eps = nil
			}
			bySeason[n] = eps
		}
		return bySeason[n]
	}
	var counts map[int]int // the episodes of the seasons on TMDB, read when the recordings are numbered through the seasons
	absolute := func(n int) (tmdb.EpisodeInfo, bool) {
		if counts == nil {
			counts, _ = client.Seasons(ctx, id)
		}
		for sn := 1; sn <= len(counts); sn++ {
			if n <= counts[sn] {
				info, ok := season(sn)[n]
				return info, ok
			}
			n -= counts[sn]
		}
		return tmdb.EpisodeInfo{}, false
	}
	for _, c := range need {
		if names[int(c.id)] != "" {
			continue
		}
		info, ok := season(c.season)[c.number]
		if !ok && c.season == 1 { // the recordings of all seasons may be numbered through: the 14th is the 1st of the second
			info, ok = absolute(c.number)
		}
		if !ok {
			continue
		}
		if info.Runtime > 0 && c.runtime > 0 {
			if r := float64(c.runtime) / float64(info.Runtime); r < minLengthShare || r > maxLengthShare {
				continue // another numbering: the length does not fit
			}
		}
		names[int(c.id)] = info.Name
	}
}

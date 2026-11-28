package exchange

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"videosat/internal/model"
)

// Change is one difference between a title of the file and the one in the catalog. Season and Episode are 0 for a field of the
// title itself, Episode is 0 for a field of a season.
type Change struct {
	Season, Episode int
	Field           string
	Old, New        string // Old is empty for a field that is filled in
	Conflict        bool   // both sides have a value and they differ (a filled-in field is not a conflict)
}

// merged is the title after taking the file into account: the fields to store, the changes to show, and what to do with seasons.
type merged struct {
	in          model.TitleInput
	tmdbID      *int
	tmdbPercent *int
	tmdbChanged bool
	seasons     []seasonOp
	changes     []Change
	added       int // episodes that are added
}

// seasonOp is what to do with one season of the file: add it with all its episodes (add), or merge it into the season that is there.
type seasonOp struct {
	add      *model.SeasonInput
	seasonID int64
	setName  bool
	name     *string
	addEps   []model.EpisodeInput
	updEps   []episodeOp
}

type episodeOp struct {
	id int64
	in model.EpisodeInput
}

type notes struct {
	season, episode int
	out             *[]Change
}

func (n notes) add(field, old, new string, conflict bool) {
	*n.out = append(*n.out, Change{Season: n.season, Episode: n.episode, Field: field, Old: old, New: new, Conflict: conflict})
}

func show[T any](p *T) string {
	if p == nil {
		return ""
	}
	return fmt.Sprint(*p)
}

// mergePtr takes the incoming value: into an empty field it is filled in silently, a different value is a conflict that the
// choice decides (theirs = the file wins). A soft field (a score, which only drifts in time) is never reported as a conflict, and
// the file's value is taken only when the file wins.
func mergePtr[T comparable](dst **T, inc *T, field string, theirs, soft bool, n notes) {
	cur := *dst
	switch {
	case inc == nil, cur != nil && *cur == *inc:
	case cur == nil:
		v := *inc
		*dst = &v
		n.add(field, "", show(inc), false)
	default:
		if !soft {
			n.add(field, show(cur), show(inc), true)
		}
		if theirs {
			v := *inc
			*dst = &v
		}
	}
}

// mergeSet adds what the file has more (tags, collections, languages); nothing is ever taken away and it is not a conflict.
func mergeSet(dst *[]string, inc []string, field string, n notes) {
	var extra []string
	for _, v := range inc {
		if v != "" && !slices.Contains(*dst, v) && !slices.Contains(extra, v) {
			extra = append(extra, v)
		}
	}
	if len(extra) > 0 {
		*dst = append(*dst, extra...)
		n.add(field, "", strings.Join(extra, ", "), false)
	}
}

// mergeLink merges a source link by its hash (the address may be encrypted yet). The address is stored only when the file is open.
func mergeLink(dst **string, incURL, incID string, open, theirs bool, n notes) {
	if incID == "" {
		return
	}
	curID := ""
	if *dst != nil {
		curID = SrcID(**dst)
	}
	if curID == incID {
		return
	}
	shown := incURL
	if !open {
		shown = "(encrypted)"
	}
	set := func() {
		if open {
			v := incURL
			*dst = &v
		}
	}
	if *dst == nil || **dst == "" {
		n.add("url", "", shown, false)
		set()
		return
	}
	n.add("url", **dst, shown, true)
	if theirs {
		set()
	}
}

func orNil(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// input is the title of the file as the input of the catalog. A file that is still encrypted gives no addresses (they are
// only used for checking the rest of the record).
func (t *Title) input(open bool) model.TitleInput {
	in := model.TitleInput{
		Type: t.Type, Name: t.Name, OriginalName: str(t.OriginalName), Description: str(t.Description), Year: num(t.Year),
		AgeMin: num(t.AgeMin), AudioLang: str(t.AudioLang), IsDubbed: t.IsDubbed, Locked: t.Locked, SubtitleLangs: slices.Clone(t.SubtitleLangs),
		RuntimeMin: num(t.RuntimeMin), Resolution: num(t.Resolution), CsfdPercent: num(t.CsfdPercent), CsfdURL: str(t.CsfdURL),
		Director: str(t.Director), Country: str(t.Country), Collections: slices.Clone(t.Collections), Tags: slices.Clone(t.Tags),
	}
	if open {
		in.URL = orNil(t.URL)
	}
	for _, s := range t.Seasons {
		n := s.Number
		si := model.SeasonInput{Number: &n, Name: str(s.Name)}
		for _, e := range s.Episodes {
			si.Episodes = append(si.Episodes, e.input(open))
		}
		in.Seasons = append(in.Seasons, si)
	}
	in.Normalize()
	return in
}

func (e *Episode) input(open bool) model.EpisodeInput {
	n := e.Number
	ei := model.EpisodeInput{Number: &n, Name: str(e.Name), RuntimeMin: num(e.RuntimeMin), Resolution: num(e.Resolution)}
	if open {
		ei.URL = e.URL
	}
	return ei
}

// mergeInto works out what the file changes in the title cur. theirs says that the file wins in the conflicts.
func mergeInto(cur *model.Title, rec *Title, open, theirs bool) merged {
	m := merged{in: cur.Input(), tmdbID: num(cur.TmdbID), tmdbPercent: num(cur.TmdbPercent)}
	inc := rec.input(open)
	n := notes{out: &m.changes}
	in := &m.in

	name := &in.Name
	mergePtr(&name, &inc.Name, "name", theirs, false, n)
	in.Name = *name
	mergePtr(&in.OriginalName, inc.OriginalName, "original_name", theirs, false, n)
	mergePtr(&in.Description, inc.Description, "description", theirs, false, n)
	mergePtr(&in.Year, inc.Year, "year", theirs, false, n)
	mergePtr(&in.AgeMin, inc.AgeMin, "age_min", theirs, false, n)
	mergePtr(&in.AudioLang, inc.AudioLang, "audio_lang", theirs, false, n)
	if inc.IsDubbed && !in.IsDubbed {
		in.IsDubbed = true
		n.add("is_dubbed", "", "true", false)
	}
	if inc.Locked && !in.Locked { // a lock is taken over, never removed by an import
		in.Locked = true
		n.add("locked", "", "true", false)
	}
	mergeSet(&in.SubtitleLangs, inc.SubtitleLangs, "subtitle_langs", n)
	mergePtr(&in.RuntimeMin, inc.RuntimeMin, "runtime_min", theirs, false, n)
	mergePtr(&in.Resolution, inc.Resolution, "resolution", theirs, false, n)
	mergePtr(&in.CsfdPercent, inc.CsfdPercent, "csfd_percent", theirs, true, n)
	mergePtr(&in.CsfdURL, inc.CsfdURL, "csfd_url", theirs, false, n)
	mergePtr(&in.Director, inc.Director, "director", theirs, false, n)
	mergePtr(&in.Country, inc.Country, "country", theirs, false, n)
	mergeSet(&in.Collections, inc.Collections, "collections", n)
	mergeSet(&in.Tags, inc.Tags, "tags", n)
	mergeLink(&in.URL, rec.URL, rec.SrcID, open, theirs, n)

	mergePtr(&m.tmdbID, num(rec.TmdbID), "tmdb_id", theirs, false, n)
	mergePtr(&m.tmdbPercent, num(rec.TmdbPercent), "tmdb_percent", theirs, true, n)
	m.tmdbChanged = !equalInt(m.tmdbID, cur.TmdbID) || !equalInt(m.tmdbPercent, cur.TmdbPercent)

	m.mergeSeasons(cur, rec, open, theirs)
	return m
}

func equalInt(a, b *int) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

type epRef struct {
	season int // the number of the season
	ep     model.Episode
}

func (m *merged) mergeSeasons(cur *model.Title, rec *Title, open, theirs bool) {
	byLink := map[string]epRef{}
	byNum := map[[2]int]epRef{}
	seasonByNum := map[int]*model.Season{}
	for i := range cur.Seasons {
		s := &cur.Seasons[i]
		seasonByNum[s.Number] = s
		for _, e := range s.Episodes {
			r := epRef{s.Number, e}
			byNum[[2]int{s.Number, e.Number}] = r
			if e.URL != "" {
				byLink[SrcID(e.URL)] = r
			}
		}
	}
	for _, rs := range rec.Seasons {
		cs := seasonByNum[rs.Number]
		if cs == nil {
			si := (&Title{Seasons: []Season{rs}}).input(open).Seasons[0]
			m.seasons = append(m.seasons, seasonOp{add: &si})
			m.added += len(si.Episodes)
			m.changes = append(m.changes, Change{Season: rs.Number, Field: "season", New: fmt.Sprintf("%d", len(rs.Episodes))})
			continue
		}
		op := seasonOp{seasonID: cs.ID}
		name := cs.Name
		sn := notes{season: rs.Number, out: &m.changes}
		mergePtr(&name, str(rs.Name), "name", theirs, false, sn)
		if !equalStr(name, cs.Name) {
			op.setName, op.name = true, name
		}
		for _, e := range rs.Episodes {
			ref, found := byLink[e.SrcID]
			if e.SrcID == "" || !found {
				ref, found = byNum[[2]int{rs.Number, e.Number}]
			}
			en := notes{season: rs.Number, episode: e.Number, out: &m.changes}
			if !found {
				op.addEps = append(op.addEps, e.input(open))
				m.added++
				m.changes = append(m.changes, Change{Season: rs.Number, Episode: e.Number, Field: "episode", New: show(str(e.Name))})
				continue
			}
			before := len(m.changes)
			ei := ref.ep.Input()
			mergePtr(&ei.Name, str(e.Name), "name", theirs, false, en)
			mergePtr(&ei.RuntimeMin, num(e.RuntimeMin), "runtime_min", theirs, false, en)
			mergePtr(&ei.Resolution, num(e.Resolution), "resolution", theirs, false, en)
			link := orNil(ei.URL)
			mergeLink(&link, e.URL, e.SrcID, open, theirs, en)
			if link != nil {
				ei.URL = *link
			}
			if len(m.changes) > before {
				op.updEps = append(op.updEps, episodeOp{id: ref.ep.ID, in: ei})
			}
		}
		if op.setName || len(op.addEps) > 0 || len(op.updEps) > 0 {
			m.seasons = append(m.seasons, op)
		}
	}
}

func equalStr(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// titleChanged tells whether the fields of the title itself (not its seasons) differ from what is stored.
func (m *merged) titleChanged(cur *model.Title) bool { return !reflect.DeepEqual(m.in, cur.Input()) }

// conflicts counts the changes that are conflicts.
func (m *merged) conflicts() int {
	n := 0
	for _, c := range m.changes {
		if c.Conflict {
			n++
		}
	}
	return n
}

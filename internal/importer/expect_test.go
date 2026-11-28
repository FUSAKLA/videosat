package importer

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/model"
)

func haveSet(season int, numbers ...int) map[int]map[int]bool {
	m := map[int]map[int]bool{season: {}}
	for _, n := range numbers {
		m[season][n] = true
	}
	return m
}

func TestEpisodeGapsListsWhatIsMissingInRanges(t *testing.T) {
	found, expected, missing := episodeGaps(haveSet(1, 1, 2), []int{13})
	assert.Equal(t, 2, found)
	assert.Equal(t, 13, expected)
	assert.Equal(t, "1x3-13", missing, "the site has only episodes 1 and 2")

	have := haveSet(1, 1, 2, 4, 5, 7)
	have[2] = map[int]bool{1: true}
	found, expected, missing = episodeGaps(have, []int{7, 3})
	assert.Equal(t, 6, found)
	assert.Equal(t, 10, expected)
	assert.Equal(t, "1x3, 1x6, 2x2-3", missing)

	found, expected, missing = episodeGaps(haveSet(1, 1, 2, 3), []int{3})
	assert.Equal(t, found, expected)
	assert.Empty(t, missing)

	_, _, missing = episodeGaps(map[int]map[int]bool{}, []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1})
	assert.Equal(t, "1x1, 2x1, 3x1, 4x1, 5x1, …", missing, "a long list is cut")
}

func TestApplyExpectationShowsHowManyEpisodesAreMissing(t *testing.T) {
	w := Wanted{Want: prehraj.Want{Name: "Pan Karton", Kind: "series", Expect: []int{13}}}
	title := model.Title{Type: model.TypeSeries, Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Number: 1}, {Number: 2}}}}}
	c := coverageOf(title)
	applyExpectation(&c, title, w)
	assert.Equal(t, 13, c.ExpectedEpisodes)
	assert.Contains(t, c.Missing, "díly 2 z 13 (chybí 1x3-13)")

	none := coverageOf(model.Title{Type: model.TypeSeries})
	applyExpectation(&none, model.Title{Type: model.TypeSeries}, w)
	assert.NotContains(t, none.Missing, "díly", "\"no episodes\" is replaced by the exact count")
	assert.Contains(t, none.Missing, "díly 0 z 13 (chybí 1x1-13)")

	// nothing is known: nothing is said; a complete series says nothing either
	c2 := coverageOf(title)
	applyExpectation(&c2, title, Wanted{Want: prehraj.Want{Name: "X", Kind: "series"}})
	assert.Zero(t, c2.ExpectedEpisodes)
	full := model.Title{Type: model.TypeSeries, Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Number: 1}, {Number: 2}}}}}
	c3 := coverageOf(full)
	before := len(c3.Missing)
	applyExpectation(&c3, full, Wanted{Want: prehraj.Want{Name: "X", Kind: "series", Eps: "2"}})
	assert.Equal(t, 2, c3.ExpectedEpisodes)
	assert.Len(t, c3.Missing, before, "all expected episodes exist")
}

func TestExpectNotesSayHowCompleteTheImportIs(t *testing.T) {
	ep := func(n int) titles.Episode { return titles.Episode{Number: n, URL: "u"} }
	j := job{w: Wanted{Want: prehraj.Want{Name: "X", Kind: "series", Expect: []int{4}}},
		title: titles.Title{Seasons: []titles.Season{{Number: 1, Episodes: []titles.Episode{ep(1), ep(2)}}}}}
	assert.Equal(t, []string{"found 2 of 4 expected episodes (missing 1x3-4)"}, expectNotes(j))
	j.title.Seasons[0].Episodes = []titles.Episode{ep(1), ep(2), ep(3), ep(4)}
	assert.Nil(t, expectNotes(j), "a complete series has no note")
	assert.Nil(t, expectNotes(job{w: Wanted{Want: prehraj.Want{Name: "Y", Kind: "series"}}}), "nothing expected")
}

func TestLookupFindsATitleByItsLinkWhenTheNameDiffers(t *testing.T) {
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	timmy := model.Title{ID: 1, Type: model.TypeSeries, Name: "Timmy Time", CsfdURL: str("https://www.csfd.cz/film/265644-kamarad-timmy/")}
	totoro := model.Title{ID: 2, Type: model.TypeFilm, Name: "Můj soused Totoro", TmdbID: num(8392)}
	v := NewCatalogView(&fakeSink{catalog: []model.Title{timmy, totoro}})
	v.Refresh(context.Background())

	// a page of ČSFD with another slug (a season page of the same series), the id is what counts
	w := Wanted{Want: prehraj.Want{Name: "Kamarád Timmy", Kind: "series", Link: "https://www.csfd.cz/film/265644-kamarad-timmy/1126133-serie-1/prehled/"}}
	got, ok := v.Lookup(w)
	assert.True(t, ok, "the title is found by its link, a duplicate is not made")
	assert.Equal(t, int64(1), got.ID)

	got, ok = v.Lookup(Wanted{Want: prehraj.Want{Name: "My Neighbor Totoro", Kind: "film", TMDB: 8392, Link: "https://www.themoviedb.org/movie/8392"}})
	assert.True(t, ok, "also by the TMDB id")
	assert.Equal(t, int64(2), got.ID)

	_, ok = v.Lookup(Wanted{Want: prehraj.Want{Name: "Jiný seriál", Kind: "series", Link: "https://www.csfd.cz/film/999-jiny/"}})
	assert.False(t, ok, "another page is another title")
	_, ok = v.Lookup(Wanted{Want: prehraj.Want{Name: "Kamarád Timmy", Kind: "film", Link: "https://www.csfd.cz/film/265644-kamarad-timmy/"}})
	assert.False(t, ok, "a film is not the series of the same id")
	got, ok = v.Lookup(Wanted{Want: prehraj.Want{Name: "Timmy Time", Kind: "series"}})
	assert.True(t, ok, "by the name as before")
	assert.Equal(t, int64(1), got.ID)
}

func TestHaveOfCountsEpisodeRanges(t *testing.T) {
	name := "Díly 18–20"
	tt := model.Title{Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Number: 18, Name: &name}}}}}
	h := haveOf(tt)
	if !h[1][19] || !h[1][20] || h[1][21] {
		t.Errorf("have = %v", h[1])
	}
}

func TestAcceptedFromDetail(t *testing.T) {
	detail := "imported, check: díly nemají čísla v názvech, pořadí je podle abecedy; chybí díly: 1x08, 2x1; episode 1x14 is numbered above the 13 episodes TMDB has in the season; found 12 of 14 expected episodes (missing 1x8, 2x1)"
	got := acceptedFromDetail(detail)
	assert.ElementsMatch(t, []string{"1x08", "2x01", "1x14", "unnumbered"}, got)
	assert.Empty(t, acceptedFromDetail("all 9 expected episodes found"))
}

func TestAcceptedStoreSurvivesRestartAndMerges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accepted.json")
	a := loadAccepted(path)
	require.NoError(t, a.Add("series:cipisek", []string{"1x08"}))
	require.NoError(t, a.Add("series:cipisek", []string{"1x08", "1x09"}))
	assert.Equal(t, []string{"1x08", "1x09"}, loadAccepted(path).Of("series:cipisek"))
	assert.Empty(t, loadAccepted(path).Of("series:other"))
}

func TestIgnoredGapIsNotReportedAgain(t *testing.T) {
	ep := func(n int) titles.Episode { return titles.Episode{Number: n, Name: "x", URL: fmt.Sprint("u", n)} }
	mk := func(accepted ...string) job {
		w := Wanted{}
		w.Expect = []int{3}
		w.Accepted = accepted
		return job{w: w, title: titles.Title{Seasons: []titles.Season{{Number: 1, Episodes: []titles.Episode{ep(1), ep(3)}}}}}
	}
	assert.Equal(t, []string{"found 2 of 3 expected episodes (missing 1x2)"}, expectNotes(mk()))
	assert.Nil(t, expectNotes(mk("1x02")), "an accepted gap counts as present")
	assert.Contains(t, expectNotes(mk("1x09"))[0], "missing 1x2", "an accepted episode that is not the gap changes nothing")
}

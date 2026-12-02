package importer

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/model"
)

func TestStoreSinkCreateKeepsTheCollectionsOfTheImport(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	id, err := e.sink.Create(ctx, titles.Title{Type: "film", Name: "Krtek a auto", URL: "https://prehraj.to/k/1", Collection: "Krtek, Večerníčky"}, e.images(t))
	require.NoError(t, err)
	got, err := e.store.GetTitle(ctx, id)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"Krtek", "Večerníčky"}, got.Collections)
}

func TestStoreSinkFillAddsTheTagsAndCollectionsOfTheImport(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	url := "https://prehraj.to/k/1"
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Krtek", URL: &url, Tags: []string{"klasika"}, Collections: []string{"Krtek"}})
	require.NoError(t, err)
	have, _ := e.sink.Get(ctx, id)
	added, err := e.sink.Fill(ctx, have, titles.Title{Type: "film", Tags: []string{"Klasika", "pohádka"}, Collection: "krtek, Večerníčky"}, e.images(t))
	require.NoError(t, err)
	assert.Contains(t, added, "tags pohádka")
	assert.Contains(t, added, "collection Večerníčky")
	got, _ := e.sink.Get(ctx, id)
	assert.ElementsMatch(t, []string{"klasika", "pohádka"}, got.Tags)
	assert.ElementsMatch(t, []string{"Krtek", "Večerníčky"}, got.Collections)
}

func TestStoreSinkFillDecidesOnTheStoredTitleNotOnAnOldCopy(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	url := "https://prehraj.to/k/1"
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Krtek", URL: &url})
	require.NoError(t, err)
	old, _ := e.sink.Get(ctx, id) // read before the changes below, as a rescan does
	// in the meantime ČSFD filled the description and the rating, and the owner locked and tagged the title
	pct := 80
	_, err = e.sink.Fill(ctx, old, titles.Title{Description: "z ČSFD", CsfdURL: "https://www.csfd.cz/film/1-krtek/", CsfdPercent: &pct}, e.images(t))
	require.NoError(t, err)
	require.NoError(t, e.store.ModifyTitle(ctx, id, func(_ model.Title, in *model.TitleInput) bool {
		in.Locked, in.Tags = true, []string{"moje"}
		return true
	}))

	added, err := e.sink.Fill(ctx, old, titles.Title{Description: "z TMDB", Director: "Zdeněk Miler"}, e.images(t))
	require.NoError(t, err)
	assert.Equal(t, []string{"director"}, added)
	got, _ := e.sink.Get(ctx, id)
	assert.Equal(t, "z ČSFD", *got.Description, "the description of ČSFD is not replaced by the one of TMDB")
	require.NotNil(t, got.CsfdPercent)
	assert.Equal(t, 80, *got.CsfdPercent, "the rating is not written back as empty")
	assert.True(t, got.Locked, "the lock is not undone")
	assert.Equal(t, []string{"moje"}, got.Tags)
	assert.Equal(t, "Zdeněk Miler", *got.Director)
}

// foundSeries is a series as the search finds it: seasons of episodes with their links, the film ids following the episodes.
func foundSeries(eps ...[3]int) job {
	t := titles.Title{Type: "series", Name: "S", Meta: &titles.Meta{}}
	var recs []prehraj.Result
	seasons := map[int]int{}
	for _, e := range eps { // season, number, film id
		i, ok := seasons[e[0]]
		if !ok {
			t.Seasons = append(t.Seasons, titles.Season{Number: e[0]})
			i = len(t.Seasons) - 1
			seasons[e[0]] = i
		}
		ten := 10 // every found episode is ten minutes long
		t.Seasons[i].Episodes = append(t.Seasons[i].Episodes, titles.Episode{Number: e[1], URL: "https://prehraj.to/s/" + itoa(e[2]), RuntimeMin: &ten})
		t.Meta.FilmIDs = append(t.Meta.FilmIDs, e[2])
		recs = append(recs, prehraj.Result{ID: e[2]})
	}
	t.Meta.PosterID = t.Meta.FilmIDs[0]
	return job{title: t, recs: recs}
}

func codesOf(t titles.Title) []string {
	var out []string
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			out = append(out, code(se.Number, e.Number))
		}
	}
	return out
}

func TestKeepWhatFitsAddsEpisodesOnlyToASeasonThatLooksLikeTheFoundOne(t *testing.T) {
	img := "x.jpg"
	ep := func(n, film int, url string, minutes int) model.Episode {
		if url == "" {
			url = "https://prehraj.to/s/" + itoa(film)
		}
		return model.Episode{Number: n, URL: url, PosterFile: &img, PreviewFile: &img, RuntimeMin: &minutes}
	}
	have := model.Title{Type: model.TypeSeries, PosterFile: &img, PreviewFile: &img, Seasons: []model.Season{
		// another copy of 1x01 than the search found (the same length): the season still looks like the found one
		{Number: 1, Episodes: []model.Episode{ep(1, 0, "https://prehraj.to/s/other-copy", 11), ep(2, 12, "", 10)}},
		{Number: 2, Episodes: []model.Episode{ep(1, 0, "https://prehraj.to/s/kompilace-1-5", 50), ep(2, 22, "", 10)}}, // a compilation put in by hand
	}}
	j := foundSeries([3]int{1, 1, 11}, [3]int{1, 2, 12}, [3]int{1, 3, 13}, [3]int{2, 2, 22}, [3]int{2, 3, 23}, [3]int{3, 1, 31})
	notes := keepWhatFits(&j, have)

	assert.Equal(t, []string{"1x03"}, codesOf(j.title), "only the new episode of the season that looks like the found one; another copy of 1x01 is nothing to do")
	assert.Equal(t, []int{13}, j.title.Meta.FilmIDs, "the film ids follow the episodes that stay")
	require.Len(t, notes, 2)
	assert.Contains(t, notes[0], "not added: 3x01")
	assert.Contains(t, notes[1], "not added: 2x03")

	// what the owner accepted is left out without a note
	j = foundSeries([3]int{1, 1, 11}, [3]int{2, 3, 23}, [3]int{3, 1, 31})
	j.w.Accepted = acceptedFromDetail("imported, check: " + notes[0] + "; " + notes[1])
	assert.Empty(t, keepWhatFits(&j, have))
}

func TestKeepWhatFitsGivesImagesOnlyFromTheSameRecording(t *testing.T) {
	have := model.Title{Type: model.TypeSeries, Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{Number: 1, URL: "https://prehraj.to/s/kompilace"}, // no images, but another recording than the found 1x01
		{Number: 2, URL: "https://prehraj.to/s/12"},        // no images, the same recording
	}}}}
	j := foundSeries([3]int{1, 1, 11}, [3]int{1, 2, 12})
	keepWhatFits(&j, have)
	assert.Equal(t, []string{"1x02"}, codesOf(j.title))
	assert.Equal(t, []int{12}, j.title.Meta.FilmIDs)
	assert.Len(t, j.recs, 2, "the recording of the title's image is still downloaded (the title has none)")
}

func TestAcceptedRecordingsOfAnotherLengthAreNotEpisodes(t *testing.T) {
	got := acceptedFromDetail("imported, check: " + prehraj.OddNote + "https://prehraj.to/krtek-1x05-komplet/abc https://prehraj.to/b; chybí díly: 1x07")
	assert.ElementsMatch(t, []string{"https://prehraj.to/krtek-1x05-komplet/abc", "https://prehraj.to/b", "1x07"}, got)
	assert.Equal(t, map[int]map[int]bool{1: {7: true}}, acceptedEpisodes(got), "a link is not taken for an episode code")
}

func TestTheMissingEpisodesTheTitleHasAreNoNews(t *testing.T) {
	have := model.Title{Type: model.TypeSeries, Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Number: 5}, {Number: 22}}}}}
	got := withoutWhatTheTitleHas([]string{
		"chybí díly: 1x05, 1x22, 1x25",
		"found 12 of 13 expected episodes (missing 1x05)",
		"the chosen recording has no dubbing mark",
		"episode 1x22 is numbered above the 14 episodes ČSFD has in the season",
		"episode 1x30 is numbered above the 14 episodes ČSFD has in the season",
	}, have)
	assert.Equal(t, []string{"chybí díly: 1x25", "the chosen recording has no dubbing mark", "episode 1x30 is numbered above the 14 episodes ČSFD has in the season"}, got)
}

// pingu is a title with the first season complete and the second known by names only (a placeholder has no link).
func pinguTitle(t *testing.T, e *storeEnv, realSecond int) int64 {
	t.Helper()
	var s1, s2 []model.EpisodeInput
	for i := 1; i <= 3; i++ {
		n, name, u, rt := i, "Díl "+itoa(i), "https://prehraj.to/pingu-1-"+itoa(i)+"/aaaaaaaaaaaa", 5
		s1 = append(s1, model.EpisodeInput{Number: &n, Name: &name, URL: u, RuntimeMin: &rt})
	}
	for i := 1; i <= 4; i++ {
		n, name, rt := i, "Pingu "+itoa(i), 5
		u := ""
		if i <= realSecond {
			u = "https://prehraj.to/pingu-2-" + itoa(i) + "/bbbbbbbbbbbb"
		}
		s2 = append(s2, model.EpisodeInput{Number: &n, Name: &name, URL: u, RuntimeMin: &rt})
	}
	one, two := 1, 2
	id, err := e.store.CreateTitle(context.Background(), model.TitleInput{Type: "series", Name: "Pingu",
		Seasons: []model.SeasonInput{{Number: &one, Episodes: s1}, {Number: &two, Episodes: s2}}})
	require.NoError(t, err)
	return id
}

func seasonVideo(season, total int) titles.Season {
	rt := 20
	return titles.Season{Number: season, Episodes: []titles.Episode{{Number: 1, Name: itoa(season) + ". řada (celá, " + itoa(total) + " dílů)",
		URL: "https://prehraj.to/pingu-video-" + itoa(season) + "/cccccccccccc", RuntimeMin: &rt, Compilation: true}}}
}

func TestSeasonsADatabaseKnowsAreAddedAndNamesOnlySeasonsTakeTheVideoOfTheWholeSeason(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	id := pinguTitle(t, e, 0) // the second season: only names
	have, _ := e.sink.Get(ctx, id)

	found := titles.Title{Type: "series", Meta: &titles.Meta{FilmIDs: []int{0, 0}, SeasonTotals: map[int]int{2: 4, 3: 4}},
		Seasons: []titles.Season{seasonVideo(2, 4), seasonVideo(3, 4), {Number: 7, Episodes: []titles.Episode{{Number: 1, Name: "Díl 1", URL: "https://prehraj.to/other/dddddddddddd"}}}}}
	j := job{w: Wanted{Want: prehraj.Want{Name: "Pingu", Kind: "series", Eps: "3,4,4"}}, title: found}
	notes := keepWhatFits(&j, have)
	assert.Equal(t, []int{2, 3}, []int{j.title.Seasons[0].Number, j.title.Seasons[1].Number}, "a season of names only and a season the database knows are kept; season 7 is not known")
	assert.Len(t, j.title.Seasons, 2)
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0], "7x01", "the season the database does not know is only reported")

	added, err := e.sink.Fill(ctx, have, j.title, e.images(t))
	require.NoError(t, err)
	assert.Contains(t, added, "2 new episodes", "season 2 replaced by its video and season 3 added")
	got, _ := e.sink.Get(ctx, id)
	require.Len(t, got.Seasons, 3)
	assert.Equal(t, 2, got.Seasons[1].Number)
	require.Len(t, got.Seasons[1].Episodes, 1, "the names of the second season are gone, one video stands for it")
	assert.Equal(t, "2. řada (celá, 4 dílů)", *got.Seasons[1].Episodes[0].Name)
	assert.False(t, got.Seasons[1].Episodes[0].Missing())
	assert.Equal(t, 3, got.Seasons[2].Number)
	assert.Len(t, got.Seasons[0].Episodes, 3, "the first season is untouched")
}

func TestTheVideoOfAWholeSeasonDoesNotReplaceEpisodesATitleHas(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	id := pinguTitle(t, e, 3) // three of four episodes of the second season have a recording
	have, _ := e.sink.Get(ctx, id)
	j := job{w: Wanted{Want: prehraj.Want{Name: "Pingu", Kind: "series", Eps: "3,4"}}, title: titles.Title{Type: "series", Meta: &titles.Meta{FilmIDs: []int{0}, SeasonTotals: map[int]int{2: 4}}, Seasons: []titles.Season{seasonVideo(2, 4)}}}
	notes := keepWhatFits(&j, have)
	assert.Empty(t, j.title.Seasons, "its own episodes are not replaced by an import")
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0], "season 2: found the video of the whole season")
}

func TestAReimportReplacesASeasonWithTooFewEpisodesByTheVideoOfTheWholeSeason(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	id := pinguTitle(t, e, 1) // one of four episodes of the second season has a recording: 25 %
	found := titles.Title{Type: "series", Meta: &titles.Meta{FilmIDs: []int{0, 0}, SeasonTotals: map[int]int{1: 3, 2: 4}},
		Seasons: []titles.Season{
			{Number: 1, Episodes: []titles.Episode{{Number: 1, Name: "Díl 1", URL: "https://prehraj.to/pingu-1-1/aaaaaaaaaaaa"}}},
			seasonVideo(2, 4)}}
	changed, notes, _, err := e.sink.Replace(ctx, id, found, e.images(t))
	require.NoError(t, err)
	assert.Contains(t, changed, "1 seasons replaced by the video of the whole season")
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0], "kept as they were: 1x02, 1x03", "the first season's episodes the new search did not find stay, the replaced season is not listed")
	got, _ := e.sink.Get(ctx, id)
	require.Len(t, got.Seasons[1].Episodes, 1)
	assert.Equal(t, "2. řada (celá, 4 dílů)", *got.Seasons[1].Episodes[0].Name)
	assert.Len(t, got.Seasons[0].Episodes, 3, "the complete season stays")

}

func TestTheNotesOfASeasonVideoAreTakenApart(t *testing.T) {
	got := parseNotes("imported, check: season 2: 5 of 26 episodes found, replaced by one video of the whole season; season 3: 11 of 26 episodes found, replaced by one video of the whole season; " +
		"season 4, 5: found the video of the whole season, the title has the season with its own episodes, not replaced (a reimport replaces it when they are incomplete)")
	require.Len(t, got, 2)
	assert.Equal(t, "season_video", got[0].Kind)
	assert.Equal(t, []SeasonNote{{2, 5, 26}, {3, 11, 26}}, got[0].Seasons)
	assert.Equal(t, "season_video_kept", got[1].Kind)
	assert.Equal(t, 2, got[1].Count)
}

func TestSameEpisodeName(t *testing.T) {
	assert.True(t, sameEpisodeName("15. Jak varili sipkovy caj", "Jak Křemílek a Vochomůrka vařili šípkový čaj"), "a shortened name of a release numbered through")
	assert.True(t, sameEpisodeName("Jak rozbili medákovi sluníčkovou basu", "Jak rozbili medákovi sluníčkovou basu"))
	assert.False(t, sameEpisodeName("Jak jedli", "Jak Křemílek a Vochomůrka jedli kaši"), "two words are in many names")
	assert.False(t, sameEpisodeName("Jak našli poklad", "Jak šli na pařezy"))
}

func TestKeepWhatFitsLeavesOutAnEpisodeTheTitleHasUnderAnotherNumber(t *testing.T) {
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	have := model.Title{Type: model.TypeSeries, Seasons: []model.Season{
		{Number: 1, Episodes: []model.Episode{{Number: 1, Name: str("Kterak seřídili hodiny"), URL: "https://example.org/1", RuntimeMin: num(7)}}},
		{Number: 3, Episodes: []model.Episode{{Number: 2, Name: str("Jak Křemílek a Vochomůrka vařili šípkový čaj"), URL: "https://example.org/32", RuntimeMin: num(7)}}},
	}}
	j := &job{w: Wanted{Want: prehraj.Want{Name: "Pohádky z mechu a kapradí", Kind: "series"}}, title: titles.Title{Type: "series", Seasons: []titles.Season{
		{Number: 1, Episodes: []titles.Episode{
			{Number: 15, Name: "15. Jak varili sipkovy caj", URL: "https://example.org/r15", RuntimeMin: num(7)},
			{Number: 16, Name: "16. Jak vezli čtyři velké ořechy", URL: "https://example.org/r16", RuntimeMin: num(7)},
		}},
	}}}
	keepWhatFits(j, have)
	var got []int
	for _, se := range j.title.Seasons {
		for _, e := range se.Episodes {
			got = append(got, e.Number)
		}
	}
	assert.Equal(t, []int{16}, got, "1x15 is the 3x02 of the title by its name")
	assert.Contains(t, strings.Join(j.info, " "), "1x15=3x02")
}

package catalog

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/model"
)

func ptr[T any](v T) *T { return &v }

func fixture() *Snapshot {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Čáp", RuntimeMin: ptr(15), AudioLang: ptr("cs"), Tags: []string{"pohádky"}, Year: ptr(2000), CreatedAt: base},
		{ID: 2, Type: model.TypeFilm, Name: "Zvířátka", RuntimeMin: ptr(31), AudioLang: ptr("cs"), Tags: []string{"pohádky", "zvířátka"}, Year: ptr(2010), CsfdPercent: ptr(70), CreatedAt: base.Add(time.Hour)},
		{ID: 3, Type: model.TypeVideo, Name: "Dobrou noc", RuntimeMin: ptr(61), AudioLang: ptr("en"), Description: ptr("Písnička před spaním"), CreatedAt: base.Add(2 * time.Hour)},
		{ID: 4, Type: model.TypeSeries, Name: "Auta", AudioLang: ptr("cs"), Tags: []string{"pohádky"}, CreatedAt: base.Add(3 * time.Hour),
			Seasons: []model.Season{{Episodes: []model.Episode{{RuntimeMin: ptr(10)}, {RuntimeMin: ptr(70)}}}}},
		{ID: 5, Type: model.TypeFilm, Name: "Bez délky", CreatedAt: base.Add(4 * time.Hour)},
	})
}

func ids(items []*Item) []int64 {
	out := []int64{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func TestListFilters(t *testing.T) {
	tests := []struct {
		name string
		q    Query
		want []int64
	}{
		{"all sorted with Czech collation", Query{}, []int64{4, 5, 1, 3, 2}},
		{"by type", Query{Type: model.TypeFilm}, []int64{5, 1, 2}},
		{"short band includes 15 minutes and series with short episode", Query{Dur: "short"}, []int64{4, 1}},
		{"long band starts at 31 and includes series with a long episode", Query{Dur: "long"}, []int64{4, 3, 2}},
		{"tags combine with AND", Query{Tags: []string{"pohádky", "zvířátka"}}, []int64{2}},
		{"by language", Query{Lang: "en"}, []int64{3}},
		{"search ignores diacritics and case", Query{Q: "ZVIRATKA"}, []int64{2}},
		{"search covers description", Query{Q: "pisnicka"}, []int64{3}},
		{"combined filters", Query{Type: model.TypeFilm, Dur: "short", Tags: []string{"pohádky"}}, []int64{1}},
		{"sort by year descending puts missing last", Query{Type: model.TypeFilm, Sort: "-year"}, []int64{2, 1, 5}},
		{"sort by csfd descending", Query{Type: model.TypeFilm, Sort: "-csfd"}, []int64{2, 5, 1}},
		{"sort by newest", Query{Type: model.TypeFilm, Sort: "-created"}, []int64{5, 2, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, ids(fixture().List(tt.q))) })
	}
}

func facetMap(f []Facet) map[string]int {
	m := map[string]int{}
	for _, x := range f {
		m[x.Value] = x.Count
	}
	return m
}

func TestFacetsExcludeOwnDimension(t *testing.T) {
	f := fixture().Facets(Query{Type: model.TypeFilm, Tags: []string{"zvířátka"}})
	// types: tag filter applies, type filter does not
	assert.Equal(t, map[string]int{"film": 1, "series": 0, "video": 0}, facetMap(f.Types))
	// tags: type filter applies, tag filter does not
	assert.Equal(t, map[string]int{"pohádky": 2, "zvířátka": 1}, facetMap(f.Tags))
	require.Len(t, f.Durations, 2)
	assert.Equal(t, []string{"short", "long"}, []string{f.Durations[0].Value, f.Durations[1].Value})
}

func TestPlayURLOnlyForFilmAndVideo(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "F", URL: ptr("https://example.org/film")},
		{ID: 2, Type: model.TypeSeries, Name: "S", Seasons: []model.Season{{Episodes: []model.Episode{{URL: "https://example.org/e1"}}}}},
	})
	assert.Equal(t, "https://example.org/film", *s.Get(1).PlayURL)
	assert.Nil(t, s.Get(2).PlayURL)
}

func TestSnapshotRebuiltOnReplace(t *testing.T) {
	c := New()
	assert.Equal(t, 0, c.Snapshot().Len())
	c.Replace(fixture())
	assert.Equal(t, 5, c.Snapshot().Len())
	assert.NotNil(t, c.Snapshot().Get(3))
}

func TestSuggestTitlesFirstThenEpisodes(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeSeries, Name: "Poslední vlak", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
			{Number: 1, Name: ptr("Přípoj"), URL: "https://example.org/e1"},
			{Number: 2, Name: ptr("Poslední vagon"), URL: "https://example.org/e2"},
			{Number: 3, Name: ptr("Depo"), URL: "https://example.org/e3"}}}}},
		{ID: 2, Type: model.TypeFilm, Name: "Zahrada za zdí", Description: ptr("Potichu")},
		{ID: 3, Type: model.TypeFilm, Name: "Opozice"},
	})
	got := s.Suggest("PO", 8, nil)
	var kinds []string
	for _, g := range got {
		kinds = append(kinds, g.Kind+":"+g.Title)
	}
	assert.Equal(t, []string{"title:Poslední vlak", "title:Opozice", "title:Zahrada za zdí", "episode:Přípoj", "episode:Poslední vagon", "episode:Depo"}, kinds,
		"tituly: shoda názvu na začátku, pak v názvu, pak jinde v textu; epizody až po titulech; bez diakritiky")
	assert.Equal(t, "Díl · Poslední vlak", got[3].Subtitle)
	assert.Equal(t, "https://example.org/e1", *got[3].URL)

	assert.Len(t, s.Suggest("po", 3, nil), 3, "limit")
	assert.Empty(t, s.Suggest("  ", 5, nil))
	assert.Empty(t, s.Suggest("neexistuje", 5, nil))
}

func TestDirectorWithEnoughTitlesGetsACollection(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "A", Director: ptr("Hayao Miyazaki")},
		{ID: 2, Type: model.TypeFilm, Name: "B", Director: ptr("hayao miyazaki, Someone")},
		{ID: 3, Type: model.TypeFilm, Name: "C", Director: ptr("Hayao Miyazaki")},
		{ID: 4, Type: model.TypeFilm, Name: "D", Director: ptr("Tomm Moore")},
		{ID: 5, Type: model.TypeFilm, Name: "E", Director: ptr("Tomm Moore")},
		{ID: 6, Type: model.TypeFilm, Name: "F"},
	})
	assert.Equal(t, []string{"Hayao Miyazaki"}, s.Get(1).CollectionNames())
	assert.Equal(t, []string{"Hayao Miyazaki"}, s.Get(2).CollectionNames(), "the first director, case does not matter")
	assert.Empty(t, s.Get(4).CollectionNames(), "two titles are not enough")
	assert.Empty(t, s.Get(6).CollectionNames())
	assert.Equal(t, []int64{1, 2, 3}, ids(s.List(Query{Collection: "hayao miyazaki"})))
	assert.Equal(t, []int64{1, 2, 3}, ids(s.List(Query{Q: "miyazaki"})), "the director is searchable")
}

func TestOwnCollectionBeatsTheDirectorsAndDoesNotCount(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "A", Director: ptr("X"), Collections: []string{"Moje"}},
		{ID: 2, Type: model.TypeFilm, Name: "B", Director: ptr("X")},
		{ID: 3, Type: model.TypeFilm, Name: "C", Director: ptr("X")},
	})
	assert.Equal(t, []string{"Moje"}, s.Get(1).CollectionNames())
	assert.Empty(t, s.Get(2).CollectionNames(), "a title in its own collection is not counted for the director")
	assert.Equal(t, []string{"Moje"}, s.Collections())
}

func TestTitleInSeveralCollections(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "A", Collections: []string{"Moje", "Ghibli"}},
		{ID: 2, Type: model.TypeFilm, Name: "B", Collections: []string{"ghibli"}},
		{ID: 3, Type: model.TypeFilm, Name: "C"},
	})
	assert.Equal(t, []int64{1, 2}, ids(s.List(Query{Collection: "Ghibli"})), "a title is found in each of its collections")
	assert.Equal(t, []int64{1}, ids(s.List(Query{Collection: "moje"})))
	assert.Equal(t, []string{"Ghibli", "Moje"}, s.Collections(), "one spelling per name")
}

func TestSearchFindsTagsCollectionsAndDirectors(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "A", Tags: []string{"pohádka"}, Director: ptr("Hayao Miyazaki")},
		{ID: 2, Type: model.TypeFilm, Name: "B", Collections: []string{"Ghibli"}},
		{ID: 3, Type: model.TypeFilm, Name: "C"},
	})
	assert.Equal(t, []int64{1}, ids(s.List(Query{Q: "pohadka"})), "a tag, without diacritics")
	assert.Equal(t, []int64{2}, ids(s.List(Query{Q: "ghibli"})), "a collection")
	assert.Equal(t, []int64{1}, ids(s.List(Query{Q: "miyazaki"})), "a director")
}

func TestSuggestFollowsTheOrderOfTheCatalog(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Alfa pes"},
		{ID: 2, Type: model.TypeFilm, Name: "Beta pes", PlayCount: 2},
		{ID: 3, Type: model.TypeFilm, Name: "Gama pes", Pinned: true},
		{ID: 4, Type: model.TypeFilm, Name: "Delta pes"},
		{ID: 5, Type: model.TypeFilm, Name: "Epsilon pes"},
	})
	watch := map[int64]int{4: 40, 5: 100} // 4 is being watched, 5 is finished
	var got []string
	for _, g := range s.Suggest("pes", 8, watch) {
		got = append(got, g.Title)
	}
	assert.Equal(t, []string{"Gama pes", "Delta pes", "Beta pes", "Alfa pes", "Epsilon pes"}, got, "pinned, being watched, played, then alphabetically")
}

func TestASearchPutsTheMatchOfTheNameBeforeTheRestOfTheText(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Akt", Description: ptr("Film trvá 90 minut."), Pinned: true},
		{ID: 2, Type: model.TypeSeries, Name: "Mrňousci", OriginalName: ptr("Minuscule")},
		{ID: 3, Type: model.TypeFilm, Name: "Minulost", PlayCount: 5},
		{ID: 4, Type: model.TypeFilm, Name: "Čtyřlístek", Description: ptr("Dlouhý příběh o minutách.")},
	})
	var got []string
	for _, g := range s.Suggest("minu", 8, nil) {
		got = append(got, g.Title)
	}
	assert.Equal(t, []string{"Minulost", "Mrňousci", "Akt", "Čtyřlístek"}, got,
		"the name begins with it, then the original name, then the matches somewhere in the text (pinned before the alphabet there)")

	items := s.List(Query{Q: "minu"})
	SortByRelevance(items, "minu")
	assert.Equal(t, int64(3), items[0].ID, "the same for the list of the catalog")
	assert.Equal(t, int64(2), items[1].ID)
}

func TestAFuzzySearchToleratesTypingMistakes(t *testing.T) {
	s := Build([]model.Title{
		{ID: 1, Type: model.TypeSeries, Name: "Mumínci", OriginalName: ptr("Moomin")},
		{ID: 2, Type: model.TypeFilm, Name: "Auta"},
		{ID: 3, Type: model.TypeFilm, Name: "Šmoulové"},
	})
	assert.Empty(t, s.List(Query{Q: "muninci"}), "the exact search finds nothing")
	for q, want := range map[string]int64{"muninci": 1, "mumicni": 1, "munin": 1, "moomim": 1, "smoulove": 3, "aita": 2} {
		got := s.List(Query{Q: q, Fuzzy: true})
		require.Len(t, got, 1, q)
		assert.Equal(t, want, got[0].ID, q)
	}
	assert.Empty(t, s.List(Query{Q: "xyz", Fuzzy: true}), "words too different are not found")
	assert.Empty(t, s.List(Query{Q: "aot", Fuzzy: true}), "a short word has to be exact")
	sg := s.Suggest("muninci", 5, nil)
	require.Len(t, sg, 1, "the suggestions too, when nothing is exact")
	assert.Equal(t, "Mumínci", sg[0].Title)
}

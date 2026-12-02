package importer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"videosat/internal/importer/csfd"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/serialzone"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

// namingSink remembers the names given to episodes.
type namingSink struct {
	fakeSink
	names map[int64]string
}

func (n *namingSink) SetEpisodeName(_ context.Context, id int64, name string) error {
	if n.names == nil {
		n.names = map[int64]string{}
	}
	n.names[id] = name
	return nil
}

// seasonPages answers the page of the season with two episodes.
type seasonPages struct{ fakeCSFD }

func (seasonPages) Season(context.Context, string) ([]csfd.Episode, error) {
	return []csfd.Episode{{Season: 1, Number: 1, Name: "Kamarádi z Třeskoprsk"}, {Season: 1, Number: 2, Name: "Bramborová medaile"}}, nil
}

func TestFillEpisodeNamesTakesCSFDFirstThenTMDBAndNeverReplacesARealName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tv/9/season/1" {
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"name":"Z TMDB 1","runtime":11},{"episode_number":3,"name":"Z TMDB 3","runtime":11},
				{"episode_number":4,"name":"Z TMDB 4","runtime":23},{"episode_number":5,"name":"Epizoda 5","runtime":11}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	title := model.Title{ID: 1, Type: model.TypeSeries, Name: "Čtyřlístek", TmdbID: num(9), CsfdURL: str("https://www.csfd.cz/film/1-x/"), Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{ID: 10, Number: 1, Name: str("Díl 1"), RuntimeMin: num(11)},                          // CSFD knows it
		{ID: 11, Number: 2, Name: str("Skutečný název"), RuntimeMin: num(11)},                 // a real name stays, whatever the databases say
		{ID: 12, Number: 3, Name: str("BluRay DD2 0 x264"), RuntimeMin: num(11)},              // a leftover of a file name: TMDB knows it
		{ID: 13, Number: 4, Name: str("Díl 4"), RuntimeMin: num(115)},                         // TMDB has episode 4 but it is 23 minutes: another numbering
		{ID: 14, Number: 5, Name: str("Díl 5"), RuntimeMin: num(11)},                          // TMDB only made up "Epizoda 5"
		{ID: 15, Number: 6, Name: str("Díl 6"), RuntimeMin: num(11), URL: "https://x/s01e03"}, // its link says it is the episode 3 of the sites
	}}}}
	sink := &namingSink{fakeSink: fakeSink{catalog: []model.Title{title}}}
	p, _ := newTestPipeline(t, sink)
	c := tmdb.New("key")
	c.Base, c.Pause = srv.URL, 0
	p.tmdb.Store(c)
	p.csfd = seasonPages{fakeCSFD{csfd.Show{Series: true, Seasons: []csfd.Season{{Number: 1, URL: "https://www.csfd.cz/film/1-x/2-serie-1/prehled/", Episodes: 2}}}}}
	s := &Service{p: p, log: p.log}

	assert.Equal(t, 3, s.fillEpisodeNames(context.Background(), []model.Title{title}))
	assert.Equal(t, "Kamarádi z Třeskoprsk", sink.names[10], "ČSFD first")
	assert.NotContains(t, sink.names, int64(11), "a real name is never replaced")
	assert.Equal(t, "Z TMDB 3", sink.names[12], "TMDB for what ČSFD does not know")
	assert.NotContains(t, sink.names, int64(13), "the length of 115 minutes does not fit the 23 of TMDB")
	assert.NotContains(t, sink.names, int64(14), "a made-up name is not a name")
	assert.Equal(t, "Z TMDB 3", sink.names[15], "the code in the link is used, not the number in the catalog")
}

func TestEpisodeNeedsAName(t *testing.T) {
	str := func(s string) *string { return &s }
	shared := map[string]int{"chmeli": 3, "unikát": 1}
	assert.True(t, episodeNeedsName(nil, shared))
	assert.True(t, episodeNeedsName(str("Díl 7"), shared))
	assert.True(t, episodeNeedsName(str("CZdab"), shared), "a leftover of a file name")
	assert.True(t, episodeNeedsName(str("Chmeli"), shared), "the same name on three episodes is not an episode name")
	assert.False(t, episodeNeedsName(str("Unikát"), shared))
	assert.False(t, episodeNeedsName(str("Jak Rákosníček udělal na nebi kluziště"), shared), "a long real name is fine")
}

func TestFillFromCSFDCompletesATitleThatHasOnlyTheLink(t *testing.T) {
	str := func(s string) *string { return &s }
	title := model.Title{ID: 3, Type: model.TypeFilm, Name: "Kiki", CsfdURL: str("https://www.csfd.cz/film/28675-dorucovaci-sluzba-carodejky-kiki/")}
	sink := &fakeSink{catalog: []model.Title{title}}
	p, _ := newTestPipeline(t, sink)
	p.csfd = fakeCSFD{csfd.Show{URL: *title.CsfdURL, Name: "Doručovací služba čarodějky Kiki", Year: 1989, Description: "Kiki je čarodějka.", Rating: 84, Country: "Japonsko", Directors: []string{"Hajao Mijazaki"}}}
	s := &Service{p: p, log: p.log}

	assert.Equal(t, 1, s.fillFromCSFD(context.Background(), []model.Title{title}))
	assert.Equal(t, []int64{3}, sink.filled, "the title was completed")

	complete := title
	complete.Description, complete.Director, complete.Country = str("x"), str("y"), str("Japonsko")
	y, pct := 1989, 84
	complete.Year, complete.CsfdPercent = &y, &pct
	assert.Zero(t, s.fillFromCSFD(context.Background(), []model.Title{complete}), "nothing to add, nothing is read")
	assert.Zero(t, s.fillFromCSFD(context.Background(), []model.Title{{ID: 4, Type: model.TypeFilm, Name: "Bez odkazu"}}), "a title without the link is left alone")
}

func TestFillEpisodeNamesOfASeriesWithOneSeasonOnCSFD(t *testing.T) {
	str := func(s string) *string { return &s }
	title := model.Title{ID: 5, Type: model.TypeSeries, Name: "Pejsek a kočička", CsfdURL: str("https://www.csfd.cz/film/177376-x/"), Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{ID: 50, Number: 1, Name: str("Díl 1")}, {ID: 51, Number: 2, Name: str("Skutečný název")}, {ID: 52, Number: 3, Name: str("Díl 3")}, {ID: 53, Number: 9, Name: str("Díl 9")}}}}}
	sink := &namingSink{fakeSink: fakeSink{catalog: []model.Title{title}}}
	p, _ := newTestPipeline(t, sink)
	p.csfd = fakeCSFD{csfd.Show{Series: true, Episodes: []csfd.Episode{{Season: 1, Number: 1, Name: "Jak myli podlahu"}, {Season: 1, Number: 2, Name: "Jak si roztrhl kalhoty"}, {Season: 1, Number: 3, Name: "O pyšné košilce"}}}}
	s := &Service{p: p, log: p.log}

	assert.Equal(t, 2, s.fillEpisodeNames(context.Background(), []model.Title{title}))
	assert.Equal(t, "Jak myli podlahu", sink.names[50])
	assert.Equal(t, "O pyšné košilce", sink.names[52])
	assert.NotContains(t, sink.names, int64(51), "a real name stays")
	assert.NotContains(t, sink.names, int64(53), "the page does not know the episode 9")
}

func TestFillEpisodeNamesCleansJunkBeforeARealName(t *testing.T) {
	str := func(s string) *string { return &s }
	title := model.Title{ID: 6, Type: model.TypeSeries, Name: "Červený trpaslík", CsfdURL: str("https://www.csfd.cz/film/1-x/"), Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{ID: 60, Number: 1, Name: str("01 1988 FHD Jak myli podlahu")},    // ČSFD has the name the episode has: it is taken as written there
		{ID: 61, Number: 2, Name: str("02 1988 FHD Úplně jiný díl")},      // ČSFD has another name: the numbering may differ, only the junk goes
		{ID: 62, Number: 3, Name: str("101 dalmatinů")},                   // a single number is a part of the name
		{ID: 63, Number: 4, Name: str("04 1988 FHD Něco, co ČSFD nezná")}, // ČSFD does not know it: only the junk goes
	}}}}
	sink := &namingSink{fakeSink: fakeSink{catalog: []model.Title{title}}}
	p, _ := newTestPipeline(t, sink)
	p.csfd = fakeCSFD{csfd.Show{Series: true, Episodes: []csfd.Episode{{Season: 1, Number: 1, Name: "Jak myli podlahu"}, {Season: 1, Number: 2, Name: "Jak si roztrhl kalhoty"}, {Season: 1, Number: 3, Name: "O pyšné košilce"}}}}
	s := &Service{p: p, log: p.log}

	assert.Equal(t, 3, s.fillEpisodeNames(context.Background(), []model.Title{title}))
	assert.Equal(t, "Jak myli podlahu", sink.names[60])
	assert.Equal(t, "Úplně jiný díl", sink.names[61])
	assert.NotContains(t, sink.names, int64(62))
	assert.Equal(t, "Něco, co ČSFD nezná", sink.names[63])
}

func TestFillEpisodeNamesReplacesTheEnglishNameOfACzechTitle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tv/9/season/3" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("language") == "en-US" {
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":5,"name":"Timeslides"},{"episode_number":6,"name":"The Last Day"},{"episode_number":7,"name":"Bodyswap"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"episodes":[{"episode_number":5,"name":"Diapozitivy"},{"episode_number":7,"name":"Výměna těl"}]}`))
	}))
	defer srv.Close()

	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	title := model.Title{ID: 7, Type: model.TypeSeries, Name: "Červený trpaslík", AudioLang: str("cs"), TmdbID: num(9), Seasons: []model.Season{{Number: 3, Episodes: []model.Episode{
		{ID: 70, Number: 5, Name: str("Timeslides EN byDejv")}, // the English name of 3x05: the Czech one replaces it
		{ID: 71, Number: 6, Name: str("The Last Day")},         // the English name, but TMDB has no Czech one: it stays
		{ID: 72, Number: 7, Name: str("Timeslides")},           // the English name of another episode: the numbering is not sure, it stays
	}}}}
	sink := &namingSink{fakeSink: fakeSink{catalog: []model.Title{title}}}
	p, _ := newTestPipeline(t, sink)
	c := tmdb.New("key")
	c.Base, c.Pause = srv.URL, 0
	p.tmdb.Store(c)
	s := &Service{p: p, log: p.log}

	assert.Equal(t, 1, s.fillEpisodeNames(context.Background(), []model.Title{title}))
	assert.Equal(t, "Diapozitivy", sink.names[70])
	assert.NotContains(t, sink.names, int64(71))
	assert.NotContains(t, sink.names, int64(72))

	// an English title keeps its English names
	title.AudioLang = str("en")
	sink2 := &namingSink{fakeSink: fakeSink{catalog: []model.Title{title}}}
	p2, _ := newTestPipeline(t, sink2)
	p2.tmdb.Store(c)
	s2 := &Service{p: p2, log: p2.log}
	assert.Equal(t, 1, s2.fillEpisodeNames(context.Background(), []model.Title{title}), "only the junk of 3x05 goes")
	assert.Equal(t, "Timeslides", sink2.names[70])
}

func TestFillEpisodeNamesFromTMDBWhenTheRecordingsAreNumberedThroughTheSeasons(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tv/9":
			_, _ = w.Write([]byte(`{"seasons":[{"season_number":1,"episode_count":2},{"season_number":2,"episode_count":2}]}`))
		case "/tv/9/season/1":
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"name":"Jedna","runtime":8},{"episode_number":2,"name":"Dva","runtime":8}]}`))
		case "/tv/9/season/2":
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"name":"Tři","runtime":8},{"episode_number":2,"name":"Čtyři","runtime":8}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	num := func(n int) *int { return &n }
	str := func(s string) *string { return &s }
	ep := func(id int64, n int) model.Episode {
		return model.Episode{ID: id, Number: n, Name: str("Díl N"), RuntimeMin: num(8)}
	}
	title := model.Title{ID: 6, Type: model.TypeSeries, Name: "Bubáci", TmdbID: num(9), Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{ep(60, 1), ep(61, 2), ep(62, 3), ep(63, 4)}}}}
	sink := &namingSink{fakeSink: fakeSink{catalog: []model.Title{title}}}
	p, _ := newTestPipeline(t, sink)
	c := tmdb.New("key")
	c.Base, c.Pause = srv.URL, 0
	p.tmdb.Store(c)
	s := &Service{p: p, log: p.log}

	assert.Equal(t, 4, s.fillEpisodeNames(context.Background(), []model.Title{title}))
	assert.Equal(t, "Jedna", sink.names[60])
	assert.Equal(t, "Dva", sink.names[61])
	assert.Equal(t, "Tři", sink.names[62], "the 3rd recording of the series is the 1st episode of the second season on TMDB")
	assert.Equal(t, "Čtyři", sink.names[63])
}

func TestSearchNamesOfAddsTheShortFormOfALongSeriesName(t *testing.T) {
	str := func(s string) *string { return &s }
	got := searchNamesOf(model.Title{Type: model.TypeSeries, Name: "Arabela se vrací aneb Rumburak králem Říše pohádek", OriginalName: str("Z deníku žáka III.B aneb Edudant a Francimor")})
	assert.Equal(t, []string{"Arabela se vrací aneb Rumburak králem Říše pohádek", "Z deníku žáka III.B aneb Edudant a Francimor", "Arabela se vrací", "Z deníku žáka III.B"}, got)
	assert.Equal(t, []string{"Pat a Mat"}, searchNamesOf(model.Title{Type: model.TypeSeries, Name: "Pat a Mat"}))
	assert.Equal(t, []string{"Doraemon: Nobita's Dinosaur"}, searchNamesOf(model.Title{Type: model.TypeFilm, Name: "Doraemon: Nobita's Dinosaur"}), "a film gets no short form")
	assert.Equal(t, []string{"Něco aneb Cokoli"}, searchNamesOf(model.Title{Type: model.TypeFilm, Name: "Něco aneb Cokoli"}))
}

// fakeLister is SerialZone with one series.
type fakeLister struct {
	slug  string
	asked []string
}

func (f *fakeLister) Episodes(_ context.Context, slug string, _ int) (serialzone.List, error) {
	f.asked = append(f.asked, slug)
	if slug != f.slug {
		return serialzone.List{}, serialzone.ErrNotFound
	}
	return serialzone.List{EpisodeMin: 25, Episodes: []serialzone.Episode{{Season: 1, Number: 1, Name: "Jak se Beruška topila"}, {Season: 1, Number: 2, Name: "Jak se šly ploštice koupat"}}}, nil
}

func TestEpisodeNamesFallBackToSerialZone(t *testing.T) {
	p, _ := newTestPipeline(t, &fakeSink{})
	sz := &fakeLister{slug: "ferda-mravenec"}
	p.sz = sz
	w := Wanted{Want: prehraj.Want{Name: "Ferdy die Ameise", Title: "Ferda Mravenec", Kind: "series", Year: 1984}}
	names := p.episodeNames(w)
	assert.Equal(t, "Jak se Beruška topila", names[prehraj.Episode{Season: 1, Number: 1}])
	assert.Equal(t, []string{"ferda-mravenec"}, sz.asked, "the title of the catalog first")
}

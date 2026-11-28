package importer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer/csfd"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
	"videosat/internal/tasks"
)

// linkService is a service whose TMDB is a fake that knows the series 9 and the film 603.
func linkService(t *testing.T, withKey bool) *Service {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tv/9":
			_, _ = w.Write([]byte(`{"name":"Pan Karton","original_name":"Mr. Cardboard","first_air_date":"2017-03-01","created_by":[{"name":"Jan Novák"}],
				"seasons":[{"season_number":1,"episode_count":13}],"alternative_titles":{"results":[{"iso_3166_1":"CZ","title":"Kartonový pan"},{"iso_3166_1":"DE","title":"Herr Pappe"}]}}`))
		case "/movie/603":
			_, _ = w.Write([]byte(`{"title":"Matrix","original_title":"The Matrix","release_date":"1999-03-30","runtime":136,"alternative_titles":{"titles":[]},"credits":{"crew":[{"name":"Lana Wachowski","job":"Director"}]}}`))
		case "/search/multi":
			_, _ = w.Write([]byte(`{"results":[{"id":603,"media_type":"movie","title":"Matrix","release_date":"1999-03-30"},{"id":1,"media_type":"person","name":"Someone"},{"id":9,"media_type":"tv","name":"Pan Karton","first_air_date":"2017-03-01","poster_path":"/p.jpg"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	p, _ := newTestPipeline(t, &fakeSink{})
	if withKey {
		c := tmdb.New("key")
		c.Base, c.Pause = srv.URL, 0
		p.tmdb.Store(c)
	}
	tm, err := tasks.New(filepath.Join(t.TempDir(), "tasks.json"), nil)
	require.NoError(t, err)
	s := &Service{p: p, tasks: tm, log: p.log}
	s.registerTasks(TaskWorkers{})
	return s
}

func TestFromLinkReadsTheKindNameYearAndOtherNames(t *testing.T) {
	s := linkService(t, true)
	w, err := s.FromLink(context.Background(), "https://www.themoviedb.org/tv/9-pan-karton?language=cs-CZ")
	require.NoError(t, err)
	assert.Equal(t, "series", w.Kind)
	assert.Equal(t, "Pan Karton", w.Name)
	assert.Equal(t, 2017, w.Year)
	assert.Equal(t, []string{"Mr. Cardboard", "Kartonový pan"}, w.Aka, "the original name and the Czech alternative, not the German one")
	assert.Equal(t, 9, w.TMDB)
	assert.Equal(t, []int{13}, w.Expect, "how many episodes TMDB says the series has: a yardstick for the import")
	assert.Zero(t, w.Eps, "TMDB only measures, what is searched stays on auto")
	assert.Equal(t, "https://www.themoviedb.org/tv/9", w.Link, "the link to the source is kept, without the slug and the query")

	w, err = s.FromLink(context.Background(), "themoviedb.org/movie/603")
	require.NoError(t, err)
	assert.Equal(t, "film", w.Kind)
	assert.Equal(t, 1999, w.Year)
}

func TestFromLinkErrorsAreTypedSoThePageCanTranslateThem(t *testing.T) {
	s := linkService(t, true)
	_, err := s.FromLink(context.Background(), "https://www.themoviedb.org/person/287-brad-pitt")
	assert.ErrorIs(t, err, tmdb.ErrNotRef)
	_, err = s.FromLink(context.Background(), "https://www.themoviedb.org/movie/404")
	assert.ErrorIs(t, err, ErrNotOnTMDB)
	_, err = s.FromLink(context.Background(), "https://www.csfd.cz/hledat/?q=pan")
	assert.ErrorIs(t, err, ErrNotOnCSFD)
	_, err = linkService(t, false).FromLink(context.Background(), "https://www.themoviedb.org/tv/9")
	assert.ErrorIs(t, err, ErrNoTMDB)
}

func TestAddLinesAddsWhatWorksAndReportsTheRest(t *testing.T) {
	s := linkService(t, true)
	res := s.AddLines(context.Background(), "https://www.themoviedb.org/tv/9\n\nTotoro\nPan Tau (seriál)\nhttps://www.themoviedb.org/movie/404\n", true)
	require.Len(t, res, 4)
	assert.Equal(t, "series:pan-karton", res[0].Key)
	assert.Equal(t, "film:totoro", res[1].Key, "a plain name still works")
	assert.Equal(t, "series:pan-tau", res[2].Key)
	assert.ErrorIs(t, res[3].Err, ErrNotOnTMDB)
	assert.NotEmpty(t, res[3].Error)

	saved, ok := s.WantedOf("series:pan-karton")
	require.True(t, ok)
	assert.Equal(t, 9, saved.TMDB, "the id survives saving")
	assert.Equal(t, "https://www.themoviedb.org/tv/9", saved.Link)
	task, queued := s.tasks.Get(tasks.ID(TaskImport, "series:pan-karton"))
	require.True(t, queued, "added lines are queued right away")
	assert.Equal(t, tasks.Queued, task.Status)
}

func TestSearchTMDBLeavesOutPeopleAndGivesTheLinks(t *testing.T) {
	got, err := linkService(t, true).SearchTMDB(context.Background(), "pan")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "film", got[0].Kind)
	assert.Equal(t, "https://www.themoviedb.org/movie/603", got[0].URL)
	assert.Equal(t, "series", got[1].Kind)
	assert.NotEmpty(t, got[1].Poster)
	_, err = linkService(t, false).SearchTMDB(context.Background(), "pan")
	assert.ErrorIs(t, err, ErrNoTMDB)
}

// fakeCSFD answers with the data of Čtyřlístek.
type fakeCSFD struct{ show csfd.Show }

func (f fakeCSFD) Title(context.Context, string) (csfd.Show, error) { return f.show, nil }
func (f fakeCSFD) Season(context.Context, string) ([]csfd.Episode, error) {
	return nil, nil
}

func TestFromLinkReadsAPageOnCSFDWithoutTMDB(t *testing.T) {
	s := linkService(t, false) // no TMDB key: ČSFD alone is enough
	s.p.csfd = fakeCSFD{csfd.Show{URL: "https://www.csfd.cz/film/1479566-ctyrlistek/", Series: true, Name: "Čtyřlístek", OtherNames: []string{"Lucky Four"},
		Year: 2024, Description: "Čtveřice protagonistů.", Rating: 71,
		Seasons: []csfd.Season{{Number: 1, Episodes: 7}, {Number: 2, Episodes: 6}}}}
	w, err := s.FromLink(context.Background(), "https://www.csfd.cz/film/1479566-ctyrlistek/prehled/")
	require.NoError(t, err)
	assert.Equal(t, "series", w.Kind)
	assert.Equal(t, "Čtyřlístek", w.Name)
	assert.Equal(t, []string{"Lucky Four"}, w.Aka)
	assert.Equal(t, 2024, w.Year)
	assert.Equal(t, "7,6", w.Eps, "the importer knows how many episodes to look for")
	assert.Equal(t, []int{7, 6}, w.ExpectedCounts())
	assert.Equal(t, "https://www.csfd.cz/film/1479566-ctyrlistek/", w.Link)
	assert.Equal(t, 71, w.CSFD)
}

func TestSeasonCountsOnlyWhenTheyAreClear(t *testing.T) {
	assert.Equal(t, "7,6", seasonCounts([]csfd.Season{{Number: 1, Episodes: 7}, {Number: 2, Episodes: 6}}))
	assert.Equal(t, "", seasonCounts(nil), "no seasons listed: search for the episodes")
	assert.Equal(t, "", seasonCounts([]csfd.Season{{Number: 2, Episodes: 7}}), "a gap in the numbers")
	assert.Equal(t, "", seasonCounts([]csfd.Season{{Number: 1, Episodes: 0}}), "an empty season")
}

// seasonsCSFD answers the page of a season with the names of its episodes.
type seasonsCSFD struct{ fakeCSFD }

func (seasonsCSFD) Season(_ context.Context, url string) ([]csfd.Episode, error) {
	return []csfd.Episode{{Season: 1, Number: 1, Name: "Kamarádi z Třeskoprsk"}, {Season: 1, Number: 2, Name: "Bramborová medaile"}}, nil
}

func TestImportOfASeriesFromCSFDTakesNamesAndDropsAStraySeason(t *testing.T) {
	p, _ := newTestPipeline(t, &fakeSink{})
	p.csfd = seasonsCSFD{fakeCSFD{csfd.Show{Series: true, Name: "Čtyřlístek",
		Seasons: []csfd.Season{{Number: 1, URL: "https://www.csfd.cz/film/1-x/2-serie-1/prehled/", Episodes: 7}, {Number: 2, URL: "https://www.csfd.cz/film/1-x/3-serie-2/prehled/", Episodes: 6}}}}}
	ep := func(n int, name string) titles.Episode { return titles.Episode{Number: n, Name: name, URL: "u"} }
	j := job{
		w:      Wanted{Want: prehraj.Want{Name: "Čtyřlístek", Kind: "series", Link: "https://www.csfd.cz/film/1-x/"}},
		source: sourcePrehraj,
		title: titles.Title{Type: model.TypeSeries, Seasons: []titles.Season{
			{Number: 1, Episodes: []titles.Episode{ep(1, "Díl 1"), ep(2, "Bramborová medaile (jinak)"), ep(3, "Díl 3")}},
			{Number: 9, Episodes: []titles.Episode{ep(4, "Díl 4")}},
		}, Meta: &titles.Meta{FilmIDs: []int{1, 2, 3, 4}}},
		recs: []prehraj.Result{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}},
	}
	p.checkAgainstCSFD(&j)
	require.Len(t, j.title.Seasons, 1, "ČSFD has two seasons, season 9 is a mistake")
	eps := j.title.Seasons[0].Episodes
	assert.Equal(t, "Kamarádi z Třeskoprsk", eps[0].Name, "the name made up from the number is replaced")
	assert.Equal(t, "Bramborová medaile (jinak)", eps[1].Name, "a name that is there stays")
	assert.Equal(t, "Díl 3", eps[2].Name, "ČSFD does not know the episode 3 of the page")
	assert.Equal(t, []int{1, 2, 3}, j.title.Meta.FilmIDs)

	// not an entry from ČSFD: nothing is read
	j2 := job{w: film("X"), source: sourcePrehraj, title: titles.Title{Type: model.TypeSeries, Seasons: []titles.Season{{Number: 9, Episodes: []titles.Episode{ep(1, "Díl 1")}}}}}
	p.checkAgainstCSFD(&j2)
	assert.Len(t, j2.title.Seasons, 1)
}

func TestFromLinkOfAFilmOnCSFDSetsTheShortestRecording(t *testing.T) {
	s := linkService(t, false)
	s.p.csfd = fakeCSFD{csfd.Show{URL: "https://www.csfd.cz/film/235922-alenka-v-risi-divu/", Name: "Alenka v říši divů", OtherNames: []string{"Alice in Wonderland"}, Year: 2010, Runtime: 104}}
	w, err := s.FromLink(context.Background(), "https://www.csfd.cz/film/235922-alenka-v-risi-divu/")
	require.NoError(t, err)
	assert.Equal(t, "film", w.Kind)
	assert.Empty(t, w.Eps)
	assert.Equal(t, 62, w.MinMin, "60 % of 104 minutes: a trailer or a cut is not taken")
	assert.Equal(t, 2010, w.Year)
}

func TestTMDBSeasonCountsOnlyWhenTheyAreClear(t *testing.T) {
	assert.Equal(t, []int{52, 52}, tmdbSeasonCounts(map[int]int{1: 52, 2: 52}))
	assert.Nil(t, tmdbSeasonCounts(nil))
	assert.Nil(t, tmdbSeasonCounts(map[int]int{2: 10}), "no season 1")
	assert.Nil(t, tmdbSeasonCounts(map[int]int{1: 10, 2: 0}), "an empty season")
}

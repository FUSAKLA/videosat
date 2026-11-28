package tmdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fake(t *testing.T) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/movie":
			switch q := strings.ToLower(r.URL.Query().Get("query")); {
			case strings.Contains(q, "moře") || q == "song of the sea":
				_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"Píseň moře","original_title":"Song of the Sea","release_date":"2014-12-10","backdrop_path":"/abc.jpg","overview":" Příběh o selkie. "}]}`))
			case q == "kiki":
				_, _ = w.Write([]byte(`{"results":[{"id":2,"title":"Kiki","original_title":"A","release_date":"1989-07-29"},{"id":3,"title":"Kiki","original_title":"B","release_date":"2016-01-01"}]}`))
			default:
				_, _ = w.Write([]byte(`{"results":[]}`))
			}
		case "/movie/1/credits":
			_, _ = w.Write([]byte(`{"crew":[{"name":"Tomm Moore","job":"Director"},{"name":"X","job":"Producer"},{"name":"Tomm Moore","job":"Director"}]}`))
		case "/search/tv":
			_, _ = w.Write([]byte(`{"results":[{"id":9,"name":"Pan Karton","original_name":"Mr. Cardboard","first_air_date":"2017-01-01"}]}`))
		case "/tv/9":
			_, _ = w.Write([]byte(`{"name":"Pan Karton","created_by":[{"name":"Jan Novák"}],"episode_run_time":[11],"seasons":[{"season_number":0,"episode_count":2},{"season_number":1,"episode_count":13},{"season_number":2,"episode_count":26}]}`))
		case "/tv/9/season/1":
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"name":"Kartonová zima"},{"episode_number":2,"name":"Epizoda 2"},{"episode_number":3,"name":" "}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := New("key")
	c.Base, c.Pause = srv.URL, 0
	return c
}

func TestFindFilmByNameAndYear(t *testing.T) {
	c := fake(t)
	r, err := c.Find(context.Background(), Query{Names: []string{"Píseň moře", "Song of the Sea"}, Year: 2014})
	require.NoError(t, err)
	assert.Equal(t, []string{"Tomm Moore"}, r.Directors, "one director, no duplicates, no other jobs")
	assert.Equal(t, 2014, r.Year)
	assert.Equal(t, "Příběh o selkie.", r.Overview, "the description is trimmed")
	assert.Equal(t, "Song of the Sea", r.OriginalName)

	_, err = c.Find(context.Background(), Query{Names: []string{"Píseň moře"}, Year: 1990})
	assert.ErrorIs(t, err, ErrNoMatch, "the year does not fit")
	r, err = c.Find(context.Background(), Query{Names: []string{"píseň  MOŘE!"}, Year: 2015})
	require.NoError(t, err, "case, diacritics, punctuation and a year off by one do not matter")
	assert.Equal(t, 1, r.ID)
}

func TestFindRefusesToGuess(t *testing.T) {
	c := fake(t)
	_, err := c.Find(context.Background(), Query{Names: []string{"Kiki"}})
	assert.ErrorIs(t, err, ErrAmbiguous, "two films with the name and no year")
	_, err = c.Find(context.Background(), Query{Names: []string{"Kiki"}, Year: 1989})
	assert.Error(t, err, "the year picks one film, but the fake has no credits for it")
	assert.NotErrorIs(t, err, ErrAmbiguous)
	_, err = c.Find(context.Background(), Query{Names: []string{"Neexistuje"}})
	assert.ErrorIs(t, err, ErrNoMatch)
}

func TestFindSeriesReturnsCreators(t *testing.T) {
	c := fake(t)
	r, err := c.Find(context.Background(), Query{Series: true, Names: []string{"Pan Karton"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"Jan Novák"}, r.Directors)
}

func TestBackdropIsTheSharpPosterOfASureMatch(t *testing.T) {
	c := fake(t)
	c.ImageBase = "https://img.example"
	u, err := c.Backdrop(context.Background(), Query{Names: []string{"Píseň moře"}, Year: 2014})
	require.NoError(t, err)
	assert.Equal(t, "https://img.example/w1280/abc.jpg", u)

	_, err = c.Backdrop(context.Background(), Query{Names: []string{"Kiki"}})
	assert.ErrorIs(t, err, ErrAmbiguous, "no guessing")
	_, err = c.Backdrop(context.Background(), Query{Names: []string{"Pan Karton"}, Series: true})
	assert.ErrorIs(t, err, ErrNoMatch, "a title without a picture")
}

func TestSeasonsCountEpisodesWithoutSpecials(t *testing.T) {
	got, err := fake(t).Seasons(context.Background(), 9)
	require.NoError(t, err)
	assert.Equal(t, map[int]int{1: 13, 2: 26}, got, "season 0 are specials")
}

func TestEpisodeNamesSkipTheOnesTMDBMadeUp(t *testing.T) {
	got, err := fake(t).EpisodeNames(context.Background(), 9, 1)
	require.NoError(t, err)
	assert.Equal(t, map[int]string{1: "Kartonová zima"}, got)
}

func TestParseRef(t *testing.T) {
	for _, tt := range []struct {
		in     string
		series bool
		id     int
		ok     bool
	}{
		{"https://www.themoviedb.org/tv/66222-mikulasovy-patalie", true, 66222, true},
		{"https://www.themoviedb.org/movie/603-the-matrix?language=cs-CZ", false, 603, true},
		{"themoviedb.org/TV/9/seasons", true, 9, true},
		{" tv/66222 ", true, 66222, true},
		{"movie:603", false, 603, true},
		{"https://www.themoviedb.org/person/287-brad-pitt", false, 0, false},
		{"Pat a Mat", false, 0, false},
	} {
		series, id, err := ParseRef(tt.in)
		assert.Equal(t, tt.ok, err == nil, tt.in)
		if tt.ok {
			assert.Equal(t, tt.series, series, tt.in)
			assert.Equal(t, tt.id, id, tt.in)
		}
	}
}

func TestLookupGivesTheUsualLengthOfAnEpisode(t *testing.T) {
	info, err := fake(t).Lookup(context.Background(), true, 9)
	require.NoError(t, err)
	assert.Equal(t, 11, info.EpisodeMin)
	assert.Equal(t, map[int]int{1: 13, 2: 26}, info.Seasons)
}

func TestMatchIDDoesNotNeedACreatorOrADescription(t *testing.T) {
	c := fake(t) // the series 9 has creators, the film "Píseň moře" has credits; this one has nothing but a name
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search/tv" {
			_, _ = w.Write([]byte(`{"results":[{"id":95860,"name":"Z deníku žáka III.B aneb Edudant a Francimor","original_name":"Z deníku žáka III.B aneb Edudant a Francimor","first_air_date":"1993-01-01"}]}`))
			return
		}
		http.NotFound(w, r) // no credits, no description
	}))
	defer srv.Close()
	c.Base = srv.URL
	q := Query{Series: true, Names: []string{"Edudant a Francimor", "Z deníku žáka III.B aneb Edudant a Francimor"}, Year: 1993}
	_, err := c.Find(context.Background(), q)
	assert.Error(t, err, "Find wants a creator or a description")
	id, err := c.MatchID(context.Background(), q)
	require.NoError(t, err)
	assert.Equal(t, 95860, id)
}

func TestCountryNamesAreCzechAndKeepTheUnknownCodes(t *testing.T) {
	assert.Equal(t, "Česko, Slovensko", CountryNames([]string{"CZ", "SK"}))
	assert.Equal(t, "USA, Velká Británie", CountryNames([]string{"us", "GB", "US"}), "each once, any letter case")
	assert.Equal(t, "Česko, XX", CountryNames([]string{"CZ", "XX"}), "an unknown code stays as it is")
	assert.Empty(t, CountryNames(nil))
}

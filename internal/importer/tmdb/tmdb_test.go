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
			_, _ = w.Write([]byte(`{"created_by":[{"name":"Jan Novák"}]}`))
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

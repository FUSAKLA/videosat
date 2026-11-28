package tmdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDetailsOfAFilmAndOfASeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movie/7":
			w.Write([]byte(`{"runtime":97,"production_countries":[{"iso_3166_1":"CZ"},{"iso_3166_1":"SK"}],"backdrop_path":"/b.jpg","poster_path":"/p.jpg"}`))
		case "/tv/8":
			w.Write([]byte(`{"episode_run_time":[11],"origin_country":["CZ"],"backdrop_path":"","poster_path":"/tp.jpg"}`))
		case "/img":
			w.Write([]byte("PICTURE"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New("key")
	c.Base, c.ImageBase, c.Pause = srv.URL, srv.URL+"/t/p", 0

	d, err := c.Details(context.Background(), 7, false)
	require.NoError(t, err)
	assert.Equal(t, 97, d.Runtime)
	assert.Equal(t, []string{"CZ", "SK"}, d.Countries)
	assert.Equal(t, srv.URL+"/t/p/w1280/b.jpg", d.BackdropURL)
	assert.Equal(t, srv.URL+"/t/p/w780/p.jpg", d.PosterURL)

	d, err = c.Details(context.Background(), 8, true)
	require.NoError(t, err)
	assert.Equal(t, 11, d.Runtime, "the usual length of an episode")
	assert.Equal(t, []string{"CZ"}, d.Countries)
	assert.Empty(t, d.BackdropURL)

	_, err = c.Details(context.Background(), 99, false)
	assert.Error(t, err)

	data, err := c.Download(context.Background(), srv.URL+"/img")
	require.NoError(t, err)
	assert.Equal(t, "PICTURE", string(data))
	_, err = c.Download(context.Background(), srv.URL+"/nope")
	assert.Error(t, err)
}

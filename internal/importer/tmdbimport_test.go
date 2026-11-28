package importer

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

func tmdbServer(t *testing.T) *tmdb.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movie/5":
			w.Write([]byte(`{"runtime":84,"production_countries":[{"iso_3166_1":"CZ"}],"backdrop_path":"/b.jpg"}`))
		case "/t/p/w1280/b.jpg":
			w.Write([]byte("SHARP"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := tmdb.New("key")
	c.Base, c.ImageBase, c.Pause = srv.URL, srv.URL+"/t/p", 0
	return c
}

func TestTMDBPictureAndRuntimeAreUsedAtImport(t *testing.T) {
	p, _ := newTestPipeline(t, &fakeSink{})
	p.tmdb.Store(tmdbServer(t))
	postersDir := filepath.Join(p.cfg.Dir, "posters")
	require.NoError(t, os.MkdirAll(postersDir, 0o755))
	snapshot := filepath.Join(postersDir, "42.jpg")
	require.NoError(t, os.WriteFile(snapshot, []byte("SMALL SNAPSHOT"), 0o644))

	j := job{w: Wanted{Want: prehraj.Want{Name: "Film", Kind: "film"}}, source: sourcePrehraj,
		title: titles.Title{Type: model.TypeFilm, Name: "Film", Meta: &titles.Meta{PosterID: 42}}}
	notes := p.useTMDBDetails(&j, tmdb.Result{ID: 5})
	assert.Empty(t, notes)
	got, err := os.ReadFile(snapshot)
	require.NoError(t, err)
	assert.Equal(t, "SHARP", string(got), "the snapshot of the recording is replaced by the picture of TMDB")
	require.NotNil(t, j.title.RuntimeMin)
	assert.Equal(t, 84, *j.title.RuntimeMin)

	// a length that the recording site gave is not overwritten
	own := 90
	j2 := job{w: j.w, source: sourcePrehraj, title: titles.Title{Type: model.TypeFilm, Name: "Film", RuntimeMin: &own, Meta: &titles.Meta{PosterID: 42}}}
	p.useTMDBDetails(&j2, tmdb.Result{ID: 5})
	assert.Equal(t, 90, *j2.title.RuntimeMin)
}

func TestTMDBDetailsAreSkippedWithoutAMatchOrForDAFilms(t *testing.T) {
	p, _ := newTestPipeline(t, &fakeSink{})
	postersDir := filepath.Join(p.cfg.Dir, "posters")
	require.NoError(t, os.MkdirAll(postersDir, 0o755))
	snapshot := filepath.Join(postersDir, "42.jpg")
	require.NoError(t, os.WriteFile(snapshot, []byte("SMALL"), 0o644))
	j := job{w: Wanted{Want: prehraj.Want{Name: "Film", Kind: "film"}}, source: sourcePrehraj,
		title: titles.Title{Type: model.TypeFilm, Name: "Film", Meta: &titles.Meta{PosterID: 42}}}

	assert.Nil(t, p.useTMDBDetails(&j, tmdb.Result{ID: 5}), "no TMDB key")
	p.tmdb.Store(tmdbServer(t))
	assert.Nil(t, p.useTMDBDetails(&j, tmdb.Result{}), "no sure match")
	j.source = sourceDAFilms
	p.useTMDBDetails(&j, tmdb.Result{ID: 5})
	got, _ := os.ReadFile(snapshot)
	assert.Equal(t, "SMALL", string(got), "the poster of DAFilms is kept")

	// TMDB failing does not stop the import
	j.source = sourcePrehraj
	p.useTMDBDetails(&j, tmdb.Result{ID: 404})
	got, _ = os.ReadFile(snapshot)
	assert.Equal(t, "SMALL", string(got))
}

func TestAutoSourceTriesPrehrajFirstAndFallsBackToDAFilms(t *testing.T) {
	p, _ := newTestPipeline(t, &fakeSink{})
	auto := Wanted{Want: prehraj.Want{Name: "Auto", Kind: "film"}}
	only := Wanted{Want: prehraj.Want{Name: "Jen DAFilms", Kind: "film"}, Source: sourceDAFilms}
	p.route(task{w: auto})
	p.route(task{w: only})
	assert.Len(t, p.phQ, 1, "the automatic source starts at prehraj.to")
	assert.Len(t, p.dafQ, 1, "a title meant for DAFilms goes only there")

	<-p.phQ
	<-p.dafQ // the one meant for DAFilms
	require.True(t, p.fallbackToDAFilms(task{w: auto}))
	got := <-p.dafQ
	assert.True(t, got.fromPrehraj, "DAFilms is the last place to look")
	assert.False(t, p.fallbackToDAFilms(task{w: only}), "a title meant for one source has no fallback")
}

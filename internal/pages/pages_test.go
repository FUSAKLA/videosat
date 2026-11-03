package pages_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"katalog/internal/api"
	"katalog/internal/auth"
	"katalog/internal/catalog"
	"katalog/internal/config"
	"katalog/internal/db"
	"katalog/internal/importer"
	"katalog/internal/media"
	"katalog/internal/model"
	"katalog/internal/pages"
	"katalog/internal/settings"
)

const pin = "1234"

type env struct {
	t     *testing.T
	h     http.Handler
	store *db.Store
	srv   *api.Server
}

func newEnv(t *testing.T) *env { return newEnvWith(t, nil, nil) }

// restarts counts the restarts requested through the settings (reset by every environment).
var restarts atomic.Int32

// newEnvWith builds the environment with the local video storage and the streaming (nil = off).
func newEnvWith(t *testing.T, videos pages.Videos, streamer pages.Streamer) *env {
	return newEnvFull(t, videos, streamer, pin, strings.Repeat("t", 32))
}

// newEnvFull also sets the PIN and the API token ("" = not set yet, the first visit sets the PIN).
func newEnvFull(t *testing.T, videos pages.Videos, streamer pages.Streamer, adminPIN, apiToken string) *env {
	t.Helper()
	restarts.Store(0)
	cfg := &config.Config{DataDir: t.TempDir(), VideoDir: t.TempDir(), AdminPIN: adminPIN, APIToken: apiToken,
		MaxPosterBytes: 1 << 20, MaxPosterPx: 1200, MaxPreviewBytes: 1 << 20, MaxPreviewPx: 480, MaxBackgroundBytes: 2 << 20, MaxBackgroundPx: 1920, MaxBackgroundUploadBytes: 20 << 20}
	require.NoError(t, cfg.EnsureDirs())
	st, err := db.Open(context.Background(), ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mm := media.New(cfg, st)
	az := auth.New(adminPIN, cfg.APIToken)
	srv := api.New(cfg, st, mm, az, fstest.MapFS{"css/catalog.css": {Data: []byte("body{}")}}, "test", log)
	imp, err := importer.New(importer.Options{Dir: t.TempDir(), Wanted: st, Logger: log,
		Sink: &importer.StoreSink{Store: st, Media: mm, Reload: srv.Reload}})
	require.NoError(t, err)
	sm := settings.New(st, *cfg, *cfg, func(*config.Config) {}, func() { restarts.Add(1) })
	srv.SetSettings(sm)
	srv.SetPages(pages.New(pages.Deps{Catalog: srv.Catalog(), Store: st, Media: mm, Auth: az, Cfg: cfg, Reload: srv.Reload, Version: "test", Log: log, Importer: imp, Videos: videos, Streamer: streamer, Settings: sm}))
	require.NoError(t, srv.Reload(context.Background()))
	return &env{t: t, h: srv.Handler(), store: st, srv: srv}
}

func (e *env) get(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func ptr[T any](v T) *T { return &v }

func (e *env) seed(titles ...model.TitleInput) {
	for _, t := range titles {
		_, err := e.store.CreateTitle(context.Background(), t)
		require.NoError(e.t, err)
	}
	require.NoError(e.t, e.srv.Reload(context.Background()))
}

func film(name, u string, runtime int, tags ...string) model.TitleInput {
	return model.TitleInput{Type: "film", Name: name, URL: ptr(u), RuntimeMin: ptr(runtime), AudioLang: ptr("cs"), Tags: tags}
}

func series(name string, eps ...model.EpisodeInput) model.TitleInput {
	return model.TitleInput{Type: "series", Name: name, Seasons: []model.SeasonInput{{Number: ptr(1), Episodes: eps}, {Number: ptr(2), Episodes: []model.EpisodeInput{{URL: "https://example.org/" + name + "-s2e1", RuntimeMin: ptr(30)}}}}}
}

func ep(u string, runtime int) model.EpisodeInput {
	return model.EpisodeInput{URL: u, RuntimeMin: ptr(runtime), Name: ptr("Díl " + u[len(u)-1:])}
}

func TestTemplatesParseAndEmptyCatalog(t *testing.T) {
	e := newEnv(t)
	w := e.get("/")
	require.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), "Katalog je zatím prázdný")
	assert.NotContains(t, w.Body.String(), "preview.js", "without GIF previews the preview script is not loaded")
	assert.Contains(t, w.Body.String(), "suggest.js")
}

func TestCatalogRendersTilesWithPlayLinks(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Ukázkový film", "https://example.org/film", 84, "pohádky"),
		series("Ukázkový seriál", ep("https://example.org/s1e1", 11), ep("https://example.org/s1e2", 12)))
	body := e.get("/").Body.String()
	assert.Contains(t, body, "Ukázkový film")
	assert.Regexp(t, `href="/play\?t=\d+"`, body, "the ▶ of a film goes through /play, which counts the play")
	assert.Regexp(t, `href="/play\?s=\d+"`, body, "the ▶ of a series continues where the viewer was")
	assert.NotContains(t, body, `class="len"`, "no runtime badge over the picture")
	assert.Contains(t, body, `<b>Film</b><span>· 84 min</span>`, "the kind and the length are in the strip at the bottom of the picture")
	assert.Contains(t, body, `<b>Seriál</b><span>· 3 díly</span>`, "and the kind and the episodes of a series")
	assert.Contains(t, body, "2 řady", "the one line under the name has the rest")
	assert.NotContains(t, body, "přehraj.to", "the source is not shown on a tile")
	assert.Contains(t, body, "Strana 1 / 1")
	assert.Contains(t, body, `class="btn is-disabled"`, "a disabled pager button stays in place")
}

func TestCatalogFiltersViaURL(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Krátký", "https://example.org/a", 10, "x"), film("Dlouhý", "https://example.org/b", 90))
	body := e.get("/?dur=short").Body.String()
	assert.Contains(t, body, "Krátký")
	assert.NotContains(t, body, "Dlouhý")
	assert.NotContains(t, body, ">Filmy<", "there is no type filter in the UI")
	assert.Contains(t, body, "btn-reset", "the Reset filters button")

	none := e.get("/?type=video").Body.String()
	assert.Contains(t, none, "Nic nenalezeno")
}

func TestCatalogPaginatesByGridSize(t *testing.T) {
	e := newEnv(t)
	per := pages.GridCols * pages.GridRows
	var all []model.TitleInput
	for i := 0; i < per+3; i++ {
		name := fmt.Sprintf("Film %02d", i)
		all = append(all, film(name, fmt.Sprintf("https://example.org/f%d", i), 80))
	}
	e.seed(all...)
	p1 := e.get("/").Body.String()
	assert.Contains(t, p1, "Strana 1 / 2")
	assert.Contains(t, p1, fmt.Sprintf("Film %02d", per-1))
	assert.NotContains(t, p1, fmt.Sprintf("Film %02d", per))
	assert.Contains(t, p1, `href="/?page=2"`)

	p2 := e.get("/?page=2").Body.String()
	assert.Contains(t, p2, fmt.Sprintf("Film %02d", per))
	assert.Contains(t, p2, "Strana 2 / 2")
	assert.Contains(t, e.get("/?page=99").Body.String(), "Strana 2 / 2", "the page is clamped to the last one")
}

func TestCatalogHasAdminLink(t *testing.T) {
	assert.Contains(t, newEnv(t).get("/").Body.String(), `href="/admin/"`)
}

func TestCatalogSearchKeepsFiltersAndFindsWithoutDiacritics(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Zvířátka", "https://example.org/a", 10, "pohádky"), film("Auta", "https://example.org/b", 10))
	body := e.get("/?q=zvirat&type=film").Body.String()
	assert.Contains(t, body, "Zvířátka")
	assert.NotContains(t, body, "Auta")
	assert.Contains(t, body, `name="q" value="zvirat"`, "the searched text stays in the field")
	assert.Contains(t, body, `<input type="hidden" name="type" value="film">`, "the search keeps the other filters")
	assert.Contains(t, e.get("/?q=nic-takoveho").Body.String(), "Nic nenalezeno")
}

func TestCatalogListViewAndToggle(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Film A", "https://example.org/a", 10))
	tiles := e.get("/").Body.String()
	assert.Contains(t, tiles, `class="grid `)
	assert.Contains(t, tiles, `href="/?view=list"`, "the switch to the list")

	list := e.get("/?view=list").Body.String()
	assert.Contains(t, list, `<main class="list clist rows-`)
	assert.Contains(t, list, "li-name")
	assert.Contains(t, list, `href="/?dur=short&amp;view=list"`, "filters keep the view")
	assert.Contains(t, list, "view%3Dlist", "the detail link carries the view in from")
}

func TestPickerTogglesTagsInURL(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "pohádky", "zvířátka"))
	from := url.QueryEscape("tag=pohádky")
	body := e.get("/pick.html?kind=tag&from=" + from).Body.String()
	assert.Regexp(t, `chip is-on"><span class="chip-label">pohádky`, body, "the selected tag has a ✓ and a filled background")
	assert.Contains(t, body, "zvířátka")
	// Done goes back to the catalog with everything selected and page 1
	assert.Contains(t, body, `href="/?tag=poh%C3%A1dky"`)

	toggled := e.get("/pick.html?kind=tag&s=1&sel=pohádky&sel=zvířátka&from=" + from).Body.String()
	assert.Contains(t, toggled, `href="/?tag=poh%C3%A1dky&amp;tag=zv%C3%AD%C5%99%C3%A1tka"`)
	cleared := e.get("/pick.html?kind=tag&s=1&from=" + from).Body.String()
	assert.NotContains(t, cleared, "is-on")
}

func TestPickerLanguageIsSingleChoice(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10))
	body := e.get("/pick.html?kind=lang&s=1&sel=cs").Body.String()
	assert.Contains(t, body, "Čeština")
	assert.Contains(t, body, `<h1>Jazyk</h1>`)
}

func TestFilmDetailHasPlayLinkAndBackLink(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Film", "https://example.org/film", 84))
	id := e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID
	body := e.get("/title.html?id=" + itoa(id) + "&from=" + url.QueryEscape("type=film&page=2")).Body.String()
	assert.Contains(t, body, `class="btn primary" href="/play?t=`+itoa(id)+`"`)
	assert.Contains(t, body, `rel="noopener noreferrer"`)
	assert.Contains(t, body, `href="/?page=2&amp;type=film"`, "Back is a link to the catalog, not history.back")
	assert.Equal(t, 404, e.get("/title.html?id=999").Code)
}

func TestSeriesDetailSeasonsEpisodesAndDurationFilter(t *testing.T) {
	e := newEnv(t)
	e.seed(series("Seriál", ep("https://example.org/e1", 11), ep("https://example.org/e2", 45), model.EpisodeInput{URL: "https://example.org/e3"}))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)

	body := e.get("/title.html?id=" + id).Body.String()
	assert.Contains(t, body, "1. řada")
	assert.Contains(t, body, "2. řada")
	assert.Contains(t, body, `href="/play?e=1"`, "an episode goes through /play, which remembers it")
	assert.Contains(t, body, "Díl 3", "an episode without a name gets the default")
	assert.Contains(t, body, "Všechny řady", "all seasons are the default")
	assert.Contains(t, body, `<h2 class="shead">2. řada`, "the seasons are one under another, each with its own heading")
	assert.Contains(t, body, "1. díl · 11 min", "the caption of an episode is its number and length")
	assert.Contains(t, body, "Přehrát · Díl 1", "nothing was played: the head offers the first episode")

	short := e.get("/title.html?id=" + id + "&dur=short").Body.String()
	assert.Contains(t, short, `/play?e=1"`)
	assert.NotContains(t, short, `/play?e=2"`)
	assert.NotContains(t, short, `/play?e=3"`, "episodes without a runtime are not shown under the filter")

	s2 := e.get("/title.html?id=" + id + "&season=2").Body.String()
	assert.Contains(t, s2, `/play?e=4"`)
	assert.NotContains(t, s2, `class="card-link" href="/play?e=1"`, "only the episodes of the season are tiles (the head button still offers the first one)")
}

func TestSeriesEpisodesPaginateByTileGrid(t *testing.T) {
	e := newEnv(t)
	per := pages.EpisodeCols * pages.EpisodeRows
	var eps []model.EpisodeInput
	for i := 0; i < per+2; i++ {
		eps = append(eps, model.EpisodeInput{URL: fmt.Sprintf("https://example.org/p%02d", i), RuntimeMin: ptr(10)})
	}
	e.seed(series("Dlouhý seriál", eps...))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	assert.Contains(t, e.get("/title.html?id="+id+"&season=1").Body.String(), "Strana 1 / 2")
	p2 := e.get("/title.html?id=" + id + "&season=1&page=2").Body.String()
	assert.Contains(t, p2, fmt.Sprintf(`/play?e=%d"`, per+1))
	assert.NotContains(t, p2, `class="card-link" href="/play?e=1"`)

	// all seasons of a series with more of them: one under another, the first episodes and a link to the whole season
	all := e.get("/title.html?id=" + id).Body.String()
	assert.Contains(t, all, `<h2 class="shead">1. řada`)
	assert.Contains(t, all, "Zobrazit všech 16 epizod", "a long season shows only the first episodes")
	assert.Contains(t, all, `href="/title.html?id=`+id+`&amp;season=1"`, "and the link to the whole season")
	assert.NotContains(t, all, "Strana 1 / ", "no pager in this view")
}

func TestEpisodesAreTilesWithPreviewAndSeriesPosterFallback(t *testing.T) {
	e := newEnv(t)
	for _, f := range []struct{ name, kind string }{{"ep.jpg", "poster"}, {"series.jpg", "poster"}, {"ep.gif", "preview"}} {
		_ = f
	}
	ctx := context.Background()
	mustMedia := func(file, kind string) {
		require.NoError(t, e.store.AddMedia(ctx, model.MediaFile{File: file, Kind: kind, Bytes: 1, Width: 1, Height: 1}))
	}
	mustMedia("1111111111111111.jpg", "poster")
	mustMedia("2222222222222222.jpg", "poster")
	mustMedia("3333333333333333.gif", "preview")
	s := series("Seriál s obrázky",
		model.EpisodeInput{URL: "https://example.org/own", PosterFile: ptr("1111111111111111.jpg"), PreviewFile: ptr("3333333333333333.gif")},
		model.EpisodeInput{URL: "https://example.org/fallback"})
	s.PosterFile = ptr("2222222222222222.jpg")
	e.seed(s)
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)

	body := e.get("/title.html?id=" + id).Body.String()
	assert.Contains(t, body, `src="/media/1111111111111111.jpg"`, "the episode's own image")
	assert.Contains(t, body, `src="/media/2222222222222222.jpg"`, "an episode without an image uses the series image")
	assert.Contains(t, body, `data-preview="/media/3333333333333333.gif"`)
	assert.Contains(t, body, `<script src="/js/preview.js">`)

	list := e.get("/title.html?id=" + id + "&view=list").Body.String()
	assert.Contains(t, list, `<main class="list rows-`)
	assert.Contains(t, list, `href="/play?e=1"`)
	assert.Contains(t, list, `view=list`, "the switch keeps the view")
}

func TestThemeAndBackgroundFromSettings(t *testing.T) {
	e := newEnv(t)
	assert.Contains(t, e.get("/").Body.String(), `data-theme="dark"`)
	assert.Empty(t, strings.TrimSpace(e.get("/bg.css").Body.String()))

	require.NoError(t, e.store.SetTheme(context.Background(), "light"))
	require.NoError(t, e.srv.Reload(context.Background()))
	assert.Contains(t, e.get("/").Body.String(), `data-theme="light"`)
}

func TestNoInlineScriptsOrStylesInPages(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10))
	for _, path := range []string{"/", "/pick.html?kind=tag", "/title.html?id=1", "/admin/login"} {
		body := e.get(path).Body.String()
		assert.NotRegexp(t, `<script>`, body, path)
		assert.NotRegexp(t, `<style`, body, path)
		assert.NotRegexp(t, `\sstyle="`, body, path)
		assert.NotRegexp(t, `\son[a-z]+="`, body, path)
	}
}

// ---- administrace ----

var csrfRe = regexp.MustCompile(`name="_csrf" value="([0-9a-f]+)"`)

type admin struct {
	*env
	cookie *http.Cookie
	csrf   string
}

func (e *env) login() *admin {
	e.t.Helper()
	r := httptest.NewRequest("POST", "/admin/login", strings.NewReader(url.Values{"pin": {pin}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	require.Equal(e.t, 303, w.Code)
	a := &admin{env: e, cookie: w.Result().Cookies()[0]}
	m := csrfRe.FindStringSubmatch(e.get("/admin/titles", a.cookie).Body.String())
	require.Len(e.t, m, 2)
	a.csrf = m[1]
	return a
}

func (a *admin) post(path string, form url.Values) *httptest.ResponseRecorder {
	if form.Get("_csrf") == "" {
		form.Set("_csrf", a.csrf)
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(a.cookie)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

func (a *admin) getPage(path string) *httptest.ResponseRecorder { return a.get(path, a.cookie) }

func TestAdminRequiresLogin(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/admin/titles", "/admin/settings", "/admin/importer", "/admin/importer/state.json"} {
		w := e.get(p)
		assert.Equal(t, 303, w.Code, p)
		assert.Equal(t, "/admin/login", w.Header().Get("Location"))
	}
}

func TestAdminLoginWrongPin(t *testing.T) {
	e := newEnv(t)
	r := httptest.NewRequest("POST", "/admin/login", strings.NewReader("pin=nope"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	assert.Equal(t, 401, w.Code)
	assert.Contains(t, w.Body.String(), "Nesprávný PIN")
}

func TestAdminPostWithoutCSRFRejected(t *testing.T) {
	a := newEnv(t).login()
	w := a.post("/admin/titles", url.Values{"_csrf": {"bad"}, "type": {"film"}, "name": {"X"}, "url": {"https://x.org/1"}})
	assert.Equal(t, 403, w.Code)
	assert.Empty(t, a.srv.Catalog().Snapshot().List(catalogQuery()))
}

func TestAdminCreateFilmAndDuplicateShowsExisting(t *testing.T) {
	a := newEnv(t).login()
	form := url.Values{"type": {"film"}, "name": {"Film"}, "url": {"https://example.org/f"}, "runtime_min": {"80"}, "tags": {"Pohádky, před spaním"}, "audio_lang": {"cs"}}
	w := a.post("/admin/titles", form)
	require.Equal(t, 303, w.Code, w.Body.String())
	assert.Regexp(t, `^/admin/titles/\d+\?ok=`, w.Header().Get("Location"))
	items := a.srv.Catalog().Snapshot().List(catalogQuery())
	require.Len(t, items, 1)
	assert.Equal(t, []string{"pohádky", "před spaním"}, items[0].Tags)

	dup := a.post("/admin/titles", form)
	assert.Equal(t, 400, dup.Code)
	assert.Contains(t, dup.Body.String(), "Tento odkaz už v katalogu je: Film")
	assert.Contains(t, dup.Body.String(), "Otevřít existující")
	assert.Contains(t, dup.Body.String(), `value="Film"`, "the form keeps the entered values")
}

func TestAdminValidationErrorsAreCzechPerField(t *testing.T) {
	a := newEnv(t).login()
	w := a.post("/admin/titles", url.Values{"type": {"film"}, "name": {"F"}, "url": {"https://example.org/f"}, "runtime_min": {"700"}, "year": {"abc"}})
	assert.Equal(t, 400, w.Code)
	assert.Contains(t, w.Body.String(), "musí být 1–600")
	assert.Contains(t, w.Body.String(), "musí být celé číslo")
}

func TestAdminSeriesSeasonsEpisodesAndBulk(t *testing.T) {
	a := newEnv(t).login()
	w := a.post("/admin/titles", url.Values{"type": {"series"}, "name": {"Seriál"}})
	require.Equal(t, 303, w.Code, w.Body.String())
	titleID := regexp.MustCompile(`/admin/titles/(\d+)`).FindStringSubmatch(w.Header().Get("Location"))[1]

	w = a.post("/admin/titles/"+titleID+"/seasons", url.Values{})
	require.Equal(t, 303, w.Code)
	page := a.getPage("/admin/titles/" + titleID).Body.String()
	seasonID := regexp.MustCompile(`id="season-(\d+)"`).FindStringSubmatch(page)[1]

	lines := "https://example.org/a ; První ; 11 min\nhttps://example.org/b\nhttps://example.org/a\nhttps://example.org/c ; Špatná ; abc\nnot a url"
	prev := a.post("/admin/seasons/"+seasonID+"/episodes", url.Values{"lines": {lines}, "step": {"preview"}})
	require.Equal(t, 200, prev.Code)
	body := prev.Body.String()
	assert.Contains(t, body, "duplicita v zadání")
	assert.Contains(t, body, "délka musí být číslo minut")
	assert.Contains(t, body, "url: musí být adresa http nebo https")
	assert.Empty(t, a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes, "the preview wrote nothing")

	bad := a.post("/admin/seasons/"+seasonID+"/episodes", url.Values{"lines": {lines}, "step": {"save"}})
	assert.Equal(t, 200, bad.Code)
	assert.Contains(t, bad.Body.String(), "Nic nebylo uloženo")

	good := "https://example.org/a ; První ; 11 min\nhttps://example.org/b\n\nhttps://example.org/c ; Třetí ; 12"
	ok := a.post("/admin/seasons/"+seasonID+"/episodes", url.Values{"lines": {good}, "step": {"save"}})
	require.Equal(t, 303, ok.Code, ok.Body.String())
	eps := a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes
	require.Len(t, eps, 3)
	assert.Equal(t, []int{1, 2, 3}, []int{eps[0].Number, eps[1].Number, eps[2].Number}, "numbering is filled in")

	dupe := a.post("/admin/seasons/"+seasonID+"/episodes", url.Values{"lines": {"https://example.org/a\nhttps://example.org/new"}, "step": {"preview"}})
	assert.Contains(t, dupe.Body.String(), "duplicita v databázi")
	skipped := a.post("/admin/seasons/"+seasonID+"/episodes", url.Values{"lines": {"https://example.org/a\nhttps://example.org/new"}, "step": {"skip"}})
	assert.Equal(t, 303, skipped.Code)
	assert.Len(t, a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes, 4)

	// ↓ swaps the order, deleting requires a confirmation
	first := eps[0].ID
	a.post("/admin/episodes/"+itoa(first), url.Values{"action": {"down"}, "name": {"První"}, "url": {"https://example.org/a"}, "runtime_min": {"11"}})
	assert.Equal(t, "https://example.org/b", a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes[0].URL)
	conf := a.getPage("/admin/episodes/" + itoa(first) + "/delete")
	assert.Contains(t, conf.Body.String(), "Opravdu smazat epizodu")
	assert.Equal(t, 303, a.post("/admin/episodes/"+itoa(first)+"/delete", url.Values{}).Code)
	assert.Len(t, a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes, 3)

	epPage := a.getPage("/admin/titles/" + titleID).Body.String()
	assert.Contains(t, epPage, `class="imgpick"`, "episode images are chosen from thumbnails")
	assert.Contains(t, epPage, `name="poster_`+itoa(cur0ID(a))+`"`)

	// the whole season is saved from one form; ↓ saves everything first and then moves that episode
	cur := a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes
	form := url.Values{"action": {"down:" + itoa(cur[0].ID)}}
	for i, ep := range cur {
		id := itoa(ep.ID)
		form.Add("ep", id)
		form.Set("name_"+id, "Díl "+itoa(int64(i)+10))
		form.Set("url_"+id, ep.URL)
		form.Set("runtime_"+id, "7")
	}
	saved := a.post("/admin/seasons/"+seasonID+"/episodes/save", form)
	require.Equal(t, 303, saved.Code, saved.Body.String())
	after := a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes
	require.Len(t, after, 3)
	assert.Equal(t, cur[1].URL, after[0].URL, "moved down")
	assert.Equal(t, cur[0].URL, after[1].URL)
	assert.Equal(t, "Díl 10", *after[1].Name, "every row is saved, not just the moved one")
	assert.Equal(t, "Díl 11", *after[0].Name)

	form.Set("runtime_"+itoa(cur[2].ID), "x")
	form.Set("action", "save")
	badSave := a.post("/admin/seasons/"+seasonID+"/episodes/save", form)
	assert.Contains(t, badSave.Header().Get("Location"), "err=")
}

func TestAdminDeleteTitleNeedsConfirmation(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Smazat", "https://example.org/x", 10))
	a := e.login()
	id := itoa(a.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	assert.Contains(t, a.getPage("/admin/titles/"+id+"/delete").Body.String(), "Opravdu smazat titul")
	assert.Len(t, a.srv.Catalog().Snapshot().List(catalogQuery()), 1, "GET of the confirmation deletes nothing")
	assert.Equal(t, 303, a.post("/admin/titles/"+id+"/delete", url.Values{}).Code)
	assert.Empty(t, a.srv.Catalog().Snapshot().List(catalogQuery()))
}

func TestAdminTagsAreAddedToSeveralTitlesAndRemovedByTheirBadge(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "jedna"), film("B", "https://example.org/b", 10, "dva"))
	a := e.login()
	require.Equal(t, 303, a.post("/admin/tags/add", url.Values{"title": {"1", "2"}, "tag": {" Nový Štítek "}}).Code)
	assert.Len(t, a.srv.Catalog().Snapshot().List(catalogQueryTag("nový štítek")), 2, "a new tag, normalized, on both titles")
	require.Equal(t, 303, a.post("/admin/tags/add", url.Values{"title": {"1"}, "tag": {"dva"}}).Code)
	assert.Len(t, a.srv.Catalog().Snapshot().List(catalogQueryTag("dva")), 2, "an existing tag")

	require.Equal(t, 303, a.post("/admin/tags/remove", url.Values{"remove": {"1|jedna"}}).Code)
	assert.Empty(t, a.srv.Catalog().Snapshot().List(catalogQueryTag("jedna")))
	tags, err := e.store.ListTags(context.Background())
	require.NoError(t, err)
	for _, tg := range tags {
		assert.NotEqual(t, "jedna", tg.Name, "a tag nobody has is gone")
	}
}

func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, nil))
	return buf.Bytes()
}

func (a *admin) postMultipart(path string, fields map[string]string, fileField string, content []byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("_csrf", a.csrf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile(fileField, "x.jpg")
	_, _ = fw.Write(content)
	_ = mw.Close()
	r := httptest.NewRequest("POST", path, &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.AddCookie(a.cookie)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

func TestAdminMediaUploadedBackgroundIsUsedImmediatelyButPosterIsNot(t *testing.T) {
	a := newEnv(t).login()
	require.Equal(t, 303, a.postMultipart("/admin/media", map[string]string{"kind": "poster"}, "file", jpegBytes(t, 1200, 800)).Code)
	assert.NotContains(t, a.get("/").Body.String(), `class="has-bg"`, "a poster is not a background")

	require.Equal(t, 303, a.postMultipart("/admin/media", map[string]string{"kind": "background"}, "file", jpegBytes(t, 1920, 1080)).Code)
	assert.Contains(t, a.get("/").Body.String(), `class="has-bg"`, "the uploaded background is switched on right away")
}

func TestAdminMediaUploadBackgroundAndThemeAppearInCatalog(t *testing.T) {
	a := newEnv(t).login()
	w := a.postMultipart("/admin/media", map[string]string{"kind": "background"}, "file", jpegBytes(t, 1920, 1080))
	require.Equal(t, 303, w.Code, w.Body.String())
	assert.Contains(t, w.Header().Get("Location"), "ok=")

	big := a.postMultipart("/admin/media", map[string]string{"kind": "background"}, "file", jpegBytes(t, 2500, 1500))
	assert.Contains(t, big.Header().Get("Location"), "ok=", "a large background gets shrunk")

	items, err := a.store.ListMedia(context.Background())
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, 303, a.post("/admin/background", url.Values{"file": {items[0].File}}).Code)

	catalog := a.get("/").Body.String()
	assert.Contains(t, catalog, `class="has-bg"`)
	assert.Contains(t, a.get("/bg.css").Body.String(), "/media/"+items[0].File)

	assert.Equal(t, 303, a.post("/admin/settings", url.Values{"theme": {"light"}}).Code)
	assert.Contains(t, a.get("/").Body.String(), `data-theme="light"`)

	// a background in use cannot be deleted
	del := a.post("/admin/media/"+items[0].File+"/delete", url.Values{})
	assert.Contains(t, del.Header().Get("Location"), "err=")
}

func TestAdminTitleFormUploadsPoster(t *testing.T) {
	a := newEnv(t).login()
	w := a.postMultipart("/admin/titles", map[string]string{"type": "film", "name": "S obrázkem", "url": "https://example.org/p", "runtime_min": "5"}, "poster_upload", jpegBytes(t, 100, 60))
	require.Equal(t, 303, w.Code, w.Body.String())
	it := a.srv.Catalog().Snapshot().List(catalogQuery())[0]
	require.NotNil(t, it.PosterFile)
	assert.Contains(t, a.get("/").Body.String(), "/media/"+*it.PosterFile)
}

func TestSeasonChipsAllSeasonsAndFilter(t *testing.T) {
	e := newEnv(t)
	e.seed(series("Seriál", ep("https://example.org/e1", 11)))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	all := e.get("/title.html?id=" + id).Body.String()
	assert.Contains(t, all, `/play?e=1"`)
	assert.Contains(t, all, `/play?e=2"`, "the default view has the episodes of all seasons")
	one := e.get("/title.html?id=" + id + "&season=1").Body.String()
	assert.Contains(t, one, `/play?e=1"`)
	assert.NotContains(t, one, `/play?e=2"`, "a filter on one season")
}

func TestSeriesPageShowsCsfdLinkAndBackButton(t *testing.T) {
	e := newEnv(t)
	s := series("Seriál", ep("https://example.org/e1", 11))
	s.CsfdPercent, s.CsfdURL = ptr(78), ptr("https://www.csfd.cz/film/1")
	e.seed(s)
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	body := e.get("/title.html?id=" + id + "&from=" + url.QueryEscape("type=series")).Body.String()
	assert.Contains(t, body, `href="https://www.csfd.cz/film/1"`)
	assert.Contains(t, body, "78 %")
	assert.NotContains(t, body, "crumbs", "there is no breadcrumb navigation in the UI")
	assert.Contains(t, body, `class="btn back" href="/?type=series">Zpět</a>`)
}

func TestCatalogShowsCountAndTagChips(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "drama", "komedie"), film("B", "https://example.org/b", 10, "drama"), film("C", "https://example.org/c", 10))
	body := e.get("/").Body.String()
	assert.Contains(t, body, "3 položky")
	assert.Contains(t, body, ">drama</a>")
	assert.Contains(t, body, ">komedie</a>")

	filtered := e.get("/?tag=drama").Body.String()
	assert.Contains(t, filtered, "2 položky")
	assert.Regexp(t, `is-on filter" href="/">drama`, filtered, "the selected tag is on")
	assert.Contains(t, filtered, `href="/?tag=drama&amp;tag=komedie"`, "another tag is added (AND)")
	assert.Contains(t, filtered, `href="/"`, "an active tag can be turned off")
}

func TestManyTagsOfferPickerForTheRest(t *testing.T) {
	e := newEnv(t)
	var tags []string
	for i := 0; i < 40; i++ {
		tags = append(tags, fmt.Sprintf("štítek%02d", i))
	}
	for i := 0; i < len(tags); i += 10 {
		e.seed(film(fmt.Sprintf("F%d", i), fmt.Sprintf("https://example.org/f%d", i), 10, tags[i:i+10]...))
	}
	body := e.get("/").Body.String()
	assert.Contains(t, body, "Další ▸")
	assert.NotContains(t, body, ">štítek39<", "tags over the chip limit appear only in the picker")
}

func TestSearchBarOnTitlePages(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10))
	body := e.get("/title.html?id=1").Body.String()
	assert.Contains(t, body, `<form class="search" method="get" action="/"`)
}

func TestScrollModeShowsEverythingWithoutPager(t *testing.T) {
	e := newEnv(t)
	per := pages.GridCols * pages.GridRows
	var all []model.TitleInput
	for i := 0; i < per+4; i++ {
		all = append(all, film(fmt.Sprintf("Film %02d", i), fmt.Sprintf("https://example.org/f%d", i), 80))
	}
	e.seed(all...)
	assert.Contains(t, e.get("/").Body.String(), "Strana 1 / 2", "pages are the default")

	require.NoError(t, e.store.SetPaging(context.Background(), "scroll"))
	require.NoError(t, e.srv.Reload(context.Background()))
	body := e.get("/").Body.String()
	assert.Contains(t, body, `data-paging="scroll"`)
	assert.Contains(t, body, fmt.Sprintf("Film %02d", per+3), "all items on one page")
	assert.NotContains(t, body, "Strana ")
	assert.NotContains(t, body, "Předchozí")
}

func TestAdminSettingsSavePaging(t *testing.T) {
	a := newEnv(t).login()
	assert.Equal(t, 303, a.post("/admin/settings", url.Values{"theme": {"dark"}, "paging": {"scroll"}}).Code)
	assert.Equal(t, "scroll", a.srv.Catalog().Settings().Paging)
}

func TestFilmDetailHasBackButton(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Film", "https://example.org/film", 84))
	body := e.get("/title.html?id=1&from=" + url.QueryEscape("tag=drama")).Body.String()
	assert.Contains(t, body, `class="btn back" href="/?tag=drama">Zpět</a>`, "Back returns to the catalog with the same filters")
}

func TestResetFiltersIsIconButton(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "x"))
	body := e.get("/?dur=short").Body.String()
	assert.Contains(t, body, `class="btn icon btn-reset" href="/" title="Zrušit filtry" aria-label="Zrušit filtry">✕</a>`)
	assert.NotContains(t, e.get("/").Body.String(), `href="/" title="Zrušit filtry"`, "without filters there is only an invisible placeholder")
}

func TestEpisodesOnlyInSearchAndAfterTitles(t *testing.T) {
	e := newEnv(t)
	e.seed(series("Přípoj a spol",
		model.EpisodeInput{URL: "https://example.org/ep-pripoj", Name: ptr("Přípoj"), RuntimeMin: ptr(11)},
		model.EpisodeInput{URL: "https://example.org/ep-jiny", Name: ptr("Jiný díl"), RuntimeMin: ptr(12)}),
		film("Přípojka", "https://example.org/film", 80))

	def := e.get("/").Body.String()
	assert.NotContains(t, def, "ep-pripoj", "the default catalog does not show individual episodes")
	assert.Contains(t, def, "2 položky")

	res := e.get("/?q=pripoj").Body.String()
	assert.Contains(t, res, "3 položky", "dva tituly a jedna epizoda")
	iFilm, iSeries, iEp := strings.Index(res, "Přípojka"), strings.Index(res, "Přípoj a spol"), strings.Index(res, "/play?e=1")
	require.True(t, iFilm > 0 && iSeries > 0 && iEp > 0, res)
	assert.Less(t, iSeries, iEp, "the series is before its episode")
	assert.Less(t, iFilm, iEp, "titles are before episodes")
	assert.Contains(t, res, "Díl · Přípoj a spol")
	assert.Contains(t, res, `rel="noopener noreferrer" aria-label="Přehrát Přípoj"`)
	assert.NotContains(t, res, "ep-jiny", "an episode that was not found is not shown")

	assert.Contains(t, e.get("/?q=jiny").Body.String(), "1 položka", "only an episode: \"Nothing found\" is not reported")
}

func TestSeriesTileIsMarkedAsWholeSeries(t *testing.T) {
	e := newEnv(t)
	e.seed(series("Seriál", ep("https://example.org/e1", 11), ep("https://example.org/e2", 12)), film("Film", "https://example.org/f", 80))
	body := e.get("/").Body.String()
	assert.Equal(t, 2, strings.Count(body, `class="strip"`), "every tile has the strip with its kind")
	assert.Contains(t, body, `<b>Seriál</b><span>· 3 díly</span>`, "the strip says it is a whole series with the episode count")
	assert.Contains(t, body, "2 řady", "the seasons are in the line under the name")
}

func TestSourceIsOnlyInTheDetail(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Z DAFilms", "https://dafilms.cz/junior/film/1-x", 80), film("Z přehraj.to", "https://prehraj.to/video/abc123def4567890", 80),
		film("Jiný zdroj", "https://example.org/f", 80),
		model.TitleInput{Type: "series", Name: "Seriál z PH", Seasons: []model.SeasonInput{{Number: ptr(1), Episodes: []model.EpisodeInput{{URL: "https://prehraj.to/x/aaaaaaaaaaaaaaaa", RuntimeMin: ptr(10)}}}}})

	body := e.get("/").Body.String()
	assert.NotContains(t, body, `class="src `, "the source is not shown on a tile")
	list := e.get("/?view=list").Body.String()
	assert.NotContains(t, list, `class="src `, "nor in the list")
	assert.NotContains(t, list, "Zdroj", "and the list has no column of it")

	detail := e.get("/title.html?id=1").Body.String()
	assert.Contains(t, detail, `class="src src-dafilms src-full" title="DAFilms">DAFilms</span>`, "the detail has the full name of the source")
	ph := e.get("/title.html?id=2").Body.String()
	assert.Contains(t, ph, `src-prehrajto src-full" title="přehraj.to">`)
	assert.Contains(t, ph, "přehraj.to</span>")
}

func TestSearchHistoryRecordsOnlySuccessfulFirstPageSearches(t *testing.T) {
	e := newEnv(t)
	per := pages.GridCols * pages.GridRows
	var all []model.TitleInput
	for i := 0; i < per+2; i++ {
		all = append(all, film(fmt.Sprintf("Pavouk %02d", i), fmt.Sprintf("https://example.org/p%d", i), 80))
	}
	e.seed(all...)
	recent := func() []string {
		items, err := e.store.RecentSearches(context.Background(), 10)
		require.NoError(t, err)
		return items
	}
	e.get("/")                           // no search
	e.get("/?q=nic-takoveho-neexistuje") // no results
	assert.Empty(t, recent())

	e.get("/?q=pavouk")
	e.get("/?q=pavouk&page=2") // paging is not recorded
	assert.Equal(t, []string{"pavouk"}, recent())
}

func TestResetFilterButtonIsLeftOfFilters(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "x"))
	body := e.get("/?dur=short").Body.String()
	iReset, iFirst := strings.Index(body, "btn-reset"), strings.Index(body, ">do 30 min<")
	require.True(t, iReset > 0 && iFirst > 0)
	assert.Less(t, iReset, iFirst, "the ✕ is on the left before the filters")
}

func TestTagChipsAreStableWhenFiltersChange(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "drama", "komedie"), film("B", "https://example.org/b", 90, "drama", "krimi"), film("C", "https://example.org/c", 90, "komedie"))
	chips := func(path string) []string {
		body := e.get(path).Body.String()
		var out []string
		for _, tag := range []string{"drama", "komedie", "krimi"} {
			if i := strings.Index(body, ">"+tag+"</"); i >= 0 {
				out = append(out, fmt.Sprintf("%04d:%s", i, tag))
			}
		}
		sort.Strings(out)
		var names []string
		for _, o := range out {
			names = append(names, o[5:])
		}
		return names
	}
	base := chips("/")
	assert.Equal(t, []string{"drama", "komedie", "krimi"}, base, "sorted by name")
	assert.Equal(t, base, chips("/?dur=short"), "a duration filter changes neither the set nor the order of chips")
	assert.Equal(t, base, chips("/?tag=drama"), "nor does selecting a tag")
	// a tag without results is dimmed and does nothing
	assert.Contains(t, e.get("/?dur=short").Body.String(), `<span class="btn is-disabled filter" aria-disabled="true">krimi</span>`)
}

func TestResetFilterIsAlwaysVisibleButInertWithoutFilters(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "x"))
	assert.Contains(t, e.get("/").Body.String(), `<span class="btn is-disabled icon btn-reset" aria-disabled="true">✕</span>`, "greyed out and not clickable without a filter")
	assert.Contains(t, e.get("/?dur=short").Body.String(), `class="btn icon btn-reset" href="/" title="Zrušit filtry" aria-label="Zrušit filtry">✕</a>`)
}

func TestAdminImporterPageSavesEditsAndRemovesWantedTitles(t *testing.T) {
	a := newEnv(t).login()
	page := a.getPage("/admin/importer")
	require.Equal(t, 200, page.Code)
	assert.Contains(t, page.Body.String(), "<h1>Fronta</h1>")
	assert.Contains(t, page.Body.String(), `src="/js/importer.js"`, "no inline scripts (CSP)")

	save := a.post("/admin/importer/save", url.Values{"name": {"Můj soused Totoro"}, "kind": {"film"}, "aka": {"Totoro, Tonari"},
		"year": {"1988"}, "min_min": {"60"}, "dub": {"on"}})
	require.Equal(t, 303, save.Code)
	assert.Contains(t, save.Header().Get("Location"), "ok=")

	state := a.getPage("/admin/importer/state.json")
	require.Equal(t, 200, state.Code)
	var snap struct {
		Tasks []struct{ ID, Kind, Key, Label, Status string }
	}
	require.NoError(t, json.Unmarshal(state.Body.Bytes(), &snap))
	require.Len(t, snap.Tasks, 1)
	assert.Equal(t, "import", snap.Tasks[0].Kind)
	assert.Equal(t, "film:muj-soused-totoro", snap.Tasks[0].Key)
	assert.Equal(t, "queued", snap.Tasks[0].Status, "a saved title is queued for import")
	wnt, ok := importerWanted(t, a, "film:muj-soused-totoro")
	require.True(t, ok)
	assert.Equal(t, []string{"Totoro", "Tonari"}, wnt.Aka)

	edit := a.getPage("/admin/importer/add?edit=film:muj-soused-totoro")
	assert.Contains(t, edit.Body.String(), `value="1988"`)
	assert.Contains(t, edit.Body.String(), "Upravit položku")

	// a renamed title replaces the old entry
	a.post("/admin/importer/save", url.Values{"old_key": {"film:muj-soused-totoro"}, "name": {"Totoro"}, "kind": {"film"}})
	state = a.getPage("/admin/importer/state.json")
	snap.Tasks = nil
	require.NoError(t, json.Unmarshal(state.Body.Bytes(), &snap))
	require.Len(t, snap.Tasks, 1)
	assert.Equal(t, "Totoro", snap.Tasks[0].Label)

	assert.Equal(t, 200, a.getPage("/admin/importer/delete?key=film:totoro").Code, "asks before removing")
	assert.Equal(t, 303, a.post("/admin/importer/delete", url.Values{"key": {"film:totoro"}}).Code)
	state = a.getPage("/admin/importer/state.json")
	snap.Tasks = nil
	require.NoError(t, json.Unmarshal(state.Body.Bytes(), &snap))
	assert.Empty(t, snap.Tasks)
}

// importerWanted reads the description of a queued import through the edit form.
func importerWanted(t *testing.T, a *admin, key string) (struct{ Aka []string }, bool) {
	t.Helper()
	page := a.getPage("/admin/importer/add?edit=" + key).Body.String()
	m := regexp.MustCompile(`name="aka"[^>]*value="([^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		return struct{ Aka []string }{}, false
	}
	var aka []string
	for _, n := range strings.Split(m[1], ",") {
		if n = strings.TrimSpace(n); n != "" {
			aka = append(aka, n)
		}
	}
	return struct{ Aka []string }{aka}, true
}

func TestAdminImporterRejectsAnInvalidEntry(t *testing.T) {
	a := newEnv(t).login()
	for name, form := range map[string]url.Values{
		"a year that is not a number": {"name": {"X"}, "kind": {"film"}, "year": {"abc"}},
		"an unknown kind":             {"name": {"X"}, "kind": {"video"}},
		"no name":                     {"kind": {"film"}},
	} {
		w := a.post("/admin/importer/save", form)
		assert.Equal(t, 303, w.Code, name)
		assert.Contains(t, w.Header().Get("Location"), "err=", name)
	}
}

func TestAdminImporterImportsYAMLAndQueuesTitles(t *testing.T) {
	a := newEnv(t).login()
	w := a.post("/admin/importer/yaml", url.Values{"yaml": {"- {name: Totoro, kind: film}\n- {name: Shaun, kind: series}\n"}})
	require.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "ok=")

	export := a.getPage("/admin/importer/export.yaml")
	assert.Contains(t, export.Body.String(), "Totoro")
	assert.Equal(t, "text/yaml; charset=utf-8", export.Header().Get("Content-Type"))

	bad := a.post("/admin/importer/yaml", url.Values{"yaml": {"- {name: X, kind: nonsense}\n"}})
	assert.Contains(t, bad.Header().Get("Location"), "err=")

	// the list is queued right away: the same title is not queued a second time, a replaced list does not duplicate it
	a.post("/admin/importer/yaml", url.Values{"yaml": {"- {name: Totoro, kind: film, year: 1988}\n"}})
	var snap struct {
		Tasks []struct{ Key string }
	}
	require.NoError(t, json.Unmarshal(a.getPage("/admin/importer/state.json").Body.Bytes(), &snap))
	assert.Len(t, snap.Tasks, 2)
}

func TestAdminImporterQuickFormAddsAndQueuesTitles(t *testing.T) {
	a := newEnv(t).login()
	w := a.post("/admin/importer/quick", url.Values{"names": {"Totoro\nPan Karton (seriál)"}})
	require.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "ok=")
	var snap struct {
		Tasks []struct{ Key, Status string }
	}
	require.NoError(t, json.Unmarshal(a.getPage("/admin/importer/state.json").Body.Bytes(), &snap))
	require.Len(t, snap.Tasks, 2)
	keys := map[string]bool{}
	for _, e := range snap.Tasks {
		keys[e.Key] = true
		assert.Equal(t, "queued", e.Status, e.Key+" is queued right away")
	}
	assert.True(t, keys["film:totoro"] && keys["series:pan-karton"], "\"(seriál)\" at the end makes a series, otherwise a film")
	assert.Contains(t, a.post("/admin/importer/quick", url.Values{"names": {"  \n"}}).Header().Get("Location"), "err=")
}

func TestAdminImporterQuickFormExplainsAnUnreadableLink(t *testing.T) {
	a := newEnv(t).login()
	w := a.post("/admin/importer/quick", url.Values{"names": {"Totoro\nhttps://www.themoviedb.org/tv/66222-mikulasovy-patalie\nhttps://example.org/x"}})
	require.Equal(t, 303, w.Code)
	loc := w.Header().Get("Location")
	assert.Contains(t, loc, "err=")
	msg, _ := url.QueryUnescape(loc)
	assert.Contains(t, msg, "Přidáno 1.", "the name was added, the rest was not")
	assert.Contains(t, msg, "chybí klíč k TMDB", "no key in the test environment")
	assert.Contains(t, msg, "není to odkaz na film ani seriál na themoviedb.org")
}

func TestSeriesPageHidesTheSeriesNameInEpisodeNames(t *testing.T) {
	e := newEnv(t)
	e.seed(model.TitleInput{Type: "series", Name: "Pan Karton", Seasons: []model.SeasonInput{{Number: ptr(1), Episodes: []model.EpisodeInput{
		{Name: ptr("Pan Karton - Zima"), URL: "https://example.org/1"}, {Name: ptr("pan karton: Jaro"), URL: "https://example.org/2"},
		{Name: ptr("Pan Kartonový"), URL: "https://example.org/3"}, {Name: ptr("Pan Karton"), URL: "https://example.org/4"}}}}})
	body := e.get("/title.html?id=1").Body.String()
	assert.Contains(t, body, `<div class="name">Zima</div>`)
	assert.Contains(t, body, `<div class="name">Jaro</div>`)
	assert.Contains(t, body, `<div class="name">Pan Kartonový</div>`, "only a whole name is removed")
	assert.Contains(t, body, `<div class="name">Díl 4</div>`, "nothing left of the name")
	assert.Contains(t, body, `src="/js/marquee.js"`)
}

func TestCollectionIsOneTileAndOpensItsTitles(t *testing.T) {
	e := newEnv(t)
	a, b := film("Totoro", "https://example.org/a", 86), film("Kiki", "https://example.org/b", 103)
	a.Collections, b.Collections = []string{"Hajao Mijazaki"}, []string{" Hajao Mijazaki "}
	e.seed(a, b, film("Jiný film", "https://example.org/c", 90))

	home := e.get("/").Body.String()
	assert.Contains(t, home, `<div class="name">Hajao Mijazaki</div>`, "the collection is a tile")
	assert.Contains(t, home, "2 položky")
	assert.NotContains(t, home, ">Totoro<", "its titles are not tiles of their own")
	assert.NotContains(t, home, ">Kiki<")
	assert.Contains(t, home, ">Jiný film<")
	assert.Contains(t, home, "2 položky</span>", "the count in the bar: a collection counts as one tile")

	inside := e.get("/?collection=Hajao+Mijazaki").Body.String()
	assert.Contains(t, inside, ">Totoro<")
	assert.Contains(t, inside, ">Kiki<")
	assert.NotContains(t, inside, ">Jiný film<")
	assert.Contains(t, inside, `<h1 class="coll-title">Hajao Mijazaki</h1>`)
	assert.Contains(t, inside, `class="btn back" href="/"`)

	found := e.get("/?q=mijazaki").Body.String()
	assert.Contains(t, found, ">Totoro<", "searching the name of a collection finds its titles one by one")
	assert.NotContains(t, found, ">Jiný film<")
}

func TestAdminTitleOffersTheImagesOfTheTitleFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, f := range []struct{ file, kind string }{
		{"aaaaaaaaaaaaaaaa.jpg", "poster"}, {"bbbbbbbbbbbbbbbb.jpg", "poster"}, {"cccccccccccccccc.jpg", "poster"}, {"dddddddddddddddd.gif", "preview"},
	} {
		require.NoError(t, e.store.AddMedia(ctx, model.MediaFile{File: f.file, Kind: f.kind, Bytes: 1, Width: 1, Height: 1}))
	}
	s := series("Můj seriál", model.EpisodeInput{URL: "https://example.org/e1", PosterFile: ptr("aaaaaaaaaaaaaaaa.jpg"), PreviewFile: ptr("dddddddddddddddd.gif")})
	s.PosterFile = ptr("bbbbbbbbbbbbbbbb.jpg")
	e.seed(s)

	page := e.login().getPage("/admin/titles/1").Body.String()
	head, more, found := strings.Cut(page, `id="poster_file-more"`)
	require.True(t, found, "the rest of the library is collapsed")
	assert.NotContains(t, head, "aaaaaaaaaaaaaaaa.jpg", "the image of an episode is in the library")
	assert.Contains(t, head, `value="bbbbbbbbbbbbbbbb.jpg" checked`, "the chosen image of the series")
	assert.NotContains(t, head, "cccccccccccccccc.jpg", "an image of nobody is not offered up front")
	assert.Contains(t, more, "aaaaaaaaaaaaaaaa.jpg")
	assert.Contains(t, more, "cccccccccccccccc.jpg")
}

func TestAdminRescanButtonsStartTheCheck(t *testing.T) {
	a := newEnv(t).login()
	assert.Contains(t, a.getPage("/admin/titles").Body.String(), "Zkontrolovat odkazy")
	w := a.post("/admin/importer/rescan", url.Values{"do": {"images"}})
	require.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "ok=")
	e := newEnv(t)
	e.seed(film("Film", "https://example.org/f", 80))
	b := e.login()
	assert.Contains(t, b.getPage("/admin/titles/1").Body.String(), "Zkontrolovat odkazy")
	w = b.post("/admin/importer/rescan", url.Values{"title": {"1"}})
	require.Equal(t, 303, w.Code)
	assert.Equal(t, "/admin/titles/1", strings.SplitN(w.Header().Get("Location"), "?", 2)[0], "back to the title")
}

func TestPlayRemembersEpisodeAndRedirects(t *testing.T) {
	e := newEnv(t)
	e.seed(series("Seriál", ep("https://example.org/e1", 11), ep("https://example.org/e2", 12)))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	assert.NotContains(t, e.get("/title.html?id="+id).Body.String(), "Naposledy")

	w := e.get("/play?e=2")
	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "https://example.org/e2", w.Header().Get("Location"))
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))

	body := e.get("/title.html?id=" + id).Body.String()
	assert.Equal(t, 1, strings.Count(body, "Naposledy"), "exactly the episode played last is marked")
	assert.Contains(t, body, `<div class="cell last">`)
	assert.Equal(t, http.StatusNotFound, e.get("/play?e=999").Code)
	assert.Equal(t, http.StatusNotFound, e.get("/play").Code)
}

func TestSeriesOpensOnPageWithLastPlayedEpisode(t *testing.T) {
	e := newEnv(t)
	per := pages.EpisodeCols * pages.EpisodeRows
	var eps []model.EpisodeInput
	for i := 0; i < per+2; i++ {
		eps = append(eps, model.EpisodeInput{URL: fmt.Sprintf("https://example.org/p%02d", i), RuntimeMin: ptr(10)})
	}
	e.seed(series("Dlouhý seriál", eps...))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	require.Equal(t, http.StatusFound, e.get(fmt.Sprintf("/play?e=%d", per+1)).Code)

	assert.Contains(t, e.get("/title.html?id="+id+"&season=1").Body.String(), "Strana 2 / 2", "no page requested: the page with the last episode")
	assert.Contains(t, e.get("/title.html?id="+id+"&season=1&page=1").Body.String(), "Strana 1 / 2", "an explicit page is respected")
	all := e.get("/title.html?id=" + id).Body.String()
	assert.Contains(t, all, "Pokračovat · ", "all seasons: the head button continues with the episode played last")
}

func TestPinnedTitlesAreFirstInCatalog(t *testing.T) {
	e := newEnv(t)
	pinned := film("Zebra", "https://example.org/z", 80)
	pinned.Pinned = true
	e.seed(film("Alfa", "https://example.org/a", 80), pinned)

	body := e.get("/").Body.String()
	iZ, iA := strings.Index(body, "Zebra"), strings.Index(body, "Alfa")
	require.True(t, iZ > 0 && iA > 0)
	assert.Less(t, iZ, iA, "pinned first although it sorts later by name")
	assert.Equal(t, 1, strings.Count(body, `class="pin-ico"`), "the pin is in the text of the pinned tile")
}

func TestPinFromSeriesDetail(t *testing.T) {
	e := newEnv(t)
	e.seed(series("Seriál", ep("https://example.org/e1", 11)))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	detail := "/title.html?id=" + id
	assert.Contains(t, e.get(detail).Body.String(), "Připnout</button>")

	post := func(form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/pin", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	w := post(url.Values{"id": {id}, "pinned": {"1"}, "back": {detail + "&season=2"}})
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, detail+"&season=2", w.Header().Get("Location"))
	assert.Contains(t, e.get(detail).Body.String(), "Připnuto</button>")

	w = post(url.Values{"id": {id}, "pinned": {"0"}, "back": {"https://evil.example/"}})
	assert.Equal(t, detail, w.Header().Get("Location"), "it never redirects outside the detail")
	assert.Contains(t, e.get(detail).Body.String(), "Připnout</button>")
	assert.Equal(t, http.StatusNotFound, post(url.Values{"id": {"999"}, "pinned": {"1"}}).Code)
}

func TestAdminCollectionsAreBadgesAddedAndRemovedInTheList(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 80), film("B", "https://example.org/b", 80))
	a := e.login()
	add := a.post("/admin/collections/add", url.Values{"title": {"1", "2"}, "collection": {"Mijazaki"}, "back": {"?q=x"}})
	require.Equal(t, 303, add.Code)
	assert.Contains(t, add.Header().Get("Location"), "/admin/titles?q=x")
	list := a.getPage("/admin/titles").Body.String()
	assert.Equal(t, 2, strings.Count(list, `</svg>Mijazaki<a class="x"`), "a badge on each title")
	assert.Contains(t, a.get("/").Body.String(), "Mijazaki", "the catalog shows the collection")

	a.post("/admin/collections/add", url.Values{"title": {"1"}, "collection": {"Ghibli"}})
	assert.Equal(t, 1, strings.Count(a.getPage("/admin/titles").Body.String(), `</svg>Ghibli<a class="x"`), "a title can be in several collections")

	require.Equal(t, 303, a.post("/admin/collections/remove", url.Values{"remove": {"1|Mijazaki"}}).Code)
	assert.Equal(t, 1, strings.Count(a.getPage("/admin/titles").Body.String(), `</svg>Mijazaki<a class="x"`), "only the one title was taken out")
}

func TestAdminRenameTagAndCollectionForAllTitles(t *testing.T) {
	e := newEnv(t)
	a, b := film("A", "https://example.org/a", 10, "jedna", "dva"), film("B", "https://example.org/b", 10, "jedna")
	a.Collections, b.Collections = []string{"Moje"}, []string{"Moje", "Jiná"}
	e.seed(a, b)
	adm := e.login()
	assert.Contains(t, adm.getPage("/admin/rename?kind=tag&name=jedna").Body.String(), "(2 titulů)")
	assert.Contains(t, adm.getPage("/admin/titles").Body.String(), "/admin/rename?kind=collection&amp;name=Moje")

	require.Equal(t, 303, adm.post("/admin/rename", url.Values{"kind": {"tag"}, "from": {"jedna"}, "name": {"dva"}}).Code)
	assert.Len(t, adm.srv.Catalog().Snapshot().List(catalogQueryTag("dva")), 2, "renamed into an existing tag: merged")
	assert.Empty(t, adm.srv.Catalog().Snapshot().List(catalogQueryTag("jedna")))

	require.Equal(t, 303, adm.post("/admin/rename", url.Values{"kind": {"collection"}, "from": {"Moje"}, "name": {"Jiná"}}).Code)
	assert.Len(t, adm.srv.Catalog().Snapshot().List(catalog.Query{Collection: "Jiná"}), 2, "merged, a title in both is counted once")
	assert.Empty(t, adm.srv.Catalog().Snapshot().List(catalog.Query{Collection: "Moje"}))
}

func TestAdminBulkActionAsksForTheNameOfTheTagOrCollection(t *testing.T) {
	e := newEnv(t)
	e.seed(film("A", "https://example.org/a", 10, "jedna"))
	a := e.login()
	page := a.post("/admin/bulk", url.Values{"do": {"tag"}, "title": {"1"}, "back": {"?q=x"}})
	require.Equal(t, 200, page.Code)
	body := page.Body.String()
	assert.Contains(t, body, `action="/admin/tags/add"`)
	assert.Contains(t, body, `<input type="hidden" name="title" value="1">`)
	assert.Contains(t, body, `<option value="jedna">`, "the existing tags are offered")
	assert.Contains(t, a.post("/admin/bulk", url.Values{"do": {"collection"}, "title": {"1"}}).Body.String(), `action="/admin/collections/add"`)
	none := a.post("/admin/bulk", url.Values{"do": {"tag"}})
	assert.Equal(t, 303, none.Code, "nothing ticked")
	assert.Contains(t, a.getPage("/admin/titles").Body.String(), "Akce ▾")
}

func TestAdminTitleSearchFindsTags(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Auta", "https://example.org/a", 80, "pixar"), film("Jiný", "https://example.org/b", 80, "klasika"))
	a := e.login()
	body := a.getPage("/admin/titles?q=pixar").Body.String()
	assert.Contains(t, body, ">Auta<")
	assert.NotContains(t, body, ">Jiný<")
}

func cur0ID(a *admin) int64 { return a.srv.Catalog().Snapshot().Get(1).Seasons[0].Episodes[0].ID }

func TestPlayCountsAndSortsTheCatalogByPlays(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Alfa", "https://example.org/alfa", 80), film("Beta", "https://example.org/beta", 80),
		series("Gama", ep("https://example.org/g1", 11), ep("https://example.org/g2", 12)))
	names := func() []string {
		var out []string
		for _, it := range e.srv.Catalog().Snapshot().List(catalogQueryPlayed()) {
			out = append(out, it.Name)
		}
		return out
	}
	assert.Equal(t, []string{"Alfa", "Beta", "Gama"}, names(), "without plays by name")

	var beta int64
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		if it.Name == "Beta" {
			beta = it.ID
		}
	}
	for range 2 {
		rec := e.get("/play?t=" + itoa(beta))
		assert.Equal(t, 302, rec.Code)
		assert.Equal(t, "https://example.org/beta", rec.Header().Get("Location"))
	}
	assert.Equal(t, 302, e.get("/play?e=1").Code, "an episode counts for its series")
	assert.Equal(t, []string{"Beta", "Gama", "Alfa"}, names(), "the most played first, the rest by name")
	assert.Equal(t, 404, e.get("/play?t=999").Code)
}

func TestAdminBulkDeleteAsksFirst(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Smazat 1", "https://example.org/d1", 10), film("Smazat 2", "https://example.org/d2", 10), film("Nechat", "https://example.org/k", 10))
	a := e.login()
	ids := []string{}
	for _, it := range a.srv.Catalog().Snapshot().List(catalogQuery()) {
		if strings.HasPrefix(it.Name, "Smazat") {
			ids = append(ids, itoa(it.ID))
		}
	}
	require.Len(t, ids, 2)
	ask := a.post("/admin/bulk", url.Values{"do": {"delete"}, "title": ids})
	require.Equal(t, 200, ask.Code)
	assert.Contains(t, ask.Body.String(), "Opravdu smazat 2 vybraných titulů")
	assert.Len(t, a.srv.Catalog().Snapshot().List(catalogQuery()), 3, "asking deletes nothing")
	done := a.post("/admin/titles/delete", url.Values{"title": ids})
	require.Equal(t, 303, done.Code)
	left := a.srv.Catalog().Snapshot().List(catalogQuery())
	require.Len(t, left, 1)
	assert.Equal(t, "Nechat", left[0].Name)
}

func TestDetailLinksToTMDBWithItsScore(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Totoro", "https://example.org/t", 86))
	require.NoError(t, e.store.SetTMDB(context.Background(), 1, 8392, 80))
	require.NoError(t, e.srv.Reload(context.Background()))
	body := e.get("/title.html?id=1").Body.String()
	assert.Contains(t, body, `href="https://www.themoviedb.org/movie/8392"`)
	assert.Contains(t, body, "80 %")
	assert.Contains(t, body, "TMDB ↗")
	assert.Contains(t, body, "Hledat na ČSFD", "no CSFD link: a search link instead")
}

func TestAdminTitlesListShowsWhatIsMissing(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Bez obrázku", "https://example.org/f", 80))
	a := e.login()
	body := a.getPage("/admin/titles").Body.String()
	assert.Contains(t, body, "chybí: plakát, preview")
	assert.NotContains(t, body, "chybí: plakát, preview, délka", "the runtime is set")
}

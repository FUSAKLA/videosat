package pages_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/videodl"
)

type fakeVideos struct {
	woke    int
	removed []string
	speed   int64
	dir     string
	set     videodl.Settings
	off     bool // the downloader does not run
}

func (f *fakeVideos) Remove(files []string) error {
	f.removed = append(f.removed, files...)
	return nil
}
func (f *fakeVideos) Wake()                      { f.woke++ }
func (f *fakeVideos) Speed() int64               { return f.speed }
func (f *fakeVideos) Stored() bool               { return true }
func (f *fakeVideos) Downloading() bool          { return !f.off }
func (f *fakeVideos) Dir() string                { return f.dir }
func (f *fakeVideos) Settings() videodl.Settings { return f.set }
func (f *fakeVideos) Apply(s videodl.Settings)   { f.set = s }

// store finishes the next queued video as the downloader would.
func (e *env) storeNext(name string) {
	e.t.Helper()
	v, err := e.store.NextLocal(context.Background())
	require.NoError(e.t, err)
	require.NoError(e.t, e.store.LocalDone(context.Background(), v.ID, name, 1<<20))
}

func TestPlayOpensTheLocalVideoAndKeepsTheOriginalOnRequest(t *testing.T) {
	fv := &fakeVideos{}
	e := newEnvWith(t, fv, nil)
	e.seed(film("Alfa", "https://example.org/alfa", 80), series("Gama", ep("https://example.org/g1", 11)))
	var alfa, gama int64
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		if it.Name == "Alfa" {
			alfa = it.ID
		} else {
			gama = it.ID
		}
	}
	assert.Equal(t, "https://example.org/alfa", e.get("/play?t="+itoa(alfa)).Header().Get("Location"), "not stored: the original")
	w := e.get("/watch?t=" + itoa(alfa))
	assert.Equal(t, 302, w.Code, "nothing to show in the player: the original")
	assert.Equal(t, "https://example.org/alfa", w.Header().Get("Location"))

	require.NoError(t, e.store.SetDownload(context.Background(), alfa, true))
	assert.Equal(t, "https://example.org/alfa", e.get("/play?t="+itoa(alfa)).Header().Get("Location"), "queued is not stored")
	e.storeNext("0123456789abcdef.mp4")

	assert.Equal(t, "/watch?t="+itoa(alfa), e.get("/play?t="+itoa(alfa)).Header().Get("Location"))
	assert.Equal(t, "https://example.org/alfa", e.get("/play?t="+itoa(alfa)+"&orig=1").Header().Get("Location"))
	w = e.get("/watch?t=" + itoa(alfa))
	require.Equal(t, 200, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `src="/video/0123456789abcdef.mp4"`)
	assert.Contains(t, body, `href="https://example.org/alfa"`, "the link to the original")
	assert.Contains(t, body, "/js/player.js")

	detail := e.get("/title.html?id=" + itoa(alfa)).Body.String()
	assert.Contains(t, detail, "Uloženo")
	assert.Contains(t, detail, "Originál")

	// a series: the episode
	require.NoError(t, e.store.SetDownload(context.Background(), gama, true))
	e.storeNext("fedcba9876543210.mp4")
	eps, err := e.store.ListLocal(context.Background(), gama)
	require.NoError(t, err)
	require.NotEmpty(t, eps)
	epID := strconv.FormatInt(*eps[0].EpisodeID, 10)
	assert.Equal(t, "/watch?e="+epID, e.get("/play?e="+epID).Header().Get("Location"))
	assert.Equal(t, 200, e.get("/watch?e="+epID).Code)
	assert.Contains(t, e.get("/title.html?id="+itoa(gama)).Body.String(), "Uloženo")
}

func TestWatchIsOffWithoutTheStorage(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Alfa", "https://example.org/alfa", 80))
	assert.Equal(t, 404, e.get("/watch?t=999").Code)
	assert.Equal(t, 302, e.get("/watch?t=1").Code)
	a := e.login()
	assert.Contains(t, a.getPage("/admin/downloads").Body.String(), "vypnuté")
	assert.NotContains(t, a.getPage("/admin/titles").Body.String(), "Stáhnout lokálně")
	w := a.post("/admin/downloads/start", url.Values{"title": {"1"}})
	assert.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "err=")
}

func TestAdminDownloadsFlow(t *testing.T) {
	fv := &fakeVideos{}
	e := newEnvWith(t, fv, nil)
	e.seed(film("Alfa", "https://example.org/alfa", 80))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	a := e.login()

	assert.Contains(t, a.getPage("/admin/titles").Body.String(), "Stáhnout lokálně")
	assert.Contains(t, a.getPage("/admin/titles/"+id).Body.String(), "Lokální video")
	assert.Contains(t, a.getPage("/admin/importer").Body.String(), "Stahování videí", "the tab")

	w := a.post("/admin/downloads/start", url.Values{"title": {id}, "back": {"/admin/titles/" + id}})
	require.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "/admin/titles/"+id)
	assert.Equal(t, 1, fv.woke)
	page := a.getPage("/admin/downloads").Body.String()
	assert.Contains(t, page, "Alfa")
	assert.Contains(t, page, "čeká")
	assert.Contains(t, a.getPage("/admin/titles").Body.String(), "Uloženo 0/1")
	assert.Contains(t, a.getPage("/admin/settings/videa").Body.String(), "Složka pro uložená videa")

	// an open redirect is not possible
	w = a.post("/admin/downloads/stop", url.Values{"title": {id}, "back": {"https://evil.example/"}})
	assert.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "/admin/downloads")

	// finished video: delete asks first, then removes the file
	a.post("/admin/downloads/start", url.Values{"title": {id}})
	e.storeNext("0123456789abcdef.mp4")
	assert.Contains(t, a.getPage("/admin/downloads/delete?title="+id).Body.String(), "Opravdu smazat")
	require.Equal(t, 303, a.post("/admin/downloads/delete", url.Values{"title": {id}}).Code)
	assert.Equal(t, []string{"0123456789abcdef.mp4"}, fv.removed)
	assert.Contains(t, a.getPage("/admin/downloads").Body.String(), "Nic se nestahuje")

	// without a CSRF token nothing happens
	r := a.post("/admin/downloads/delete", url.Values{"_csrf": {"bad"}})
	assert.Equal(t, 403, r.Code)
}

func TestDownloadsPageEstimatesTheQueue(t *testing.T) {
	fv := &fakeVideos{speed: 1 << 20}
	e := newEnvWith(t, fv, nil)
	e.seed(film("Alfa", "https://example.org/alfa", 80), film("Beta", "https://example.org/beta", 80))
	ctx := context.Background()
	var ids []int64
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		require.NoError(t, e.store.SetDownload(ctx, it.ID, true))
		ids = append(ids, it.ID)
	}
	unsized, err := e.store.UnsizedLocal(ctx, 10)
	require.NoError(t, err)
	require.Len(t, unsized, 2)
	require.NoError(t, e.store.LocalSize(ctx, unsized[0].ID, 300<<20))

	body := e.login().getPage("/admin/downloads").Body.String()
	assert.Contains(t, body, "zbývá stáhnout <b>300 MB</b>")
	assert.Contains(t, body, "odhad <b>~5 min</b>")
	assert.Contains(t, body, "rychlost 1 MB/s")
	assert.Contains(t, body, "U 1 videí zatím není známá velikost")

	fv.speed = 0
	body = e.login().getPage("/admin/downloads").Body.String()
	assert.NotContains(t, body, "odhad <b>")
	assert.Contains(t, body, "odhad času se ukáže")
}

type fakeStreamer struct {
	host string
	fail bool
}

func (f *fakeStreamer) Supports(page string) bool { return strings.HasPrefix(page, f.host) }
func (f *fakeStreamer) Source(_ context.Context, page string) (string, error) {
	if f.fail {
		return "", errors.New("no source")
	}
	return "https://cdn.premiumcdn.net/" + page[len(f.host):] + ".mp4?token=x", nil
}

func TestStreamingPlaysInThePlayerAndFallsBackToTheOriginal(t *testing.T) {
	e := newEnvWith(t, nil, &fakeStreamer{host: "https://prehraj.to/"})
	e.seed(film("Alfa", "https://prehraj.to/alfa", 80), film("Beta", "https://dafilms.cz/beta", 80))
	var alfa, beta int64
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		if it.Name == "Alfa" {
			alfa = it.ID
		} else {
			beta = it.ID
		}
	}
	assert.Equal(t, "/watch?t="+itoa(alfa), e.get("/play?t="+itoa(alfa)).Header().Get("Location"))
	assert.Equal(t, "https://dafilms.cz/beta", e.get("/play?t="+itoa(beta)).Header().Get("Location"), "a site that cannot be streamed")
	assert.Equal(t, "https://prehraj.to/alfa", e.get("/play?t="+itoa(alfa)+"&orig=1").Header().Get("Location"))

	w := e.get("/watch?t=" + itoa(alfa))
	require.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), `src="https://cdn.premiumcdn.net/alfa.mp4?token=x"`)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Contains(t, w.Header().Get("Content-Security-Policy"), "premiumcdn.net")
	assert.Contains(t, e.get("/title.html?id="+itoa(alfa)).Body.String(), "Originál")
	assert.NotContains(t, e.get("/title.html?id="+itoa(beta)).Body.String(), "Originál")
}

func TestStreamingFailureOpensTheOriginal(t *testing.T) {
	e := newEnvWith(t, nil, &fakeStreamer{host: "https://prehraj.to/", fail: true})
	e.seed(film("Alfa", "https://prehraj.to/alfa", 80))
	w := e.get("/watch?t=" + itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID))
	assert.Equal(t, 302, w.Code)
	assert.Equal(t, "https://prehraj.to/alfa", w.Header().Get("Location"))
}

func TestPlayerHasPreviousNextAndFollowsToThePlayableEpisode(t *testing.T) {
	e := newEnvWith(t, nil, &fakeStreamer{host: "https://prehraj.to/"})
	e.seed(series("Gama", ep("https://prehraj.to/g1", 11), ep("https://prehraj.to/g2", 12), ep("https://dafilms.cz/g3", 13)))
	w := e.get("/watch?e=1")
	body := w.Body.String()
	require.Equal(t, 200, w.Code)
	assert.NotContains(t, body, "Předchozí", "the first episode has no previous")
	assert.Contains(t, body, `href="/play?e=2"`)
	assert.Contains(t, body, `data-next="/play?e=2"`, "the next one plays in the player: it follows by itself")

	body = e.get("/watch?e=2").Body.String()
	assert.Contains(t, body, `href="/play?e=1"`)
	assert.Contains(t, body, `href="/play?e=3"`, "the button is there even if the next one opens elsewhere")
	assert.NotContains(t, body, "data-next", "the next one is not playable in the player, so nothing follows by itself")
}

func TestAdminSettingsOfTheVideos(t *testing.T) {
	fv := &fakeVideos{}
	e := newEnvWith(t, fv, nil)
	a := e.login()
	page := a.getPage("/admin/settings/videa").Body.String()
	assert.Contains(t, page, `name="video_dir"`)
	assert.Contains(t, page, `name="stream"`)

	bad := a.post("/admin/settings/video", url.Values{"video_dir": {"relative/dir"}})
	assert.Contains(t, bad.Header().Get("Location"), "err=")
	assert.Equal(t, videodl.Settings{}, fv.set, "nothing applied")
	assert.Contains(t, a.post("/admin/settings/video", url.Values{"video_dir": {"/does/not/exist"}}).Header().Get("Location"), "err=")
	assert.Contains(t, a.post("/admin/settings/video", url.Values{"video_download": {"1"}}).Header().Get("Location"), "err=", "downloading needs a directory")

	dir := t.TempDir()
	w := a.post("/admin/settings/video", url.Values{"video_dir": {dir}, "video_download": {"1"}, "stream": {"1"}})
	require.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "ok=")
	assert.Equal(t, videodl.Settings{Dir: dir, Download: true, Stream: true}, fv.set)
	v, ok, err := e.store.Setting(context.Background(), "video_dir")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, dir, v, "saved, so it holds after a restart")
}

func TestChangingThePINAndTheToken(t *testing.T) {
	e := newEnv(t)
	a := e.login()
	post := func(path string, f url.Values) string { return a.post(path, f).Header().Get("Location") }

	assert.Contains(t, post("/admin/settings/pin", url.Values{"current": {"nope"}, "new": {"abcdef"}, "again": {"abcdef"}}), "err=", "wrong current PIN")
	assert.Contains(t, post("/admin/settings/pin", url.Values{"current": {pin}, "new": {"abcdef"}, "again": {"abcdeg"}}), "err=", "mismatch")
	assert.Contains(t, post("/admin/settings/pin", url.Values{"current": {pin}, "new": {"abc"}, "again": {"abc"}}), "err=", "too short")
	assert.Contains(t, post("/admin/settings/pin", url.Values{"current": {pin}, "new": {"abcdef"}, "again": {"abcdef"}}), "ok=")

	login := func(p string) int {
		r := httptest.NewRequest("POST", "/admin/login", strings.NewReader(url.Values{"pin": {p}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	assert.Equal(t, 303, login("abcdef"), "the new PIN works")
	assert.Equal(t, 401, login(pin), "the old one does not")
	h, ok, err := e.store.Setting(context.Background(), "admin_pin_hash")
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotContains(t, h, "abcdef", "only a hash is stored")

	// the token: shown once, the old one stops working
	api := func(tok string) int {
		r := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	old := strings.Repeat("t", 32)
	require.Equal(t, 200, api(old))
	assert.Contains(t, a.getPage("/admin/settings/token").Body.String(), "Vygenerovat")
	w := a.post("/admin/settings/token", url.Values{})
	require.Equal(t, 200, w.Code)
	m := regexp.MustCompile(`value="([0-9a-f]{48})"`).FindStringSubmatch(w.Body.String())
	require.Len(t, m, 2, w.Body.String())
	assert.Equal(t, 200, api(m[1]))
	assert.Equal(t, 401, api(old))
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Equal(t, 403, a.post("/admin/settings/token", url.Values{"_csrf": {"bad"}}).Code)
}

func TestTMDBKeyFromTheAdministration(t *testing.T) {
	e := newEnv(t)
	a := e.login()
	assert.NotContains(t, a.getPage("/admin/settings/tmdb").Body.String(), "nastaveno")
	assert.Contains(t, a.post("/admin/settings/tmdb", url.Values{}).Header().Get("Location"), "err=", "nothing to save")
	assert.Contains(t, a.post("/admin/settings/tmdb", url.Values{"tmdb_key": {"has space"}}).Header().Get("Location"), "err=")

	w := a.post("/admin/settings/tmdb", url.Values{"tmdb_key": {"abcdef1234567890"}})
	require.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "ok=")
	v, _, err := e.store.Setting(context.Background(), "tmdb_key")
	require.NoError(t, err)
	assert.Equal(t, "abcdef1234567890", v)
	page := a.getPage("/admin/settings/tmdb").Body.String()
	assert.Contains(t, page, "nastaveno ••••7890", "only the end of the key is shown")
	assert.NotContains(t, page, "abcdef1234567890")

	assert.Contains(t, a.post("/admin/settings/tmdb", url.Values{"remove": {"1"}}).Header().Get("Location"), "ok=")
	v, _, _ = e.store.Setting(context.Background(), "tmdb_key")
	assert.Empty(t, v)
	assert.NotContains(t, a.getPage("/admin/settings/tmdb").Body.String(), "nastaveno")
}

func TestFirstStartSetsThePINAndTheToken(t *testing.T) {
	e := newEnvFull(t, nil, nil, "", "")
	// everything in the administration leads to the setup until a PIN exists
	for _, p := range []string{"/admin/titles", "/admin/settings", "/admin/login"} {
		w := e.get(p)
		assert.Equal(t, 303, w.Code, p)
		assert.Equal(t, "/admin/setup", w.Header().Get("Location"), p)
	}
	assert.Equal(t, 200, e.get("/admin/setup").Code)
	// the API stays closed without a token (an empty bearer is not a token)
	r := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
	r.Header.Set("Authorization", "Bearer ")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	assert.Equal(t, 401, w.Code)

	post := func(f url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/admin/setup", strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	assert.Equal(t, 400, post(url.Values{"pin": {"abcdef"}, "again": {"abcdeg"}}).Code, "mismatch")
	assert.Equal(t, 400, post(url.Values{"pin": {"abc"}, "again": {"abc"}}).Code, "too short")

	w = post(url.Values{"pin": {"abcdef"}, "again": {"abcdef"}})
	require.Equal(t, 200, w.Code, w.Body.String())
	tok := regexp.MustCompile(`value="([0-9a-f]{48})"`).FindStringSubmatch(w.Body.String())
	require.Len(t, tok, 2, "the new API token is shown once")
	require.NotEmpty(t, w.Result().Cookies(), "and the visitor is logged in")

	assert.Equal(t, 303, post(url.Values{"pin": {"zzzzzz"}, "again": {"zzzzzz"}}).Code, "a second setup is not possible")
	assert.Equal(t, "/admin/login", post(url.Values{"pin": {"zzzzzz"}, "again": {"zzzzzz"}}).Header().Get("Location"))
	assert.Equal(t, "/admin/login", e.get("/admin/setup").Header().Get("Location"))
	req := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
	req.Header.Set("Authorization", "Bearer "+tok[1])
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	assert.Equal(t, 200, rec.Code)
}

func TestServerSettingsInTheAdministration(t *testing.T) {
	e := newEnv(t)
	a := e.login()
	page := a.getPage("/admin/settings/server").Body.String()
	assert.Contains(t, page, `name="max_poster_px"`)
	assert.Contains(t, page, `name="session_days"`)
	assert.NotContains(t, page, "Uložit a restartovat", "one Save; the restart is offered when something waits for it")
	assert.Contains(t, page, `data-check="/admin/settings/check?key=max_poster_px"`, "the field asks while typing")
	assert.Contains(t, page, `name="max_poster_px" value="1200" inputmode="decimal" autocomplete="off" data-restart="1"`, "a change that needs a restart is marked, the page asks before it is saved")
	assert.NotContains(t, page, `name="login_max_failures" value="5" inputmode="decimal" autocomplete="off" data-restart`, "what applies at once is not")
	assert.Contains(t, page, `<span class="unit">px</span>`, "the unit is inside the field")

	bad := a.getPage("/admin/settings/check?key=max_poster_px&value=99999999")
	assert.Contains(t, bad.Body.String(), `"error"`, "a value the save would refuse")
	assert.JSONEq(t, `{}`, a.getPage("/admin/settings/check?key=max_poster_px&value=1500").Body.String())

	form := func(kv ...string) url.Values {
		f := url.Values{}
		for i := 0; i+1 < len(kv); i += 2 {
			f.Set(kv[i], kv[i+1])
		}
		return f
	}
	w := a.post("/admin/settings/server", form("max_poster_px", "99999999", "action", "save"))
	assert.Contains(t, w.Header().Get("Location"), "err=", "an invalid value is refused")

	w = a.post("/admin/settings/server", form("max_poster_px", "1500", "login_max_failures", "9", "action", "save"))
	require.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "ok=")
	v, _, _ := e.store.Setting(context.Background(), "max_poster_px")
	assert.Equal(t, "1500", v)
	assert.Contains(t, w.Header().Get("Location"), "restart", "the flash says that a part waits for a restart")
	page = a.getPage("/admin/settings/server").Body.String()
	assert.Contains(t, page, "Čeká na restart", "the image limit waits for a restart")
	assert.Contains(t, page, "Delší strana")
	assert.Equal(t, int32(0), restarts.Load())

	// save & restart answers first, then asks for the restart
	w = a.post("/admin/settings/server", form("max_poster_px", "1500", "action", "restart"))
	require.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), "restart.js")
	assert.Equal(t, int32(1), restarts.Load())
	assert.Equal(t, int32(2), func() int32 { a.post("/admin/settings/restart", url.Values{}); return restarts.Load() }())
}

func TestConfigThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+strings.Repeat("t", 32))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	w := call("GET", "/api/v1/config", "")
	require.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), `"key":"max_poster_px"`)
	assert.NotContains(t, w.Body.String(), "pin", "no secrets")
	assert.NotContains(t, w.Body.String(), "tmdb")

	assert.Equal(t, 400, call("PATCH", "/api/v1/config", `{"max_poster_px":"x","nope":"1"}`).Code)
	w = call("PATCH", "/api/v1/config?apply=true", `{"max_poster_px":"1500","login_max_failures":"9"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"restart_needed":true`, "the image limit waits for a restart")
	assert.Equal(t, 202, call("POST", "/api/v1/restart", "").Code)
	assert.Equal(t, int32(1), restarts.Load())

	r := httptest.NewRequest("GET", "/api/v1/config", nil)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	assert.Equal(t, 401, rec.Code, "needs the token")
}

func TestPlayerContinuesAndReportsThePosition(t *testing.T) {
	e := newEnvWith(t, nil, &fakeStreamer{host: "https://prehraj.to/"})
	e.seed(film("Alfa", "https://prehraj.to/alfa/bba9df9442a58b43", 80))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)

	body := e.get("/watch?t=" + id).Body.String()
	assert.Contains(t, body, `data-pos="/position?t=`+id+`"`)
	assert.NotContains(t, body, "data-start", "nothing to continue from yet")
	assert.Contains(t, body, `data-thumbs="https://thumb.prehrajto.cz/b/b/a/9/d/f/bba9df9442a58b43/"`, "the snapshots for the preview")

	post := func(q, form string) int {
		r := httptest.NewRequest("POST", "/position?"+q, strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	assert.Equal(t, 204, post("t="+id, "s=1234&d=4800"))
	body = e.get("/watch?t=" + id).Body.String()
	assert.Contains(t, body, `data-start="1234"`)
	assert.Contains(t, body, "Od začátku")

	assert.Equal(t, 204, post("t="+id, "s=4700&d=4800"))
	assert.NotContains(t, e.get("/watch?t="+id).Body.String(), "data-start", "watched to the end")
	assert.Equal(t, 404, post("t=9999", "s=100&d=200"))
	assert.Equal(t, 404, post("", "s=100&d=200"))
}

func TestAdministrationWithoutLogin(t *testing.T) {
	e := newEnv(t)
	a := e.login()
	assert.Contains(t, a.getPage("/admin/settings/pristup").Body.String(), "Vypnout přihlášení do administrace")

	assert.Contains(t, a.post("/admin/settings/open", url.Values{"open": {"1"}, "current": {"nope"}}).Header().Get("Location"), "err=", "needs the PIN")
	assert.Equal(t, 303, e.get("/admin/titles").Code)
	assert.Equal(t, "/admin/login", e.get("/admin/titles").Header().Get("Location"), "still closed")

	w := a.post("/admin/settings/open", url.Values{"open": {"1"}, "current": {pin}})
	require.Contains(t, w.Header().Get("Location"), "ok=")
	v, _, _ := e.store.Setting(context.Background(), "admin_open")
	assert.Equal(t, "1", v)

	// a visitor without any cookie gets in, and the forms work (a session is opened for them)
	w = e.get("/admin/titles")
	require.Equal(t, 200, w.Code)
	cookies := w.Result().Cookies()
	require.NotEmpty(t, cookies)
	csrf := csrfRe.FindStringSubmatch(w.Body.String())
	require.Len(t, csrf, 2)
	form := url.Values{"theme": {"light"}, "_csrf": {csrf[1]}}
	r := httptest.NewRequest("POST", "/admin/settings", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(cookies[0])
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	assert.Equal(t, 303, rec.Code, "the form is accepted")
	assert.Equal(t, "/admin/titles", e.get("/admin/login").Header().Get("Location"), "no login page")

	// a stale cookie does not get in the way
	r = httptest.NewRequest("GET", "/admin/titles", nil)
	r.AddCookie(&http.Cookie{Name: "videosat_session", Value: "stale"})
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	assert.Equal(t, 200, rec.Code)

	// the API still needs its token
	r = httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	assert.Equal(t, 401, rec.Code)

	// and the login can be required again
	require.Contains(t, a.post("/admin/settings/open", url.Values{"open": {"0"}}).Header().Get("Location"), "ok=")
	assert.Equal(t, "/admin/login", e.get("/admin/titles").Header().Get("Location"))
}

func TestAPIWithoutToken(t *testing.T) {
	e := newEnv(t)
	a := e.login()
	call := func(method, path, hdr string) int {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		if hdr != "" {
			r.Header.Set("X-Videosat", hdr)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		return rec.Code
	}
	assert.Equal(t, 401, call("GET", "/api/v1/admin/stats", ""))

	assert.Contains(t, a.post("/admin/settings/api-open", url.Values{"open": {"1"}, "current": {"nope"}}).Header().Get("Location"), "err=")
	assert.Equal(t, 401, call("GET", "/api/v1/admin/stats", ""), "still closed")
	require.Contains(t, a.post("/admin/settings/api-open", url.Values{"open": {"1"}, "current": {pin}}).Header().Get("Location"), "ok=")
	v, _, _ := e.store.Setting(context.Background(), "api_open")
	assert.Equal(t, "1", v)

	assert.Equal(t, 200, call("GET", "/api/v1/admin/stats", ""), "reading needs nothing")
	assert.Equal(t, 401, call("POST", "/api/v1/restart", ""), "a write without the custom header is refused (a page of another site cannot send it)")
	assert.Equal(t, 202, call("POST", "/api/v1/restart", "1"))

	require.Contains(t, a.post("/admin/settings/api-open", url.Values{"open": {"0"}}).Header().Get("Location"), "ok=")
	assert.Equal(t, 401, call("GET", "/api/v1/admin/stats", ""))
}

func TestSettingsArePagesOfTheirOwn(t *testing.T) {
	a := newEnv(t).login()
	overview := a.getPage("/admin/settings").Body.String()
	assert.Contains(t, overview, "Počet titulů")
	assert.NotContains(t, overview, "name=\"theme\"", "the overview has no forms of the other sections")
	for _, sec := range []string{"vzhled", "videa", "pristup"} {
		w := a.getPage("/admin/settings/" + sec)
		assert.Equal(t, 200, w.Code, sec)
		assert.Contains(t, w.Body.String(), `href="/admin/settings/`+sec+`" class="on"`, sec)
	}
	assert.Contains(t, a.getPage("/admin/settings/vzhled").Body.String(), `name="theme"`)
	assert.NotContains(t, a.getPage("/admin/settings/vzhled").Body.String(), `name="video_dir"`)
	assert.Contains(t, a.getPage("/admin/settings/vzhled").Body.String(), "Nahrát nové pozadí", "the background is on the appearance page")
	assert.Equal(t, 301, a.getPage("/admin/settings/pozadi").Code, "the old address of the background")
	assert.Equal(t, 404, a.getPage("/admin/settings/nic").Code)
}

func TestSeriesTilePlaysWhereTheViewerStopped(t *testing.T) {
	e := newEnvWith(t, nil, nil)
	e.seed(series("Gama", ep("https://example.org/g1", 11), ep("https://example.org/g2", 40), ep("https://example.org/g3", 12)))
	id := itoa(e.srv.Catalog().Snapshot().List(catalogQuery())[0].ID)
	where := func(q string) string {
		w := e.get("/play?s=" + id + q)
		require.Equal(t, 302, w.Code)
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w.Header().Get("Location")
	}
	report := func(ep, s, d string) {
		r := httptest.NewRequest("POST", "/position?e="+ep, strings.NewReader("s="+s+"&d="+d))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		require.Equal(t, 204, rec.Code)
	}

	assert.Equal(t, "/play?e=1", where(""), "nothing played: the first episode")

	e.get("/play?e=1") // played, remembered as the last one
	report("1", "500", "660")
	assert.Equal(t, "/play?e=1", where(""), "not finished: it goes on")

	report("1", "650", "660") // watched to the end
	assert.Equal(t, "/play?e=2", where(""), "finished: the next one")
	assert.Equal(t, "/play?e=3", where("&dur=short"), "the filter skips the long episode when looking for the next one")

	e.get("/play?e=4") // the last episode of the series (season 2), watched to the end
	assert.Equal(t, "/play?e=1", where(""), "watched to the end: from the start again")

	assert.Equal(t, 404, e.get("/play?s=9999").Code)
	assert.Contains(t, e.get("/").Body.String(), `href="/play?s=`+id+`"`, "the tile of the catalog")
}

func TestTitleActionsGoToTheQueueAndShowThereWhenTheyFail(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Alfa", "https://example.org/alfa", 80), film("Beta", "https://example.org/beta", 80))
	a := e.login()
	ids := []string{}
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		ids = append(ids, itoa(it.ID))
	}

	w := a.post("/admin/importer/rescan", url.Values{"title": ids, "do": {"metadata"}, "back": {"?q=x"}})
	require.Equal(t, 303, w.Code)
	loc := w.Header().Get("Location")
	assert.True(t, strings.HasPrefix(loc, "/admin/titles?q=x"), loc)
	assert.Contains(t, loc, "ok=", "a flash with the number of queued tasks")

	again := a.post("/admin/importer/rescan", url.Values{"title": ids, "do": {"metadata"}})
	assert.Contains(t, again.Header().Get("Location"), "ok=", "the same tasks are not queued twice")

	// the tasks are in the state of the queue page (the importer is not started in this test, so they wait)
	body := a.getPage("/admin/importer/state.json").Body.String()
	assert.Contains(t, body, `"tasks":[`)
	assert.Contains(t, body, `"update:`, "the old name of the action is an update")
	assert.NotContains(t, a.getPage("/admin/titles").Body.String(), "rescan-state", "no separate progress on the titles page")
	assert.Contains(t, a.getPage("/admin/importer").Body.String(), `id="rows"`)

	assert.Contains(t, a.post("/admin/importer/tasks/retry", url.Values{"ids": {"update:nope"}}).Body.String(), `"n":0`)
	assert.Contains(t, a.post("/admin/importer/tasks/dismiss", url.Values{"ids": {"update:nope"}}).Body.String(), `"n":0`)
}

func TestCatalogTileShowsHowFarTheViewerIs(t *testing.T) {
	e := newEnv(t)
	e.seed(film("Alfa", "https://example.org/alfa", 80), film("Beta", "https://example.org/beta", 80),
		series("Gama", ep("https://example.org/g1", 11), ep("https://example.org/g2", 12)))
	ids := map[string]int64{}
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		ids[it.Name] = it.ID
	}
	report := func(q, form string) {
		r := httptest.NewRequest("POST", "/position?"+q, strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		require.Equal(t, 204, rec.Code)
	}
	bars := func() int { return strings.Count(e.get("/").Body.String(), `class="watch"`) }
	assert.Zero(t, bars(), "nothing started")

	report("t="+itoa(ids["Alfa"]), "s=1200&d=4800") // a quarter of a film
	body := e.get("/").Body.String()
	assert.Equal(t, 1, bars())
	assert.Contains(t, body, `value="25"`, "a film: how far the position is")

	report("t="+itoa(ids["Alfa"]), "s=4700&d=4800") // watched to the end: no bar, the position is gone
	assert.Zero(t, bars())

	// a series: the share of its episodes that were watched (three episodes in all: two seasons)
	report("e=1", "s=650&d=660") // the first episode of "Gama" is watched to the end
	body = e.get("/").Body.String()
	assert.Equal(t, 1, bars())
	assert.Contains(t, body, `value="33"`, "one episode of three")
	report("e=2", "s=330&d=660") // half of the second one
	assert.Contains(t, e.get("/").Body.String(), `value="50"`, "and half of another")
}

func TestPlayOfAFilmAndOfASeriesContinuesWhereTheViewerStopped(t *testing.T) {
	e := newEnvWith(t, nil, &fakeStreamer{host: "https://prehraj.to/"})
	e.seed(film("Alfa", "https://prehraj.to/alfa/bba9df9442a58b43", 80),
		series("Gama", ep("https://prehraj.to/g1", 11), ep("https://prehraj.to/g2", 12), ep("https://prehraj.to/g3", 13)))
	ids := map[string]int64{}
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		ids[it.Name] = it.ID
	}
	report := func(q, form string) {
		r := httptest.NewRequest("POST", "/position?"+q, strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		require.Equal(t, 204, rec.Code)
	}
	player := func(path string) string {
		w := e.get(path)
		require.Equal(t, 302, w.Code)
		loc := w.Header().Get("Location")
		if strings.HasPrefix(loc, "/play?") { // the series tile goes on to the episode first
			w = e.get(loc)
			loc = w.Header().Get("Location")
		}
		return loc
	}

	// a film: the player opens at the second where the viewer stopped
	film := "/play?t=" + itoa(ids["Alfa"])
	assert.NotContains(t, e.get(player(film)).Body.String(), "data-start", "not started")
	report("t="+itoa(ids["Alfa"]), "s=1500&d=4800")
	assert.Contains(t, e.get(player(film)).Body.String(), `data-start="1500"`)

	// a series: an episode that was started but not finished is continued, even if only a few seconds in
	tile := "/play?s=" + itoa(ids["Gama"])
	assert.Equal(t, "/watch?e=1", player(tile), "nothing was played: the first one")
	report("e=1", "s=4&d=660&p=330&c=1") // played for long enough: it counts
	assert.Equal(t, "/watch?e=1", player(tile), "started and left: the same episode again, not the next one")
	assert.Contains(t, e.get("/watch?e=1").Body.String(), `data-start="4"`)

	report("e=1", "s=640&d=660") // watched to the end
	assert.Equal(t, "/watch?e=2", player(tile), "finished: the next episode")
	report("e=2", "s=300&d=720&p=320&c=1")
	assert.Equal(t, "/watch?e=2", player(tile), "and an episode in the middle is continued")
	assert.Contains(t, e.get("/watch?e=2").Body.String(), `data-start="300"`)
}

func setupPost(e *env, f url.Values, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/admin/setup", strings.NewReader(f.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// A page of another site must not be able to choose the PIN of a fresh installation: the setup needs no cookie, so it checks where
// the request comes from.
func TestSetupRefusesAPostFromAnotherSite(t *testing.T) {
	e := newEnvFull(t, nil, nil, "", "")
	form := url.Values{"pin": {"abcdef"}, "again": {"abcdef"}}
	for name, h := range map[string]map[string]string{
		"another origin":       {"Origin": "http://evil.example"},
		"a sandboxed page":     {"Origin": "null"},
		"a cross-site request": {"Sec-Fetch-Site": "cross-site"},
	} {
		assert.Equal(t, 403, setupPost(e, form, h).Code, name)
	}
	assert.Equal(t, 200, e.get("/admin/setup").Code, "the setup is still open after the refused attempts")

	assert.Equal(t, 200, setupPost(e, form, map[string]string{"Origin": "http://example.com"}).Code, "the form of this server (the test host is example.com)")
}

// A PIN that could not be saved must not become the PIN: the owner can try again, and a restart does not lose a PIN that was accepted.
func TestSetupKeepsTheDoorOpenWhenThePINCannotBeSaved(t *testing.T) {
	e := newEnvFull(t, nil, nil, "", "")
	require.NoError(t, e.store.Close())
	w := setupPost(e, url.Values{"pin": {"abcdef"}, "again": {"abcdef"}}, nil)
	assert.Equal(t, 500, w.Code)
	assert.Equal(t, 200, e.get("/admin/setup").Code, "the setup is still offered, the PIN was not taken")
	assert.Equal(t, "/admin/setup", e.get("/admin/titles").Header().Get("Location"))
}

func playWith(e *env, path string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func playCount(t *testing.T, e *env, id int64) int {
	t.Helper()
	ti, err := e.store.GetTitle(context.Background(), id)
	require.NoError(t, err)
	return ti.PlayCount
}

// web/js/takeover.js asks /play whether the link has a player before it opens it in the page. For a link without one (a site that
// cannot be streamed) the answer must not count the play: the script then opens the link itself, and that is the one that counts.
func TestPlayProbeOfALinkWithoutAPlayerCountsNothing(t *testing.T) {
	e := newEnvWith(t, nil, &fakeStreamer{host: "https://prehraj.to/"})
	e.seed(film("Alfa", "https://prehraj.to/alfa", 80), film("Beta", "https://dafilms.cz/beta", 80))
	var alfa, beta int64
	for _, it := range e.srv.Catalog().Snapshot().List(catalogQuery()) {
		if it.Name == "Alfa" {
			alfa = it.ID
		} else {
			beta = it.ID
		}
	}
	probe := map[string]string{"X-Videosat-Probe": "1"}

	w := playWith(e, "/play?t="+itoa(beta), probe)
	assert.Equal(t, 204, w.Code, "no player for this link")
	assert.Empty(t, w.Header().Get("Location"), "and the probe does not follow the link to the other site")
	assert.Equal(t, 0, playCount(t, e, beta), "the probe counted nothing")

	assert.Equal(t, 302, playWith(e, "/play?t="+itoa(beta), nil).Code, "the click that follows opens the link")
	assert.Equal(t, 1, playCount(t, e, beta), "and counts the play once")

	// a link with a player: the probe is sent to the player like any request, and the play is counted there, not here
	w = playWith(e, "/play?t="+itoa(alfa), probe)
	assert.Equal(t, 302, w.Code)
	assert.Equal(t, "/watch?t="+itoa(alfa), w.Header().Get("Location"))
	assert.Equal(t, 0, playCount(t, e, alfa), "in the player a play counts after enough of it was played")
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"videosat/internal/auth"
	"videosat/internal/config"
	"videosat/internal/db"
	"videosat/internal/media"
)

const apiToken = "0123456789abcdef0123456789abcdef"

type env struct {
	t    *testing.T
	srv  *Server
	h    http.Handler
	cfg  *config.Config
	data string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, AdminPIN: "1234", APIToken: apiToken,
		MaxPosterBytes: 1 << 20, MaxPosterPx: 1200, MaxPreviewBytes: 1536 << 10, MaxPreviewPx: 480,
		MaxBackgroundBytes: 2 << 20, MaxBackgroundPx: 1920, MaxBackgroundUploadBytes: 20 << 20}
	require.NoError(t, cfg.EnsureDirs())
	st, err := db.Open(context.Background(), ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { st.Close() })
	srv := New(cfg, st, media.New(cfg, st), auth.New("1234", apiToken),
		fstest.MapFS{"index.html": {Data: []byte("<html>")}}, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, srv.Reload(context.Background()))
	return &env{t: t, srv: srv, h: srv.Handler(), cfg: cfg, data: dir}
}

// do sends a request with the Bearer token; body is JSON (or nil).
func (e *env) do(method, path string, body any) *httptest.ResponseRecorder {
	return e.doAs(apiToken, method, path, body)
}

func (e *env) doAs(token, method, path string, body any) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(e.t, err)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m), w.Body.String())
	return m
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	return decodeBody(t, w)["error"].(map[string]any)["code"].(string)
}

func (e *env) createFilm(name, url string) map[string]any {
	w := e.do("POST", "/api/v1/titles", map[string]any{"type": "film", "name": name, "url": url, "runtime_min": 80, "tags": []string{"Pohádky"}})
	require.Equal(e.t, 201, w.Code, w.Body.String())
	return decodeBody(e.t, w)
}

func TestAuthRequiredForWritesNotReads(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, 200, e.doAs("", "GET", "/api/v1/titles", nil).Code)
	assert.Equal(t, 200, e.doAs("", "GET", "/healthz", nil).Code)
	w := e.doAs("", "POST", "/api/v1/titles", map[string]any{"type": "film"})
	assert.Equal(t, 401, w.Code)
	assert.Equal(t, "unauthorized", errCode(t, w))
	assert.Equal(t, 401, e.doAs("", "GET", "/api/v1/admin/stats", nil).Code)
}

func TestSessionWriteNeedsCSRFHeader(t *testing.T) {
	e := newEnv(t)
	r := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"pin":"1234"}`))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	require.Equal(t, 204, w.Code)
	cookie := w.Result().Cookies()[0]

	body := `{"type":"film","name":"A","url":"https://example.org/a","runtime_min":5}`
	r = httptest.NewRequest("POST", "/api/v1/titles", strings.NewReader(body))
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	assert.Equal(t, 401, w.Code, "without X-Videosat")

	r = httptest.NewRequest("POST", "/api/v1/titles", strings.NewReader(body))
	r.AddCookie(cookie)
	r.Header.Set("X-Videosat", "1")
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	assert.Equal(t, 201, w.Code, w.Body.String())
}

func TestLoginWrongPinAndRateLimit(t *testing.T) {
	e := newEnv(t)
	post := func(pin string) int {
		r := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"pin":"`+pin+`"}`))
		r.RemoteAddr = "9.9.9.9:1234"
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 5; i++ {
		assert.Equal(t, 401, post("bad"))
	}
	assert.Equal(t, 429, post("1234"))
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	w := e.doAs("", "GET", "/healthz", nil)
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
	assert.Equal(t, "default-src 'self'; img-src 'self' data: https://thumb.prehrajto.cz; media-src 'self' https://*.premiumcdn.net", w.Header().Get("Content-Security-Policy"))
}

func TestCreateFilmAndDerivedSource(t *testing.T) {
	e := newEnv(t)
	got := e.createFilm("Film", "https://prehraj.to/x")
	assert.Equal(t, "prehrajto", got["source"])
	assert.Equal(t, []any{"pohádky"}, got["tags"])
}

func TestValidationErrorsAreCzechAndPerField(t *testing.T) {
	e := newEnv(t)
	w := e.do("POST", "/api/v1/titles", map[string]any{"type": "film", "name": "A", "url": "https://x.org/a", "runtime_min": 700})
	assert.Equal(t, 400, w.Code)
	fields := decodeBody(t, w)["error"].(map[string]any)["fields"].(map[string]any)
	assert.Equal(t, "musí být 1–600", fields["runtime_min"])
}

func TestDuplicateURLAcrossTitlesAndEpisodes(t *testing.T) {
	e := newEnv(t)
	e.createFilm("Film", "https://example.org/dup")
	w := e.do("POST", "/api/v1/titles", map[string]any{"type": "video", "name": "V", "url": "https://example.org/dup", "runtime_min": 3})
	assert.Equal(t, 409, w.Code)
	assert.Equal(t, "duplicate", errCode(t, w))
	assert.Equal(t, "Film", decodeBody(t, w)["error"].(map[string]any)["existing"].(map[string]any)["name"])

	s := e.do("POST", "/api/v1/titles", map[string]any{"type": "series", "name": "S",
		"seasons": []any{map[string]any{"episodes": []any{map[string]any{"url": "https://example.org/ep1"}}}}})
	require.Equal(t, 201, s.Code, s.Body.String())
	w = e.do("POST", "/api/v1/titles", map[string]any{"type": "film", "name": "F2", "url": "https://example.org/ep1", "runtime_min": 3})
	assert.Equal(t, 409, w.Code, "URL epizody koliduje s titulem")
}

func TestNestedSeriesCreateIsAtomic(t *testing.T) {
	e := newEnv(t)
	w := e.do("POST", "/api/v1/titles", map[string]any{"type": "series", "name": "S",
		"seasons": []any{map[string]any{"number": 1, "episodes": []any{
			map[string]any{"url": "https://example.org/a"},
			map[string]any{"url": "https://example.org/a"}, // duplicate within the input
		}}}})
	assert.Equal(t, 409, w.Code)
	list := decodeBody(t, e.do("GET", "/api/v1/titles", nil))
	assert.EqualValues(t, 0, list["total"], "nothing was written")
}

func TestPatchMergeSemantics(t *testing.T) {
	e := newEnv(t)
	created := e.createFilm("Film", "https://example.org/a")
	id := int(created["id"].(float64))
	e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"year": 2001, "description": "popis"})

	w := e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"description": nil, "tags": []string{"a", "b"}})
	require.Equal(t, 200, w.Code, w.Body.String())
	got := decodeBody(t, w)
	assert.EqualValues(t, 2001, got["year"], "an omitted field is unchanged")
	assert.Nil(t, got["description"], "null clears the field")
	assert.Equal(t, []any{"a", "b"}, got["tags"], "tags replace the list")

	w = e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"type": "series"})
	assert.Equal(t, 400, w.Code, "the type does not change")
}

func TestCollectionsAreStoredTrimmedAndCleared(t *testing.T) {
	e := newEnv(t)
	id := int(e.createFilm("Film", "https://example.org/a")["id"].(float64))
	w := e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"collections": []string{"  Hajao Mijazaki ", "Ghibli", "Ghibli"}})
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Equal(t, []any{"Ghibli", "Hajao Mijazaki"}, decodeBody(t, w)["collections"], "trimmed, without duplicates, sorted")
	assert.Equal(t, []any{"Ghibli", "Hajao Mijazaki"}, decodeBody(t, e.do("GET", "/api/v1/titles/"+itoa(id), nil))["collections"])
	w = e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"collections": []string{}})
	assert.Equal(t, []any{}, decodeBody(t, w)["collections"], "an empty list clears it")
	w = e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"collections": []string{strings.Repeat("x", 101)}})
	assert.Equal(t, 400, w.Code)
}

func itoa(i int) string { return strconv.Itoa(i) }

func (e *env) newSeries() (titleID, seasonID int) {
	w := e.do("POST", "/api/v1/titles", map[string]any{"type": "series", "name": "Seriál",
		"seasons": []any{map[string]any{"number": 1}}})
	require.Equal(e.t, 201, w.Code, w.Body.String())
	d := decodeBody(e.t, w)
	return int(d["id"].(float64)), int(d["seasons"].([]any)[0].(map[string]any)["id"].(float64))
}

func TestBulkEpisodes(t *testing.T) {
	e := newEnv(t)
	_, sid := e.newSeries()
	path := "/api/v1/seasons/" + itoa(sid) + "/episodes"
	ep := func(n string, rt int) map[string]any {
		return map[string]any{"name": n, "url": "https://example.org/" + n, "runtime_min": rt}
	}

	w := e.do("POST", path, map[string]any{"episodes": []any{ep("a", 11), ep("b", 12)}})
	require.Equal(t, 201, w.Code, w.Body.String())
	created := decodeBody(t, w)["created"].([]any)
	assert.EqualValues(t, 1, created[0].(map[string]any)["number"])
	assert.EqualValues(t, 2, created[1].(map[string]any)["number"], "numbering is computed")

	t.Run("duplicate rolls back everything", func(t *testing.T) {
		w := e.do("POST", path, map[string]any{"episodes": []any{ep("c", 5), ep("a", 11)}})
		assert.Equal(t, 409, w.Code)
		body := decodeBody(t, w)
		assert.Len(t, body["conflicts"], 1)
		assert.EqualValues(t, 1, body["conflicts"].([]any)[0].(map[string]any)["index"])
		again := e.do("POST", path, map[string]any{"episodes": []any{ep("c", 5)}})
		assert.Equal(t, 201, again.Code, "c was not written in the failed attempt")
	})

	t.Run("skip_duplicates writes the rest", func(t *testing.T) {
		w := e.do("POST", path+"?skip_duplicates=true", map[string]any{"episodes": []any{ep("a", 11), ep("d", 7)}})
		require.Equal(t, 201, w.Code, w.Body.String())
		body := decodeBody(t, w)
		assert.Len(t, body["created"], 1)
		assert.Len(t, body["skipped"], 1)
	})

	t.Run("invalid row reports index and field", func(t *testing.T) {
		w := e.do("POST", path, map[string]any{"episodes": []any{ep("e", 5), map[string]any{"url": "nope"}}})
		assert.Equal(t, 400, w.Code)
		errs := decodeBody(t, w)["errors"].([]any)
		assert.EqualValues(t, 1, errs[0].(map[string]any)["index"])
		assert.Equal(t, "url", errs[0].(map[string]any)["field"])
	})
}

func TestEpisodeNumberSwapAndDeleteCascade(t *testing.T) {
	e := newEnv(t)
	tid, sid := e.newSeries()
	w := e.do("POST", "/api/v1/seasons/"+itoa(sid)+"/episodes", map[string]any{"episodes": []any{
		map[string]any{"url": "https://example.org/1"}, map[string]any{"url": "https://example.org/2"}}})
	created := decodeBody(t, w)["created"].([]any)
	second := int(created[1].(map[string]any)["id"].(float64))

	w = e.do("PATCH", "/api/v1/episodes/"+itoa(second), map[string]any{"number": 1})
	require.Equal(t, 200, w.Code, w.Body.String())
	detail := decodeBody(t, e.do("GET", "/api/v1/titles/"+itoa(tid), nil))
	eps := detail["seasons"].([]any)[0].(map[string]any)["episodes"].([]any)
	assert.Equal(t, "https://example.org/2", eps[0].(map[string]any)["url"], "the episodes were swapped")

	require.Equal(t, 204, e.do("DELETE", "/api/v1/titles/"+itoa(tid), nil).Code)
	assert.Equal(t, 404, e.doAs("", "GET", "/api/v1/titles/"+itoa(tid), nil).Code)
	assert.Equal(t, 404, e.do("PATCH", "/api/v1/episodes/"+itoa(second), map[string]any{"number": 3}).Code, "the episodes disappeared by cascade")
}

func TestListFiltersAndFacetsOverAPI(t *testing.T) {
	e := newEnv(t)
	e.createFilm("Čáp", "https://example.org/1")
	w := e.do("POST", "/api/v1/titles", map[string]any{"type": "video", "name": "Video", "url": "https://example.org/2", "runtime_min": 5, "audio_lang": "en"})
	require.Equal(t, 201, w.Code)

	list := decodeBody(t, e.do("GET", "/api/v1/titles?type=video&dur=short", nil))
	assert.EqualValues(t, 1, list["total"])
	list = decodeBody(t, e.do("GET", "/api/v1/titles?q=cap", nil))
	assert.EqualValues(t, 1, list["total"])
	assert.Equal(t, 400, e.do("GET", "/api/v1/titles?dur=weird", nil).Code)

	f := decodeBody(t, e.do("GET", "/api/v1/filters?type=film", nil))
	langs := f["languages"].([]any)
	assert.Len(t, langs, 1, "the film has no language, en is from the video; the language facet counts with the type film")
	assert.EqualValues(t, 0, langs[0].(map[string]any)["count"])
}

func TestTagRenameMergesAndDelete(t *testing.T) {
	e := newEnv(t)
	e.createFilm("A", "https://example.org/a") // tag "pohádky" (lowercased)
	w := e.do("POST", "/api/v1/titles", map[string]any{"type": "film", "name": "B", "url": "https://example.org/b", "runtime_min": 5, "tags": []string{"jiné"}})
	require.Equal(t, 201, w.Code)

	tags := decodeBody(t, e.doAs("", "GET", "/api/v1/tags", nil))["items"].([]any)
	var otherID int
	for _, tg := range tags {
		if tg.(map[string]any)["name"] == "jiné" {
			otherID = int(tg.(map[string]any)["id"].(float64))
		}
	}
	require.Equal(t, 204, e.do("PATCH", "/api/v1/tags/"+itoa(otherID), map[string]any{"name": "Pohádky"}).Code)
	list := decodeBody(t, e.do("GET", "/api/v1/titles?tag=pohádky", nil))
	assert.EqualValues(t, 2, list["total"], "after the merge both titles have the tag pohádky")
}

func multipartBody(t *testing.T, kind, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	require.NoError(t, mw.WriteField("kind", kind))
	fw, err := mw.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = fw.Write(content)
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	return &buf, mw.FormDataContentType()
}

func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, nil))
	return buf.Bytes()
}

func gifBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	var buf bytes.Buffer
	require.NoError(t, gif.Encode(&buf, img, nil))
	return buf.Bytes()
}

func (e *env) upload(kind string, content []byte) *httptest.ResponseRecorder {
	body, ct := multipartBody(e.t, kind, "x", content)
	r := httptest.NewRequest("POST", "/api/v1/media", body)
	r.Header.Set("Content-Type", ct)
	r.Header.Set("Authorization", "Bearer "+apiToken)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestMediaUploadChecks(t *testing.T) {
	e := newEnv(t)
	tests := []struct {
		name    string
		kind    string
		content []byte
		status  int
		code    string
	}{
		{"valid poster", "poster", jpegBytes(t, 100, 50), 201, ""},
		{"valid preview gif", "preview", gifBytes(t, 100, 50), 201, ""},
		{"poster over pixel limit is shrunk", "poster", jpegBytes(t, 1300, 10), 201, ""},
		{"preview over pixel limit", "preview", gifBytes(t, 500, 10), 400, "validation_failed"},
		{"gif as poster", "poster", gifBytes(t, 10, 10), 415, "unsupported_media"},
		{"jpeg as preview", "preview", jpegBytes(t, 10, 10), 415, "unsupported_media"},
		{"text file", "poster", []byte("hello world"), 415, "unsupported_media"},
		{"bad kind", "banner", jpegBytes(t, 10, 10), 400, "validation_failed"},
		{"poster over byte limit is re-encoded", "poster", append(jpegBytes(t, 10, 10), make([]byte, 1<<20)...), 201, ""},
		{"poster over upload limit", "poster", append(jpegBytes(t, 10, 10), make([]byte, 21<<20)...), 413, "too_large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := e.upload(tt.kind, tt.content)
			assert.Equal(t, tt.status, w.Code, w.Body.String())
			if tt.code != "" {
				assert.Equal(t, tt.code, errCode(t, w))
			}
		})
	}
	entries, _ := os.ReadDir(e.cfg.MediaTmpDir())
	assert.Empty(t, entries, "no leftovers in media/.tmp")
}

func TestMediaLifecycleInUseAndServing(t *testing.T) {
	e := newEnv(t)
	up := decodeBody(t, e.upload("poster", jpegBytes(t, 40, 30)))
	file := up["file"].(string)
	assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{16}\.jpg$`), file)

	w := e.doAs("", "GET", "/media/"+file, nil)
	assert.Equal(t, 200, w.Code)
	assert.Contains(t, w.Header().Get("Cache-Control"), "immutable")
	assert.Equal(t, 404, e.doAs("", "GET", "/media/..%2Fcatalog.db", nil).Code)
	assert.Equal(t, 404, e.doAs("", "GET", "/media/.tmp", nil).Code)

	w = e.do("POST", "/api/v1/titles", map[string]any{"type": "film", "name": "F", "url": "https://example.org/f", "runtime_min": 5, "poster_file": file})
	require.Equal(t, 201, w.Code, w.Body.String())
	tid := int(decodeBody(t, w)["id"].(float64))
	assert.Equal(t, "/media/"+file, decodeBody(t, w)["poster_url"])

	w = e.do("DELETE", "/api/v1/media/"+file, nil)
	assert.Equal(t, 409, w.Code)
	assert.Equal(t, "in_use", errCode(t, w))

	w = e.do("POST", "/api/v1/titles", map[string]any{"type": "film", "name": "G", "url": "https://example.org/g", "runtime_min": 5, "poster_file": "0000000000000000.jpg"})
	assert.Equal(t, 400, w.Code, "a nonexistent media file")

	require.Equal(t, 204, e.do("DELETE", "/api/v1/titles/"+itoa(tid), nil).Code)
	assert.Equal(t, 204, e.do("DELETE", "/api/v1/media/"+file, nil).Code)
	_, err := os.Stat(filepath.Join(e.cfg.MediaDir(), file))
	assert.True(t, os.IsNotExist(err))
}

func TestMediaImportFromIncoming(t *testing.T) {
	e := newEnv(t)
	in := e.cfg.IncomingDir()
	require.NoError(t, os.WriteFile(filepath.Join(in, "ok.jpg"), jpegBytes(t, 50, 50), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(in, "anim.gif"), gifBytes(t, 50, 50), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(in, "bad.jpg"), []byte("not an image"), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(in, "subdir"), 0o755))
	secret := filepath.Join(e.data, "secret.jpg")
	require.NoError(t, os.WriteFile(secret, jpegBytes(t, 50, 50), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(in, "link.jpg")))

	w := e.do("POST", "/api/v1/media/import", nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	res := decodeBody(t, w)
	assert.Len(t, res["imported"], 2)
	rejected := map[string]string{}
	for _, r := range res["rejected"].([]any) {
		rejected[r.(map[string]any)["name"].(string)] = r.(map[string]any)["reason"].(string)
	}
	assert.Contains(t, rejected, "bad.jpg")
	assert.Contains(t, rejected, "subdir")
	assert.Contains(t, rejected, "link.jpg", "a symlink is not imported")
	assert.FileExists(t, filepath.Join(in, "bad.jpg"), "a rejected file stays")
	assert.NoFileExists(t, filepath.Join(in, "ok.jpg"), "an imported file is removed")

	w = e.do("POST", "/api/v1/media/import", map[string]any{"files": []any{map[string]any{"name": "../secret.jpg"}}})
	assert.Contains(t, w.Body.String(), "neplatný název souboru")
	assert.FileExists(t, secret)

	items := decodeBody(t, e.do("GET", "/api/v1/media", nil))["items"].([]any)
	assert.Len(t, items, 2)
	kinds := map[string]bool{}
	for _, it := range items {
		kinds[it.(map[string]any)["kind"].(string)] = true
	}
	assert.Equal(t, map[string]bool{"poster": true, "preview": true}, kinds, "kind is derived from the extension")
}

func TestAdminStatsAndBackup(t *testing.T) {
	e := newEnv(t)
	e.createFilm("A", "https://example.org/a")
	st := decodeBody(t, e.do("GET", "/api/v1/admin/stats", nil))
	assert.EqualValues(t, 1, st["titles"])
	assert.Equal(t, "test", st["version"])

	w := e.do("GET", "/api/v1/admin/backup", nil)
	assert.Equal(t, 200, w.Code)
	assert.True(t, bytes.HasPrefix(w.Body.Bytes(), []byte("SQLite format 3")))
}

func TestUnknownAPIPathIsJSON404(t *testing.T) {
	e := newEnv(t)
	w := e.doAs("", "GET", "/api/v1/nope", nil)
	assert.Equal(t, 404, w.Code)
	assert.Equal(t, "not_found", errCode(t, w))
}

// Contract: the spec is valid YAML and every route in the route table is in openapi.yaml and vice versa.
func TestOpenAPIMatchesRouteTable(t *testing.T) {
	e := newEnv(t)
	inCode := map[string]bool{}
	for _, rt := range e.srv.Routes() {
		inCode[strings.ToLower(rt.Method)+" "+rt.Path] = true
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(openapiSpec, &spec), "openapi.yaml must be valid YAML")
	inSpec := map[string]bool{}
	for path, ops := range spec.Paths {
		for method := range ops {
			switch method {
			case "get", "post", "patch", "delete", "put":
				inSpec[method+" "+path] = true
			}
		}
	}
	assert.Equal(t, inCode, inSpec)
}

func TestTitleDetailFiltersEpisodesByDuration(t *testing.T) {
	e := newEnv(t)
	tid, sid := e.newSeries()
	e.do("POST", "/api/v1/seasons/"+itoa(sid)+"/episodes", map[string]any{"episodes": []any{
		map[string]any{"url": "https://example.org/1", "runtime_min": 30},
		map[string]any{"url": "https://example.org/2", "runtime_min": 31},
		map[string]any{"url": "https://example.org/3"},
	}})
	count := func(q string) int {
		d := decodeBody(t, e.doAs("", "GET", "/api/v1/titles/"+itoa(tid)+q, nil))
		return len(d["seasons"].([]any)[0].(map[string]any)["episodes"].([]any))
	}
	assert.Equal(t, 3, count(""))
	assert.Equal(t, 1, count("?dur=short"), "30 minutes is still short")
	assert.Equal(t, 1, count("?dur=long"), "31 minutes is long")
}

func TestBackgroundSettingLifecycle(t *testing.T) {
	e := newEnv(t)
	assert.Nil(t, decodeBody(t, e.doAs("", "GET", "/api/v1/settings", nil))["background_url"])

	up := e.upload("background", jpegBytes(t, 1920, 1080))
	require.Equal(t, 201, up.Code, up.Body.String())
	file := decodeBody(t, up)["file"].(string)
	big := e.upload("background", jpegBytes(t, 3000, 2000))
	require.Equal(t, 201, big.Code, "velké pozadí se zmenší místo odmítnutí: "+big.Body.String())
	resized := decodeBody(t, big)
	assert.EqualValues(t, 1920, resized["width"], "the longer side was shrunk to the limit")
	assert.EqualValues(t, 1280, resized["height"], "the aspect ratio stayed")
	assert.Regexp(t, `\.jpg$`, resized["file"])
	assert.Equal(t, 413, e.upload("background", append(jpegBytes(t, 10, 10), make([]byte, 21<<20)...)).Code, "over the upload file limit")

	poster := decodeBody(t, e.upload("poster", jpegBytes(t, 10, 10)))["file"].(string)
	assert.Equal(t, 400, e.do("PATCH", "/api/v1/settings", map[string]any{"background_file": poster}).Code, "a poster is not a background")
	assert.Equal(t, 401, e.doAs("", "PATCH", "/api/v1/settings", map[string]any{"background_file": file}).Code)

	w := e.do("PATCH", "/api/v1/settings", map[string]any{"background_file": file})
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Equal(t, "/media/"+file, decodeBody(t, e.doAs("", "GET", "/api/v1/settings", nil))["background_url"])
	assert.Equal(t, 409, e.do("DELETE", "/api/v1/media/"+file, nil).Code, "a background in use cannot be deleted")

	require.Equal(t, 200, e.do("PATCH", "/api/v1/settings", map[string]any{"background_file": nil}).Code)
	assert.Equal(t, 204, e.do("DELETE", "/api/v1/media/"+file, nil).Code)
}

func TestBulkEpisodesDryRunWritesNothing(t *testing.T) {
	e := newEnv(t)
	_, sid := e.newSeries()
	path := "/api/v1/seasons/" + itoa(sid) + "/episodes"
	e.do("POST", path, map[string]any{"episodes": []any{map[string]any{"url": "https://example.org/a"}}})

	w := e.do("POST", path+"?dry_run=true", map[string]any{"episodes": []any{
		map[string]any{"url": "https://example.org/a"}, map[string]any{"url": "https://example.org/b"}, map[string]any{"url": "bad"}}})
	require.Equal(t, 200, w.Code, w.Body.String())
	body := decodeBody(t, w)
	assert.Len(t, body["conflicts"], 1)
	assert.Len(t, body["errors"], 1)
	assert.Len(t, body["created"], 1)

	ok := e.do("POST", path, map[string]any{"episodes": []any{map[string]any{"url": "https://example.org/b"}}})
	assert.Equal(t, 201, ok.Code, "dry_run nezapsal b")
}

func TestPagingSetting(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, "pages", decodeBody(t, e.doAs("", "GET", "/api/v1/settings", nil))["paging"])
	assert.Equal(t, 400, e.do("PATCH", "/api/v1/settings", map[string]any{"paging": "infinite"}).Code)
	require.Equal(t, 200, e.do("PATCH", "/api/v1/settings", map[string]any{"paging": "scroll"}).Code)
	assert.Equal(t, "scroll", decodeBody(t, e.doAs("", "GET", "/api/v1/settings", nil))["paging"])
}

func TestThemeSetting(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, "dark", decodeBody(t, e.doAs("", "GET", "/api/v1/settings", nil))["theme"])
	assert.Equal(t, 400, e.do("PATCH", "/api/v1/settings", map[string]any{"theme": "neon"}).Code)
	require.Equal(t, 200, e.do("PATCH", "/api/v1/settings", map[string]any{"theme": "light"}).Code)
	assert.Equal(t, "light", decodeBody(t, e.doAs("", "GET", "/api/v1/settings", nil))["theme"])
}

func TestRandomEpisodeRedirects(t *testing.T) {
	e := newEnv(t)
	tid, sid := e.newSeries()
	e.do("POST", "/api/v1/seasons/"+itoa(sid)+"/episodes", map[string]any{"episodes": []any{
		map[string]any{"url": "https://example.org/short", "runtime_min": 5},
		map[string]any{"url": "https://example.org/long", "runtime_min": 90},
	}})
	base := "/api/v1/titles/" + itoa(tid) + "/random-episode"

	seen := map[string]bool{}
	for i := 0; i < 60; i++ {
		w := e.doAs("", "GET", base, nil)
		require.Equal(t, 302, w.Code)
		seen[w.Header().Get("Location")] = true
	}
	assert.Len(t, seen, 2, "a random choice sooner or later returns both episodes")

	w := e.doAs("", "GET", base+"?dur=long", nil)
	assert.Equal(t, "https://example.org/long", w.Header().Get("Location"), "respects the duration filter")
	assert.Equal(t, "https://example.org/short", e.doAs("", "GET", base+"?dur=short", nil).Header().Get("Location"))
	assert.Equal(t, 400, e.doAs("", "GET", base+"?dur=x", nil).Code)

	film := e.createFilm("F", "https://example.org/film")
	assert.Equal(t, 404, e.doAs("", "GET", "/api/v1/titles/"+itoa(int(film["id"].(float64)))+"/random-episode", nil).Code)
}

func TestSuggestEndpoint(t *testing.T) {
	e := newEnv(t)
	e.createFilm("Zvířátka", "https://example.org/z")
	w := e.doAs("", "GET", "/api/v1/suggest?q=zvirat", nil)
	require.Equal(t, 200, w.Code)
	items := decodeBody(t, w)["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "title", items[0].(map[string]any)["kind"])
	assert.Equal(t, 400, e.doAs("", "GET", "/api/v1/suggest?q=a&limit=99", nil).Code)
	assert.Len(t, decodeBody(t, e.doAs("", "GET", "/api/v1/suggest?q=", nil))["items"], 0)
}

func TestSearchHistoryEndpoint(t *testing.T) {
	e := newEnv(t)
	assert.Len(t, decodeBody(t, e.doAs("", "GET", "/api/v1/search-history", nil))["items"], 0)
	require.NoError(t, e.srv.store.RecordSearch(context.Background(), "Pavouk"))
	require.NoError(t, e.srv.store.RecordSearch(context.Background(), "ovečka  shaun"))
	require.NoError(t, e.srv.store.RecordSearch(context.Background(), "PAVOUK")) // same query: only promote it
	items := decodeBody(t, e.doAs("", "GET", "/api/v1/search-history", nil))["items"].([]any)
	assert.Equal(t, []any{"PAVOUK", "ovečka shaun"}, items, "newest first, no duplicates, whitespace collapsed")
	assert.Equal(t, 400, e.doAs("", "GET", "/api/v1/search-history?limit=0", nil).Code)
}

func TestSearchHistoryCanBeDeleted(t *testing.T) {
	e := newEnv(t)
	for _, q := range []string{"Pavouk", "Ovečka", "Krteček"} {
		require.NoError(t, e.srv.store.RecordSearch(context.Background(), q))
	}
	del := func(path string, header bool) int {
		r := httptest.NewRequest("DELETE", path, nil)
		if header {
			r.Header.Set("X-Videosat", "1")
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	assert.Equal(t, 400, del("/api/v1/search-history?q=Pavouk", false), "without the header (a page of another origin cannot send it)")
	assert.Equal(t, 400, del("/api/v1/search-history", true), "neither q nor all")
	assert.Equal(t, 204, del("/api/v1/search-history?q=pavouk", true))
	items := decodeBody(t, e.doAs("", "GET", "/api/v1/search-history", nil))["items"].([]any)
	assert.Equal(t, []any{"Krteček", "Ovečka"}, items)
	assert.Equal(t, 204, del("/api/v1/search-history?all=1", true))
	assert.Len(t, decodeBody(t, e.doAs("", "GET", "/api/v1/search-history", nil))["items"], 0)
}

func TestDirectorIsStoredAndValidated(t *testing.T) {
	e := newEnv(t)
	id := int(e.createFilm("Film", "https://example.org/a")["id"].(float64))
	w := e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"director": " Hayao Miyazaki "})
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Equal(t, "Hayao Miyazaki", decodeBody(t, w)["director"])
	assert.Equal(t, 400, e.do("PATCH", "/api/v1/titles/"+itoa(id), map[string]any{"director": strings.Repeat("x", 201)}).Code)
}

// A patch with one invalid field changes nothing: before, the background was already removed when the theme was refused.
func TestSettingsPatchWithAnInvalidFieldChangesNothing(t *testing.T) {
	e := newEnv(t)
	up := e.upload("background", jpegBytes(t, 1920, 1080))
	require.Equal(t, 201, up.Code, up.Body.String())
	file := decodeBody(t, up)["file"].(string)
	require.Equal(t, 200, e.do("PATCH", "/api/v1/settings", map[string]any{"background_file": file, "theme": "light", "paging": "scroll"}).Code)

	for name, patch := range map[string]map[string]any{
		"an unknown theme after removing the background": {"background_file": nil, "theme": "neon"},
		"an unknown paging after changing the theme":     {"theme": "dark", "paging": "endless"},
		"a poster as the background with a valid theme":  {"background_file": decodeBody(t, e.upload("poster", jpegBytes(t, 10, 10)))["file"], "theme": "dark"},
		"a value of the wrong type":                      {"theme": "dark", "paging": 5},
	} {
		w := e.do("PATCH", "/api/v1/settings", patch)
		assert.Equal(t, 400, w.Code, name+": "+w.Body.String())
		got := decodeBody(t, e.doAs("", "GET", "/api/v1/settings", nil))
		assert.Equal(t, "/media/"+file, got["background_url"], name+": the background is still set")
		assert.Equal(t, "light", got["theme"], name+": the theme is unchanged")
		assert.Equal(t, "scroll", got["paging"], name+": the paging is unchanged")
	}
}

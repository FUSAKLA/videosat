package api

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer"
)

// withImporter turns the importer on for the test server (it is off by default).
func (e *env) withImporter() {
	e.t.Helper()
	svc, err := importer.New(importer.Options{Dir: e.t.TempDir(), Wanted: e.srv.store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Sink: &importer.StoreSink{Store: e.srv.store, Media: e.srv.media, Reload: e.srv.Reload}})
	require.NoError(e.t, err)
	e.srv.SetImporter(svc)
}

func TestWantedAPIIsOffWithoutTheImporter(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/api/v1/wanted", nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "not_found", errCode(t, w))
}

func TestWantedAPIRequiresAuth(t *testing.T) {
	e := newEnv(t)
	e.withImporter()
	assert.Equal(t, 401, e.doAs("", "GET", "/api/v1/wanted", nil).Code)
	assert.Equal(t, 401, e.doAs("", "POST", "/api/v1/wanted", map[string]any{"name": "X", "kind": "film"}).Code)
	assert.Equal(t, 401, e.doAs("", "DELETE", "/api/v1/wanted/film:x", nil).Code)
}

func TestWantedAPIAddsListsReplacesAndRemoves(t *testing.T) {
	e := newEnv(t)
	e.withImporter()

	empty := decodeBody(t, e.do("GET", "/api/v1/wanted", nil))
	assert.Equal(t, float64(0), empty["total"])
	assert.Equal(t, []any{}, empty["items"], "an empty list is [], not null")

	add := e.do("POST", "/api/v1/wanted", map[string]any{"name": "Můj soused Totoro", "kind": "film", "year": 1988, "dub": true, "aka": []string{"Totoro"}})
	require.Equal(t, http.StatusCreated, add.Code, add.Body.String())
	item := decodeBody(t, add)
	assert.Equal(t, "film:muj-soused-totoro", item["key"])
	assert.Equal(t, "queued", item["status"], "adding a title queues its import")

	list := decodeBody(t, e.do("GET", "/api/v1/wanted", nil))
	assert.Equal(t, float64(1), list["total"])
	assert.Equal(t, "film:muj-soused-totoro", list["items"].([]any)[0].(map[string]any)["key"])

	put := e.do("PUT", "/api/v1/wanted/film:muj-soused-totoro", map[string]any{"name": "Totoro", "kind": "film"})
	require.Equal(t, http.StatusOK, put.Code, put.Body.String())
	assert.Equal(t, "film:totoro", decodeBody(t, put)["key"])
	assert.Equal(t, float64(1), decodeBody(t, e.do("GET", "/api/v1/wanted", nil))["total"], "a rename replaces, it does not duplicate")

	assert.Equal(t, http.StatusNoContent, e.do("DELETE", "/api/v1/wanted/film:totoro", nil).Code)
	assert.Equal(t, float64(0), decodeBody(t, e.do("GET", "/api/v1/wanted", nil))["total"])
}

func TestWantedAPIRejectsInvalidEntries(t *testing.T) {
	e := newEnv(t)
	e.withImporter()
	for name, body := range map[string]map[string]any{
		"an unknown kind":   {"name": "X", "kind": "video"},
		"no name":           {"kind": "film"},
		"an unknown source": {"name": "X", "kind": "film", "source": "netflix"},
	} {
		w := e.do("POST", "/api/v1/wanted", body)
		assert.Equal(t, http.StatusBadRequest, w.Code, name)
		assert.Equal(t, "validation_failed", errCode(t, w), name)
	}
}

func TestWantedAPIProcessQueuesAgainOnlyWhatFailed(t *testing.T) {
	e := newEnv(t)
	e.withImporter()
	e.do("POST", "/api/v1/wanted", map[string]any{"name": "A", "kind": "film"})
	e.do("POST", "/api/v1/wanted", map[string]any{"name": "B", "kind": "film"})

	// both are queued already: only what failed, needs a look or is paused is queued again
	one := e.do("POST", "/api/v1/wanted/process", map[string]any{"keys": []string{"film:a"}})
	require.Equal(t, http.StatusAccepted, one.Code)
	assert.Equal(t, float64(0), decodeBody(t, one)["queued"])

	rest := e.do("POST", "/api/v1/wanted/process", nil)
	require.Equal(t, http.StatusAccepted, rest.Code)
	assert.Equal(t, float64(0), decodeBody(t, rest)["queued"])

	// adding the same title again replaces the waiting entry instead of duplicating it
	again := e.do("POST", "/api/v1/wanted", map[string]any{"name": "A", "kind": "film", "year": 2001})
	require.Equal(t, http.StatusCreated, again.Code)
	list := decodeBody(t, e.do("GET", "/api/v1/wanted", nil))
	assert.Equal(t, float64(2), list["total"])
}

func TestUndoReimportAPI(t *testing.T) {
	e := newEnv(t)
	e.withImporter()
	n := int(e.createFilm("Akt", "https://example.org/a")["id"].(float64))
	id := int64(n)
	path := "/api/v1/titles/" + itoa(n) + "/undo-reimport"

	assert.Equal(t, 401, e.doAs("", "POST", path, nil).Code)
	w := e.do("POST", path, nil)
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, "no_snapshot", errCode(t, w))

	require.NoError(t, e.srv.importer.SnapshotTitle(t.Context(), id))
	require.Equal(t, http.StatusOK, e.do("PATCH", "/api/v1/titles/"+itoa(n), map[string]any{"url": "https://example.org/b"}).Code)
	assert.Equal(t, http.StatusNoContent, e.do("POST", path, nil).Code)
	got := decodeBody(t, e.do("GET", "/api/v1/titles/"+itoa(n), nil))
	assert.Equal(t, "https://example.org/a", got["url"])
}

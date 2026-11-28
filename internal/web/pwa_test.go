package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ui "videosat/web"

	"videosat/internal/web"
)

func TestPWAFilesAreServed(t *testing.T) {
	h := web.Static(http.FS(ui.FS))
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	m := get("/manifest.webmanifest")
	require.Equal(t, 200, m.Code)
	assert.Contains(t, m.Header().Get("Content-Type"), "application/manifest+json")
	var man struct {
		Icons []struct{ Src string } `json:"icons"`
	}
	require.NoError(t, json.Unmarshal(m.Body.Bytes(), &man))
	for _, ic := range man.Icons {
		assert.Equal(t, 200, get(ic.Src).Code, ic.Src)
	}
	sw := get("/sw.js")
	assert.Equal(t, 200, sw.Code)
	assert.Contains(t, sw.Header().Get("Content-Type"), "javascript")
}

func TestTheAppleTouchIconIsAlsoAtTheRoot(t *testing.T) {
	h := web.Static(http.FS(fstest.MapFS{"icons/apple-touch-icon.png": {Data: []byte("png")}}))
	for _, p := range []string{"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png", "/icons/apple-touch-icon.png"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		assert.Equal(t, 200, w.Code, p)
		assert.Equal(t, "png", w.Body.String(), p)
	}
}

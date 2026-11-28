package pages_test

import (
	"context"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var reviewPath = regexp.MustCompile(`^/admin/data/import/[0-9a-f]{32}$`)

func exportOf(t *testing.T, a *admin, pass string) string {
	t.Helper()
	w := a.post("/admin/data/export", url.Values{"passphrase": {pass}, "passphrase2": {pass}})
	require.Equal(t, 200, w.Code)
	assert.Contains(t, w.Header().Get("Content-Disposition"), "attachment")
	return w.Body.String()
}

func TestAdminExportAndImportThroughThePages(t *testing.T) {
	src := newEnv(t)
	src.seed(film("Krtek", "https://example.org/krtek", 12, "pohádka"), series("Pat", ep("https://example.org/pat1", 8)))
	file := exportOf(t, src.login(), "")
	assert.Contains(t, file, `"name":"Krtek"`)

	dst := newEnv(t)
	a := dst.login()
	w := a.postMultipart("/admin/data/import", nil, "file", []byte(file))
	require.Equal(t, 303, w.Code)
	review := w.Header().Get("Location")
	require.Regexp(t, reviewPath, review)

	page := a.getPage(review).Body.String()
	assert.Contains(t, page, "<b>2</b> nových titulů")
	assert.Equal(t, 0, titleCount(t, dst), "nothing is written by the review")

	w = a.post(review, url.Values{"refresh": {"1"}})
	require.Equal(t, 303, w.Code)
	assert.Equal(t, "/admin/titles", strings.SplitN(w.Header().Get("Location"), "?", 2)[0])
	assert.Equal(t, 2, titleCount(t, dst))
	assert.Len(t, dst.srv.Catalog().Snapshot().List(catalogQuery()), 2, "the catalog is reloaded")

	assert.Equal(t, 303, a.post(review, url.Values{}).Code, "the same upload cannot be confirmed twice")
	assert.Contains(t, a.post(review, url.Values{}).Header().Get("Location"), "err=")
}

func TestAdminImportAsksWhichSideWinsInAConflict(t *testing.T) {
	src := newEnv(t)
	in := film("Krtek", "https://example.org/krtek", 12)
	in.Description = ptr("Popis ze souboru")
	src.seed(in)
	file := exportOf(t, src.login(), "")

	run := func(choice string) string {
		dst := newEnv(t)
		mine := film("Krtek", "https://example.org/krtek", 12)
		mine.Description = ptr("Můj popis")
		dst.seed(mine)
		a := dst.login()
		review := a.postMultipart("/admin/data/import", nil, "file", []byte(file)).Header().Get("Location")
		page := a.getPage(review).Body.String()
		assert.Contains(t, page, "Můj popis")
		assert.Contains(t, page, "Popis ze souboru")
		assert.Contains(t, page, `name="choice-0"`)
		form := url.Values{}
		if choice != "" {
			form.Set("choice-0", choice)
		}
		require.Equal(t, 303, a.post(review, form).Code)
		all, err := dst.store.LoadAll(context.Background())
		require.NoError(t, err)
		require.Len(t, all, 1)
		return *all[0].Description
	}
	assert.Equal(t, "Můj popis", run(""), "mine is the default")
	assert.Equal(t, "Popis ze souboru", run("theirs"))
}

func TestAdminImportOfEncryptedFileNeedsThePassphrase(t *testing.T) {
	src := newEnv(t)
	src.seed(film("Krtek", "https://example.org/krtek", 12))
	file := exportOf(t, src.login(), "heslo123")
	assert.NotContains(t, file, "example.org")

	a := newEnv(t).login()
	for name, pass := range map[string]string{"no passphrase": "", "wrong passphrase": "jine"} {
		w := a.postMultipart("/admin/data/import", map[string]string{"passphrase": pass}, "file", []byte(file))
		require.Equal(t, 303, w.Code, name)
		assert.Contains(t, w.Header().Get("Location"), "/admin/data?err=", name)
	}
	w := a.postMultipart("/admin/data/import", map[string]string{"passphrase": "heslo123"}, "file", []byte(file))
	assert.Regexp(t, reviewPath, w.Header().Get("Location"))
}

func TestAdminExportRefusesDifferentPassphrases(t *testing.T) {
	a := newEnv(t).login()
	w := a.post("/admin/data/export", url.Values{"passphrase": {"a"}, "passphrase2": {"b"}})
	assert.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "err=")
}

func TestAdminImportRefusesAFileThatIsNotACatalog(t *testing.T) {
	a := newEnv(t).login()
	w := a.postMultipart("/admin/data/import", nil, "file", []byte(`{"hello":"world"}`+"\n"))
	assert.Equal(t, 303, w.Code)
	assert.Contains(t, w.Header().Get("Location"), "err=")
}

func TestAdminExchangeNeedsLoginAndHasPage(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, 303, e.get("/admin/data").Code)
	assert.Contains(t, e.login().getPage("/admin/data").Body.String(), "Stáhnout export")
	assert.Contains(t, e.login().getPage("/admin/titles").Body.String(), `<a href="/admin/data">Export / import</a>`, "a tab of its own")
	assert.Contains(t, e.login().getPage("/admin/data").Body.String(), `<a href="/admin/data" class="active" aria-current="page">`)
}

func titleCount(t *testing.T, e *env) int {
	t.Helper()
	all, err := e.store.LoadAll(context.Background())
	require.NoError(t, err)
	return len(all)
}

// The bulk buttons of the review set the choice of the ordinary conflicts only: a locked title must stay on "skip" unless the owner
// changes it on its own. web/js/exchange.js looks for the radios inside section[data-group="conflict"], so the page has to keep
// the locked ones out of that group.
func TestAdminImportReviewKeepsLockedChoicesOutOfTheBulkGroup(t *testing.T) {
	src := newEnv(t)
	a, b := film("Krtek", "https://example.org/krtek", 12), film("Rumcajs", "https://example.org/rumcajs", 12)
	a.Description, b.Description = ptr("Popis ze souboru"), ptr("Popis ze souboru")
	src.seed(a, b)
	file := exportOf(t, src.login(), "")

	dst := newEnv(t)
	mineA, mineB := film("Krtek", "https://example.org/krtek", 12), film("Rumcajs", "https://example.org/rumcajs", 12)
	mineA.Description, mineB.Description = ptr("Můj popis"), ptr("Můj popis")
	mineB.Locked = true
	dst.seed(mineA, mineB)
	u := dst.login()
	review := u.postMultipart("/admin/data/import", nil, "file", []byte(file)).Header().Get("Location")
	page := u.getPage(review).Body.String()

	conflict := between(t, page, `data-group="conflict"`, `</section>`)
	locked := between(t, page, `data-group="locked"`, `</section>`)
	assert.Contains(t, conflict, "Krtek")
	assert.Contains(t, locked, "Rumcajs")
	assert.Contains(t, conflict, `class="choice"`)
	assert.Contains(t, locked, `class="choice"`)
	assert.NotContains(t, conflict, "Rumcajs", "the locked title is not in the group of the bulk buttons")
	js, err := os.ReadFile("../../web/js/exchange.js")
	require.NoError(t, err)
	assert.Contains(t, string(js), `section[data-group="conflict"] input.choice`, "the script is limited to the conflicts")
}

func between(t *testing.T, s, from, to string) string {
	t.Helper()
	i := strings.Index(s, from)
	require.GreaterOrEqual(t, i, 0, from)
	rest := s[i:]
	j := strings.Index(rest, to)
	require.GreaterOrEqual(t, j, 0, to)
	return rest[:j]
}

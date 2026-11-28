package exchange

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/db"
	"videosat/internal/model"
)

var fixedNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func sp(s string) *string { return &s }
func ip(i int) *int       { return &i }

func newStore(t *testing.T) *db.Store {
	t.Helper()
	st, err := db.Open(context.Background(), ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { st.Close() })
	return st
}

// seed puts a film and a series (with a season name, an episode known by its name only, tags, collections and a TMDB link) into the catalog.
func seed(t *testing.T, st *db.Store) {
	t.Helper()
	ctx := context.Background()
	filmID, err := st.CreateTitle(ctx, model.TitleInput{
		Type: model.TypeFilm, Name: "Krtek a auto", Year: ip(1963), URL: sp("https://prehraj.to/krtek-auto/aaa111"),
		Description: sp("Krtek opravuje auto."), CsfdURL: sp("https://www.csfd.cz/film/1-krtek/"), CsfdPercent: ip(88),
		Director: sp("Zdeněk Miler"), Country: sp("Česko"), RuntimeMin: ip(12), AudioLang: sp("cs"),
		Tags: []string{"pohádka", "krtek"}, Collections: []string{"Krteček"},
	})
	require.NoError(t, err)
	require.NoError(t, st.SetTMDB(ctx, filmID, 4242, 77))

	_, err = st.CreateTitle(ctx, model.TitleInput{
		Type: model.TypeSeries, Name: "Pat a Mat", Year: ip(1976), CsfdURL: sp("https://www.csfd.cz/film/2-pat-a-mat/"),
		Tags: []string{"pohádka"},
		Seasons: []model.SeasonInput{{Number: ip(1), Name: sp("První řada"), Episodes: []model.EpisodeInput{
			{Number: ip(1), Name: sp("Kuchyně"), URL: "https://prehraj.to/pat-mat-1/bbb222", RuntimeMin: ip(8)},
			{Number: ip(2), Name: sp("Dílna")}, // known by its name only
		}}},
	})
	require.NoError(t, err)
}

func exportPlain(t *testing.T, st *db.Store) string {
	t.Helper()
	all, err := st.LoadAll(context.Background())
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, Export(&buf, all, ExportOptions{Now: fixedNow}))
	return buf.String()
}

func plan(t *testing.T, st *db.Store, file string, pass string) *Plan {
	t.Helper()
	f, err := Parse(strings.NewReader(file))
	require.NoError(t, err)
	if pass != "" {
		require.NoError(t, f.Decrypt(pass))
	}
	all, err := st.LoadAll(context.Background())
	require.NoError(t, err)
	return BuildPlan(f, all)
}

func TestRoundTripIsIdentical(t *testing.T) {
	src, dst := newStore(t), newStore(t)
	seed(t, src)
	file := exportPlain(t, src)

	p := plan(t, dst, file, "")
	assert.Equal(t, 2, p.Counts()[StatusNew])
	res, err := p.Apply(context.Background(), dst, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Created)
	assert.Equal(t, 2, res.Episodes)
	assert.Len(t, res.TitleIDs, 2)

	assert.Equal(t, file, exportPlain(t, dst), "export of the imported catalog is the same file")
	// and importing the file again changes nothing
	again := plan(t, dst, file, "")
	assert.Equal(t, 2, again.Counts()[StatusSame])
}

func TestExportKeepsPeopleDataOut(t *testing.T) {
	st := newStore(t)
	seed(t, st)
	ctx := context.Background()
	all, _ := st.LoadAll(ctx)
	require.NoError(t, st.SetPinned(ctx, all[0].ID, true))
	require.NoError(t, st.SetLocked(ctx, all[0].ID, true))
	file := exportPlain(t, st)
	for _, word := range []string{"pinned", "seen", "play_count", "last_episode", "poster_file", "preview_file", "created_at"} {
		assert.NotContains(t, file, word)
	}
}

func TestEncryptedLinks(t *testing.T) {
	src, dst := newStore(t), newStore(t)
	seed(t, src)
	plain := exportPlain(t, src)
	all, _ := src.LoadAll(context.Background())
	var buf bytes.Buffer
	require.NoError(t, Export(&buf, all, ExportOptions{Passphrase: "tajne heslo", Now: fixedNow}))
	enc := buf.String()

	assert.NotContains(t, enc, "prehraj.to", "no link is readable")
	assert.Contains(t, enc, `"name":"Krtek a auto"`, "the rest stays readable")
	assert.Contains(t, enc, `"description":"Krtek opravuje auto."`)

	// without the passphrase the file can be compared, not imported
	p := plan(t, src, enc, "")
	assert.Equal(t, 2, p.Counts()[StatusSame], "matched by the hash of the links")
	assert.True(t, p.File.Encrypted())
	_, err := plan(t, dst, enc, "").Apply(context.Background(), dst, nil)
	assert.ErrorIs(t, err, ErrNeedPassphrase)

	f, err := Parse(strings.NewReader(enc))
	require.NoError(t, err)
	assert.ErrorIs(t, f.Decrypt("jine heslo"), ErrPassphrase)
	assert.ErrorIs(t, f.Decrypt(""), ErrNeedPassphrase)

	// with it, the import gives the same catalog as the plain one
	res, err := plan(t, dst, enc, "tajne heslo").Apply(context.Background(), dst, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Created)
	assert.Equal(t, plain, exportPlain(t, dst))
}

func TestEncryptedLinksDiffer(t *testing.T) {
	st := newStore(t)
	seed(t, st)
	all, _ := st.LoadAll(context.Background())
	var a, b bytes.Buffer
	require.NoError(t, Export(&a, all, ExportOptions{Passphrase: "x", Now: fixedNow}))
	require.NoError(t, Export(&b, all, ExportOptions{Passphrase: "x", Now: fixedNow}))
	assert.NotEqual(t, a.String(), b.String(), "a new salt and new nonces every time")
}

func TestFillsEmptyFieldsWithoutAsking(t *testing.T) {
	src, dst := newStore(t), newStore(t)
	seed(t, src)
	file := exportPlain(t, src)
	ctx := context.Background()
	// the catalog has the film, but without year and description; and the series with the episode that has no source yet
	_, err := dst.CreateTitle(ctx, model.TitleInput{Type: model.TypeFilm, Name: "Krtek a auto", URL: sp("https://prehraj.to/krtek-auto/aaa111"), Tags: []string{"moje"}})
	require.NoError(t, err)

	p := plan(t, dst, file, "")
	byName := map[string]Item{}
	for _, it := range p.Items {
		byName[it.Title.Name] = it
	}
	assert.Equal(t, StatusFill, byName["Krtek a auto"].Status)
	assert.Equal(t, StatusNew, byName["Pat a Mat"].Status)
	_, err = p.Apply(ctx, dst, nil)
	require.NoError(t, err)

	all, _ := dst.LoadAll(ctx)
	var film model.Title
	for _, t := range all {
		if t.Name == "Krtek a auto" {
			film = t
		}
	}
	require.NotNil(t, film.Year)
	assert.Equal(t, 1963, *film.Year)
	assert.Equal(t, "Krtek opravuje auto.", *film.Description)
	assert.ElementsMatch(t, []string{"moje", "pohádka", "krtek"}, film.Tags, "tags are added, never taken away")
	require.NotNil(t, film.TmdbID)
	assert.Equal(t, 4242, *film.TmdbID)
}

func TestConflictFollowsTheChoice(t *testing.T) {
	src := newStore(t)
	seed(t, src)
	file := exportPlain(t, src)
	ctx := context.Background()

	run := func(choice Choice) model.Title {
		dst := newStore(t)
		_, err := dst.CreateTitle(ctx, model.TitleInput{Type: model.TypeFilm, Name: "Krtek a auto", URL: sp("https://prehraj.to/krtek-auto/aaa111"),
			Description: sp("Můj vlastní popis."), Year: ip(1964)})
		require.NoError(t, err)
		p := plan(t, dst, file, "")
		var film Item
		for _, it := range p.Items {
			if it.Title.Name == "Krtek a auto" {
				film = it
			}
		}
		require.Equal(t, StatusConflict, film.Status)
		assert.Equal(t, 2, film.Conflicts(), "description and year")
		_, err = p.Apply(ctx, dst, map[int]Choice{film.Index: choice})
		require.NoError(t, err)
		all, _ := dst.LoadAll(ctx)
		for _, t := range all {
			if t.Name == "Krtek a auto" {
				return t
			}
		}
		t.Fatal("the film is gone")
		return model.Title{}
	}

	mine := run(Mine)
	assert.Equal(t, "Můj vlastní popis.", *mine.Description)
	assert.Equal(t, 1964, *mine.Year)
	assert.Equal(t, "Zdeněk Miler", *mine.Director, "what the catalog lacks is filled in even when mine is chosen")

	theirs := run(Theirs)
	assert.Equal(t, "Krtek opravuje auto.", *theirs.Description)
	assert.Equal(t, 1963, *theirs.Year)
}

func TestSeriesMergeAddsEpisodesAndFillsLinks(t *testing.T) {
	src := newStore(t)
	seed(t, src)
	file := exportPlain(t, src)
	ctx := context.Background()
	dst := newStore(t)
	// the same series (found by its page on ČSFD) with the first episode only, and the second one by name without a source
	_, err := dst.CreateTitle(ctx, model.TitleInput{Type: model.TypeSeries, Name: "Pat a Mat", Year: ip(1976), CsfdURL: sp("https://www.csfd.cz/film/2-pat-a-mat/"),
		Seasons: []model.SeasonInput{{Number: ip(1), Episodes: []model.EpisodeInput{{Number: ip(1), Name: sp("Kuchyně"), URL: "https://prehraj.to/pat-mat-1/bbb222"}}}}})
	require.NoError(t, err)

	p := plan(t, dst, file, "")
	var series Item
	for _, it := range p.Items {
		if it.Title.Name == "Pat a Mat" {
			series = it
		}
	}
	assert.Equal(t, StatusFill, series.Status)
	assert.Equal(t, 1, series.Added)
	_, err = p.Apply(ctx, dst, nil)
	require.NoError(t, err)
	assert.Equal(t, file, exportPlain(t, dst))
}

func TestLockedTitleIsSkippedUnlessChosen(t *testing.T) {
	src := newStore(t)
	seed(t, src)
	file := exportPlain(t, src)
	ctx := context.Background()
	dst := newStore(t)
	id, err := dst.CreateTitle(ctx, model.TitleInput{Type: model.TypeFilm, Name: "Krtek a auto", URL: sp("https://prehraj.to/krtek-auto/aaa111")})
	require.NoError(t, err)
	require.NoError(t, dst.SetLocked(ctx, id, true))

	p := plan(t, dst, file, "")
	var film Item
	for _, it := range p.Items {
		if it.Title.Name == "Krtek a auto" {
			film = it
		}
	}
	assert.Equal(t, StatusLocked, film.Status)
	_, err = p.Apply(ctx, dst, nil)
	require.NoError(t, err)
	got, _ := dst.GetTitle(ctx, id)
	assert.Nil(t, got.Year, "left alone")

	_, err = plan(t, dst, file, "").Apply(ctx, dst, map[int]Choice{film.Index: Theirs})
	require.NoError(t, err)
	got, _ = dst.GetTitle(ctx, id)
	require.NotNil(t, got.Year)
	assert.True(t, got.Locked, "the lock stays")
}

func TestFailureWritesNothing(t *testing.T) {
	ctx := context.Background()
	dst := newStore(t)
	_, err := dst.CreateTitle(ctx, model.TitleInput{Type: model.TypeSeries, Name: "Jiný",
		Seasons: []model.SeasonInput{{Number: ip(1), Episodes: []model.EpisodeInput{{Number: ip(1), URL: "https://prehraj.to/x/zzz"}}}}})
	require.NoError(t, err)
	// the second film has the link of an episode that is in the catalog already: the database refuses it
	file := `{"format":"videosat-catalog","version":1}
{"type":"film","name":"Dobrý","url":"https://prehraj.to/dobry/111"}
{"type":"film","name":"Špatný","url":"https://prehraj.to/x/zzz"}
`
	p := plan(t, dst, file, "")
	require.Equal(t, 2, p.Counts()[StatusNew])
	_, err = p.Apply(ctx, dst, nil)
	require.Error(t, err)
	all, _ := dst.LoadAll(ctx)
	assert.Len(t, all, 1, "the good title was rolled back too")
}

func TestInvalidAndDuplicateRecords(t *testing.T) {
	file := `{"format":"videosat-catalog","version":1}
{"type":"film","name":"A","year":1990,"url":"https://prehraj.to/a/1"}
{"type":"film","name":"B","url":"https://prehraj.to/a/1"}
{"type":"film","name":"C","url":"not a link"}
`
	p := plan(t, newStore(t), file, "")
	require.Len(t, p.Items, 3)
	assert.Equal(t, StatusNew, p.Items[0].Status)
	assert.Equal(t, StatusInvalid, p.Items[1].Status, "the same link twice in the file")
	assert.Equal(t, StatusInvalid, p.Items[2].Status)
	assert.NotEmpty(t, p.Items[2].Problem)
}

func TestParseRefusesWhatIsNotACatalog(t *testing.T) {
	for name, in := range map[string]string{
		"empty":       "",
		"no header":   `{"type":"film","name":"A"}` + "\n",
		"newer":       `{"format":"videosat-catalog","version":99}` + "\n",
		"other thing": `{"format":"something","version":1}` + "\n",
	} {
		_, err := Parse(strings.NewReader(in))
		assert.ErrorIs(t, err, ErrFormat, name)
	}
	_, err := Parse(strings.NewReader(`{"format":"videosat-catalog","version":1}` + "\n{broken\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "line 2")
}

func TestLockTravelsWithTheTitle(t *testing.T) {
	ctx := context.Background()
	src, dst, other := newStore(t), newStore(t), newStore(t)
	seed(t, src)
	all, _ := src.LoadAll(ctx)
	for _, ti := range all {
		if ti.Name == "Krtek a auto" {
			require.NoError(t, src.SetLocked(ctx, ti.ID, true))
		}
	}
	file := exportPlain(t, src)
	assert.Contains(t, file, `"locked":true`)
	assert.Equal(t, 1, strings.Count(file, `"locked":true`), "only the locked title")

	// a new title arrives locked
	_, err := plan(t, dst, file, "").Apply(ctx, dst, nil)
	require.NoError(t, err)
	assert.Equal(t, file, exportPlain(t, dst))

	// an unlocked title in the catalog takes the lock over, a lock in the catalog is never removed by a file without it
	_, err = other.CreateTitle(ctx, model.TitleInput{Type: model.TypeFilm, Name: "Krtek a auto", URL: sp("https://prehraj.to/krtek-auto/aaa111")})
	require.NoError(t, err)
	_, err = plan(t, other, file, "").Apply(ctx, other, nil)
	require.NoError(t, err)
	got, _ := other.LoadAll(ctx)
	var locked bool
	for _, ti := range got {
		if ti.Name == "Krtek a auto" {
			locked = ti.Locked
		}
	}
	assert.True(t, locked)

	plain := strings.ReplaceAll(file, `"locked":true,`, "")
	_, err = plan(t, dst, plain, "").Apply(ctx, dst, nil)
	require.NoError(t, err)
	all, _ = dst.LoadAll(ctx)
	for _, ti := range all {
		if ti.Name == "Krtek a auto" {
			assert.True(t, ti.Locked, "the lock stays")
		}
	}
}

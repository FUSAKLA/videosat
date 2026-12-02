package importer

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/config"
	"videosat/internal/db"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/media"
	"videosat/internal/model"
)

type storeEnv struct {
	sink       *StoreSink
	store      *db.Store
	postersDir string
}

func newStoreEnv(t *testing.T) *storeEnv {
	t.Helper()
	cfg := &config.Config{DataDir: t.TempDir(), MaxPosterBytes: 1 << 20, MaxPosterPx: 1200, MaxPreviewBytes: 1 << 20, MaxPreviewPx: 480,
		MaxBackgroundBytes: 2 << 20, MaxBackgroundPx: 1920, MaxBackgroundUploadBytes: 20 << 20}
	require.NoError(t, cfg.EnsureDirs())
	store, err := db.Open(context.Background(), ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	work := t.TempDir()
	return &storeEnv{
		sink:       &StoreSink{Store: store, Media: media.New(cfg, store)},
		store:      store,
		postersDir: filepath.Join(work, "posters"),
	}
}

// writeImages creates the poster and the preview of a recording the way the downloader leaves them.
func (e *storeEnv) writeImages(t *testing.T, filmID int, poster, preview bool) {
	t.Helper()
	if poster {
		img := image.NewRGBA(image.Rect(0, 0, 214, 120))
		for x := 0; x < 214; x++ {
			img.Set(x, 5, color.RGBA{uint8(x), 100, 50, 255})
		}
		var buf bytes.Buffer
		require.NoError(t, jpeg.Encode(&buf, img, nil))
		require.NoError(t, os.MkdirAll(e.postersDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(e.postersDir, filmName(filmID, "jpg")), buf.Bytes(), 0o644))
	}
	if preview {
		var frames []*image.Paletted
		for i := 0; i < 2; i++ {
			p := image.NewPaletted(image.Rect(0, 0, 60, 40), palette.Plan9)
			p.SetColorIndex(i, i, uint8(i+1))
			frames = append(frames, p)
		}
		var buf bytes.Buffer
		require.NoError(t, gif.EncodeAll(&buf, &gif.GIF{Image: frames, Delay: []int{10, 10}}))
		dir := filepath.Join(filepath.Dir(e.postersDir), "previews")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, filmName(filmID, "gif")), buf.Bytes(), 0o644))
	}
}

func filmName(id int, ext string) string { return itoa(id) + "." + ext }

func itoa(n int) string { return strconv.Itoa(n) }

func (e *storeEnv) images(t *testing.T) *Images {
	return NewImages(context.Background(), e.sink, e.postersDir)
}

func seriesTitle() titles.Title {
	return titles.Title{Type: "series", Name: "Edudant", AudioLang: "cs", Tags: []string{"animovaný"},
		Seasons: []titles.Season{{Number: 1, Episodes: []titles.Episode{
			{Number: 1, Name: "Díl 1", URL: "https://prehraj.to/a/1"},
			{Number: 2, Name: "Díl 2", URL: "https://prehraj.to/a/2"},
		}}},
		Meta: &titles.Meta{PosterID: 11, FilmIDs: []int{11, 12}}}
}

func TestStoreSinkCreateSavesTheTitleWithItsImages(t *testing.T) {
	e := newStoreEnv(t)
	e.writeImages(t, 11, true, true)
	e.writeImages(t, 12, true, false)

	id, err := e.sink.Create(context.Background(), seriesTitle(), e.images(t))
	require.NoError(t, err)

	got, err := e.store.GetTitle(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "Edudant", got.Name)
	assert.True(t, hasText(got.PosterFile), "the poster of the first recording is the title's poster")
	assert.True(t, hasText(got.PreviewFile))
	require.Len(t, got.Seasons, 1)
	require.Len(t, got.Seasons[0].Episodes, 2)
	assert.True(t, hasText(got.Seasons[0].Episodes[0].PosterFile))
	assert.True(t, hasText(got.Seasons[0].Episodes[0].PreviewFile))
	assert.True(t, hasText(got.Seasons[0].Episodes[1].PosterFile))
	assert.False(t, hasText(got.Seasons[0].Episodes[1].PreviewFile), "an episode without a preview stays without it")
}

func TestStoreSinkCreateReportsADuplicateLink(t *testing.T) {
	e := newStoreEnv(t)
	film := titles.Title{Type: "film", Name: "A", URL: "https://prehraj.to/a/1"}
	_, err := e.sink.Create(context.Background(), film, e.images(t))
	require.NoError(t, err)

	film.Name = "B"
	_, err = e.sink.Create(context.Background(), film, e.images(t))
	assert.ErrorIs(t, err, ErrDuplicate)
}

func TestStoreSinkFillAddsOnlyWhatIsMissing(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	// the catalog has the series without any image, with a description of its own and without the second episode
	existing := seriesTitle()
	existing.Meta = nil
	existing.Seasons[0].Episodes = existing.Seasons[0].Episodes[:1]
	existing.Description = "mine"
	id, err := e.sink.Create(ctx, existing, e.images(t))
	require.NoError(t, err)

	e.writeImages(t, 11, true, true)
	e.writeImages(t, 12, true, true)
	found := seriesTitle()
	found.Description = "found on the web"
	year := 2005
	found.Year = &year

	have, err := e.sink.Get(ctx, id)
	require.NoError(t, err)
	added, err := e.sink.Fill(ctx, have, found, e.images(t))
	require.NoError(t, err)
	assert.Contains(t, added, "poster")
	assert.Contains(t, added, "preview")
	assert.Contains(t, added, "year")
	assert.NotContains(t, added, "description", "what the catalog has is never overwritten")
	assert.Contains(t, added, "1 episode posters")
	assert.Contains(t, added, "1 new episodes")

	got, err := e.sink.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "mine", *got.Description)
	assert.Equal(t, 2005, *got.Year)
	assert.True(t, hasText(got.PosterFile) && hasText(got.PreviewFile))
	require.Len(t, got.Seasons[0].Episodes, 2)
	assert.True(t, hasText(got.Seasons[0].Episodes[0].PosterFile))
	assert.True(t, hasText(got.Seasons[0].Episodes[1].PreviewFile), "the missing episode was created with its images")

	// a second run has nothing left to add
	again, err := e.sink.Fill(ctx, got, found, e.images(t))
	require.NoError(t, err)
	assert.Empty(t, again)
}

func TestStoreSinkSwitchesTheLinksOfAFilmAndOfAnEpisode(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	daf := "https://www.dafilms.cz/film/1"
	film, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Film", URL: &daf})
	require.NoError(t, err)
	other := "https://prehraj.to/other/aaaaaaaaaaaa"
	_, err = e.store.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Other", URL: &other})
	require.NoError(t, err)

	require.NoError(t, e.sink.SetTitleURL(ctx, film, "https://prehraj.to/film/bbbbbbbbbbbb", 91))
	got, err := e.store.GetTitle(ctx, film)
	require.NoError(t, err)
	assert.Equal(t, "https://prehraj.to/film/bbbbbbbbbbbb", *got.URL)
	assert.Equal(t, "prehrajto", got.Source, "the source follows the link")
	require.NotNil(t, got.RuntimeMin)
	assert.Equal(t, 91, *got.RuntimeMin, "a film without a length gets it")

	require.NoError(t, e.sink.SetTitleURL(ctx, film, "https://prehraj.to/film/cccccccccccc", 50))
	got, _ = e.store.GetTitle(ctx, film)
	assert.Equal(t, 91, *got.RuntimeMin, "an existing length is kept")

	err = e.sink.SetTitleURL(ctx, film, other, 0)
	var dup *db.DuplicateError
	require.ErrorAs(t, err, &dup, "a link that another title has is refused as a duplicate")
	assert.Equal(t, "Other", dup.Existing.Name)

	// an episode
	eu := "https://dafilms.cz/e/1"
	sid, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Series", Seasons: []model.SeasonInput{{Episodes: []model.EpisodeInput{{URL: eu}}}}})
	require.NoError(t, err)
	ser, _ := e.store.GetTitle(ctx, sid)
	epID := ser.Seasons[0].Episodes[0].ID
	require.NoError(t, e.sink.SetEpisodeURL(ctx, sid, epID, "https://prehraj.to/e/dddddddddddd"))
	ser, _ = e.store.GetTitle(ctx, sid)
	assert.Equal(t, "https://prehraj.to/e/dddddddddddd", ser.Seasons[0].Episodes[0].URL)
	assert.ErrorIs(t, e.sink.SetEpisodeURL(ctx, sid, 99999, "https://prehraj.to/e/x"), db.ErrNotFound)
}

// The height is read from a recording page, which takes a while. When the film got another recording meanwhile, the height belongs
// to the old one and must not be noted for the new one: it would be wrong, and the field would not be empty to be made right.
func TestResolutionIsNotNotedForAnotherRecording(t *testing.T) {
	e, ctx := newStoreEnv(t), context.Background()
	old, fresh := "https://prehraj.to/old/aaaaaaaaaaaaaaaa", "https://prehraj.to/new/bbbbbbbbbbbbbbbb"
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: model.TypeFilm, Name: "Film", URL: &old})
	require.NoError(t, err)

	// the link is changed while the height of the old one is being fetched
	require.NoError(t, e.store.ModifyTitle(ctx, id, func(_ model.Title, in *model.TitleInput) bool { in.URL = &fresh; return true }))
	require.NoError(t, e.sink.SetTitleResolution(ctx, id, old, 480))
	got, err := e.store.GetTitle(ctx, id)
	require.NoError(t, err)
	assert.Nil(t, got.Resolution, "the height of the old recording is not noted for the new one")

	require.NoError(t, e.sink.SetTitleResolution(ctx, id, fresh, 1080))
	got, _ = e.store.GetTitle(ctx, id)
	require.NotNil(t, got.Resolution)
	assert.Equal(t, 1080, *got.Resolution, "the height of the current recording is")
	require.NoError(t, e.sink.SetTitleResolution(ctx, id, fresh, 720))
	got, _ = e.store.GetTitle(ctx, id)
	assert.Equal(t, 1080, *got.Resolution, "a noted height is never changed")
}

func TestEpisodeResolutionIsNotNotedForAnotherRecording(t *testing.T) {
	e, ctx := newStoreEnv(t), context.Background()
	one := 1
	old, fresh := "https://prehraj.to/old/aaaaaaaaaaaaaaaa", "https://prehraj.to/new/bbbbbbbbbbbbbbbb"
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: model.TypeSeries, Name: "Seriál", Seasons: []model.SeasonInput{
		{Number: &one, Episodes: []model.EpisodeInput{{URL: old}}}}})
	require.NoError(t, err)
	got, err := e.store.GetTitle(ctx, id)
	require.NoError(t, err)
	ep := got.Seasons[0].Episodes[0].ID

	require.NoError(t, e.store.ModifyEpisode(ctx, ep, func(_ model.Episode, in *model.EpisodeInput) bool { in.URL = fresh; return true }))
	require.NoError(t, e.sink.SetEpisodeResolution(ctx, ep, old, 480))
	cur, err := e.store.GetEpisode(ctx, ep)
	require.NoError(t, err)
	assert.Nil(t, cur.Resolution, "not noted for the new recording")

	require.NoError(t, e.sink.SetEpisodeResolution(ctx, ep, fresh, 1080))
	cur, _ = e.store.GetEpisode(ctx, ep)
	require.NotNil(t, cur.Resolution)
	assert.Equal(t, 1080, *cur.Resolution)
}

func TestAddKnownLeavesOutANameTheTitleHas(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	name, u := "Jak rozbili medákovi sluníčkovou basu", "https://example.org/21"
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Mech", Seasons: []model.SeasonInput{
		{Number: ptr(1), Episodes: []model.EpisodeInput{{Number: ptr(1), URL: "https://example.org/11"}}},
		{Number: ptr(2), Episodes: []model.EpisodeInput{{Number: ptr(1), Name: &name, URL: u}}},
	}})
	require.NoError(t, err)
	n, err := e.sink.AddKnown(ctx, id, map[prehraj.Episode]string{{Season: 1, Number: 8}: name, {Season: 1, Number: 9}: "Jak našli poklad"})
	require.NoError(t, err)
	assert.Equal(t, 1, n, "only the name the title does not have yet")
}

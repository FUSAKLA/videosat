package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

// importerImage is the width of the largest image the importer makes from the snapshots of prehraj.to (428 px); a wider poster
// was chosen by a person or comes from DAFilms or TMDB, and is not replaced.
const importerImage = 428

// refreshBackdrops replaces the poster of the films and series that have only a small one from the snapshots by the backdrop
// from TMDB (1280 px wide, 16:9, shrunk by the media library to the poster limit) when the title has exactly one match there. It is the way to a sharp poster: the snapshots of
// prehraj.to are at most 428 px wide.
func (s *Service) refreshBackdrops(ctx context.Context, scope []model.Title) {
	store, ok := s.p.sink.(ImageStore)
	if !ok {
		return
	}
	widths, err := store.MediaWidths(ctx)
	if err != nil {
		s.log.Errorf("rescan: %v", err)
		return
	}
	var todo []model.Title
	for _, t := range scope {
		if t.Type != model.TypeFilm && t.Type != model.TypeSeries {
			continue
		}
		s.rescan.mu.Lock()
		done := s.rescan.refreshed[backdropKey(t.ID)]
		s.rescan.mu.Unlock()
		if (!done || !hasText(t.PosterFile) || widths[posterOf(t)] == csfdLogoWidth) && (!hasText(t.PosterFile) || widths[*t.PosterFile] <= importerImage) { // a title without a poster is tried again
			todo = append(todo, t)
		}
	}
	s.log.Infof("rescan: looking for sharp posters of %d titles on TMDB", len(todo))
	s.rescan.update(func(st *RescanStatus) { st.Phase, st.Done, st.Total = "images", 0, len(todo) })
	dir, cleanup, err := s.workDir()
	if err != nil {
		s.log.Errorf("rescan: %v", err)
		return
	}
	defer cleanup()
	var replaced, none int
	for _, t := range todo {
		if ctx.Err() != nil {
			return
		}
		switch s.backdropOf(ctx, store, dir, t) {
		case backdropReplaced:
			replaced++
		case backdropNone:
			none++
		}
		s.rescan.update(func(st *RescanStatus) { st.Done++ })
	}
	s.log.Infof("rescan: TMDB posters: %d replaced, %d titles without a sure match", replaced, none)
}

// csfdLogoWidth is the width of the logo of ČSFD, which an earlier version took for the picture of titles that ČSFD has no picture of: such
// a poster is replaced even when the title was done before.
const csfdLogoWidth = 333

func posterOf(t model.Title) string {
	if t.PosterFile == nil {
		return ""
	}
	return *t.PosterFile
}

func backdropKey(id int64) string { return fmt.Sprintf("m%d", id) }

type backdropResult int

const (
	backdropFailed backdropResult = iota // try again next time
	backdropNone                         // TMDB has no sure match or no picture
	backdropReplaced
)

func (s *Service) backdropOf(ctx context.Context, store ImageStore, dir string, t model.Title) backdropResult {
	if cur, err := s.p.sink.Get(ctx, t.ID); err == nil { // the images of this run may have changed the poster since the scope was read
		t = cur
	}
	year := 0
	if t.Year != nil {
		year = *t.Year
	}
	names := []string{t.Name}
	if t.OriginalName != nil {
		names = append(names, *t.OriginalName)
	}
	remember := func() {
		s.rescan.mu.Lock()
		s.rescan.refreshed[backdropKey(t.ID)] = true
		s.rescan.save()
		s.rescan.mu.Unlock()
	}
	var u, source string
	if client := s.p.tmdb.Load(); client != nil {
		var err error
		if t.TmdbID != nil { // the title is linked to its page on TMDB: no guessing by the name
			var d tmdb.Details
			if d, err = client.Details(ctx, *t.TmdbID, t.Type == model.TypeSeries); err == nil {
				if u = d.BackdropURL; u == "" {
					u = d.PosterURL
				}
				if u == "" {
					s.log.Infof("rescan: poster of %q: its page on TMDB has no picture", t.Name)
				}
			}
		} else {
			u, err = client.Backdrop(ctx, tmdb.Query{Series: t.Type == model.TypeSeries, Names: names, Year: year})
		}
		switch {
		case errors.Is(err, tmdb.ErrNoMatch) || errors.Is(err, tmdb.ErrAmbiguous):
			// not remembered: a corrected name or year, or a new TMDB entry, is picked up by the next run
			s.log.Infof("rescan: poster of %q: no sure match on TMDB", t.Name)
		case err != nil:
			s.log.Warnf("rescan: poster of %q: %v", t.Name, err)
			noteFail(ctx, "poster from TMDB: %v", err)
			return backdropFailed
		default:
			source = "TMDB"
		}
	}
	if u == "" { // the second source: the page on ČSFD, for a title that TMDB does not know
		var err error
		if u, err = s.csfdPicture(ctx, t); err != nil {
			s.log.Warnf("rescan: poster of %q from ČSFD: %v", t.Name, err)
			noteFail(ctx, "poster from ČSFD: %v", err)
			return backdropFailed
		}
		source = "ČSFD"
	}
	var local string // the last source: a snapshot of the stored video of the title
	if u == "" && s.snapshot != nil {
		if local = s.snapshot(ctx, t); local != "" {
			source = "the stored video"
		}
	}
	if u == "" && local == "" {
		return backdropNone
	}
	id := 1_800_000_000 + int(t.ID)
	postersDir := filepath.Join(dir, "posters")
	if err := os.MkdirAll(postersDir, 0o755); err != nil {
		s.log.Warnf("rescan: poster of %q: %v", t.Name, err)
		noteFail(ctx, "poster from TMDB: %v", err)
		return backdropFailed
	}
	var err error
	if local != "" {
		err = copyFile(local, filepath.Join(postersDir, fmt.Sprintf("%d.jpg", id)))
	} else {
		err = download(ctx, u, filepath.Join(postersDir, fmt.Sprintf("%d.jpg", id)))
	}
	if err != nil {
		s.log.Warnf("rescan: poster of %q: %v", t.Name, err)
		noteFail(ctx, "poster from %s: %v", source, err)
		return backdropFailed
	}
	poster := NewImages(ctx, s.p.uploader(), postersDir).Poster(id)
	if poster == "" {
		s.log.Warnf("rescan: poster of %q: the picture was not accepted", t.Name)
		noteFail(ctx, "the picture of %s was not accepted", source)
		return backdropFailed
	}
	if err := store.SetTitleImages(ctx, t.ID, poster, ""); err != nil {
		s.log.Warnf("rescan: poster of %q: %v", t.Name, err)
		noteFail(ctx, "poster from %s: %v", source, err)
		return backdropFailed
	}
	if hasText(t.PosterFile) {
		store.DropMedia(ctx, *t.PosterFile)
	}
	remember()
	s.rescan.mu.Lock()
	s.rescan.status.Refreshed++
	s.rescan.mu.Unlock()
	s.log.Infof("rescan: poster of %q: a sharp one from %s", t.Name, source)
	return backdropReplaced
}

// maxDownload is the largest picture taken from TMDB; the media library shrinks it afterwards.
const maxDownload = 8 << 20

// download saves a picture (at most maxDownload bytes) to a file.
func download(ctx context.Context, url, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	c := &http.Client{Timeout: 30 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d for %s", resp.StatusCode, strings.SplitN(url, "?", 2)[0])
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return err
	}
	if len(b) > maxDownload {
		return fmt.Errorf("the picture is larger than %d MB", maxDownload>>20)
	}
	return os.WriteFile(dst, b, 0o644)
}

// csfdPicture is the best picture on the page of the title on ČSFD ("" when the title has no such page or it has no picture).
func (s *Service) csfdPicture(ctx context.Context, t model.Title) (string, error) {
	if t.CsfdURL == nil || !csfdLink(*t.CsfdURL) || s.p.csfd == nil {
		return "", nil
	}
	show, err := s.p.csfd.Title(ctx, *t.CsfdURL)
	if err != nil || len(show.Pictures) == 0 {
		return "", err
	}
	return show.Pictures[0], nil
}

// copyFile copies a (small) file.
func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

package importer

import (
	"os"
	"path/filepath"
	"strconv"

	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

// useTMDBDetails takes from TMDB what the recording site cannot give, for a title that is about to be imported: the sharp
// picture (the snapshots of prehraj.to are at most 428 px wide) and the length of a film that has none. It needs the match that
// lookupDirector found (tm.ID); without TMDB, without a match or on an error nothing changes.
//
// The picture replaces posters/<id>.jpg of the recording that makes the poster, so the usual upload picks it up; it is the
// 16:9 backdrop, which is what the catalog shows. It runs after fetchImages, which downloads the snapshot.
func (p *Pipeline) useTMDBDetails(j *job, tm tmdb.Result) (notes []string) {
	client := p.tmdb.Load()
	if client == nil || tm.ID == 0 {
		return nil
	}
	series := j.title.Type == model.TypeSeries
	d, err := client.Details(p.ctx, tm.ID, series)
	if err != nil {
		p.log.Warnf("details of %q on TMDB: %v", j.w.DisplayName(), err)
		return nil
	}
	if j.title.Country == "" {
		j.title.Country = tmdb.CountryNames(d.Countries)
	}
	if !series && j.title.RuntimeMin == nil && d.Runtime > 0 {
		n := d.Runtime
		j.title.RuntimeMin = &n
	}
	if j.source != sourcePrehraj || d.BackdropURL == "" || j.title.Meta == nil || j.title.Meta.PosterID == 0 {
		return nil
	}
	data, err := client.Download(p.ctx, d.BackdropURL)
	if err != nil {
		p.log.Warnf("picture of %q on TMDB: %v", j.w.DisplayName(), err)
		return []string{"picture from TMDB: " + err.Error()}
	}
	dir := filepath.Join(p.cfg.Dir, "posters")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return []string{err.Error()}
	}
	dst := filepath.Join(dir, strconv.Itoa(j.title.Meta.PosterID)+".jpg")
	if err := writeFileAtomic(dst, data); err != nil {
		return []string{"picture from TMDB: " + err.Error()}
	}
	p.log.Infof("TMDB picture of %q: %d B", j.w.DisplayName(), len(data))
	return nil
}

// writeFileAtomic writes the file next to its place and renames it, so a half-written picture is never uploaded.
func writeFileAtomic(dst string, data []byte) error {
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

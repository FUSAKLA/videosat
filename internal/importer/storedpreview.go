package importer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
)

// refreshStoredPreviews makes the animated preview of the titles and of the episodes that have none from the snapshots of their stored
// video (a recording that is not on prehraj.to, so no site has snapshots of it). What has a preview already is left alone.
func (s *Service) refreshStoredPreviews(ctx context.Context, scope []model.Title) {
	store, ok := s.p.sink.(ImageStore)
	if !ok || s.frames == nil {
		return
	}
	type target struct {
		t       model.Title
		episode int64 // 0: the title itself
		id      int   // the number of the picture
		name    string
	}
	var todo []target
	for _, t := range scope {
		if !hasText(t.PreviewFile) {
			todo = append(todo, target{t, 0, 1_800_000_000 + int(t.ID), t.Name})
		}
		for _, se := range t.Seasons {
			for _, e := range se.Episodes {
				if !e.Missing() && !hasText(e.PreviewFile) {
					todo = append(todo, target{t, e.ID, 1_900_000_000 + int(e.ID), fmt.Sprintf("%s %dx%d", t.Name, se.Number, e.Number)})
				}
			}
		}
	}
	if len(todo) == 0 {
		return
	}
	dir, cleanup, err := s.workDir()
	if err != nil {
		s.log.Errorf("rescan: %v", err)
		return
	}
	defer cleanup()
	postersDir, previewsDir := filepath.Join(dir, "posters"), filepath.Join(dir, "previews")
	if err := os.MkdirAll(previewsDir, 0o755); err != nil {
		s.log.Errorf("rescan: %v", err)
		return
	}
	made := 0
	for _, g := range todo {
		if ctx.Err() != nil {
			return
		}
		paths := s.frames(ctx, g.t, g.episode)
		if len(paths) < 2 {
			continue
		}
		b, err := prehraj.GIFFromFiles(paths)
		if err != nil {
			s.log.Warnf("rescan: preview of %q from the stored video: %v", g.name, err)
			continue
		}
		if err := os.WriteFile(filepath.Join(previewsDir, fmt.Sprintf("%d.gif", g.id)), b, 0o644); err != nil {
			s.log.Warnf("rescan: preview of %q: %v", g.name, err)
			continue
		}
		file := NewImages(ctx, s.p.uploader(), postersDir).Preview(g.id)
		if file == "" {
			s.log.Warnf("rescan: preview of %q: the picture was not accepted", g.name)
			continue
		}
		if g.episode == 0 {
			err = store.SetTitleImages(ctx, g.t.ID, "", file)
		} else {
			err = store.SetEpisodeImages(ctx, g.t.ID, g.episode, "", file)
		}
		if err != nil {
			s.log.Warnf("rescan: preview of %q: %v", g.name, err)
			continue
		}
		made++
	}
	if made > 0 {
		s.log.Infof("rescan: %d previews made from stored videos", made)
	}
}

package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"videosat/internal/model"
	"videosat/internal/tasks"
)

// A reimport replaces the recordings of a title, and that can go wrong (another copy, an episode of another series, a numbering the
// owner had fixed). So the title is kept as it was before the reimport (a snapshot, one per title, the latest), with the images the
// reimport replaced, which are not deleted until the snapshot goes: the owner can put the title back as it was (UndoReimport).

// snapshotKeep is how long a snapshot is kept; after it the images it holds are deleted.
const snapshotKeep = 30 * 24 * time.Hour

// ErrNoSnapshot means the title has no reimport to undo.
var ErrNoSnapshot = errors.New("the title has no reimport to undo")

type reimportSnapshot struct {
	Title   model.Title `json:"title"`
	Created time.Time   `json:"created"`
	Dropped []string    `json:"dropped,omitempty"` // the images the reimport replaced, kept for an undo
}

// Restorer is implemented by a sink that can put a title back as a snapshot has it (StoreSink does).
type Restorer interface {
	Restore(ctx context.Context, snap model.Title) (unused []string, err error)
}

// MediaDropper is implemented by a sink that deletes media files (only the ones nothing uses).
type MediaDropper interface {
	DropMedia(ctx context.Context, files ...string)
}

func (p *Pipeline) snapshotPath(id int64) string {
	return filepath.Join(p.cfg.Dir, "snapshots", strconv.FormatInt(id, 10)+".json")
}

func (p *Pipeline) loadSnapshot(id int64) (reimportSnapshot, bool) {
	var s reimportSnapshot
	b, err := os.ReadFile(p.snapshotPath(id))
	if err != nil || json.Unmarshal(b, &s) != nil || s.Title.ID != id {
		return reimportSnapshot{}, false
	}
	return s, true
}

func (p *Pipeline) writeSnapshot(s reimportSnapshot) error {
	path := p.snapshotPath(s.Title.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// dropSnapshot deletes the snapshot of a title and the images it kept (the ones nothing uses any more).
func (p *Pipeline) dropSnapshot(id int64) {
	if s, ok := p.loadSnapshot(id); ok {
		if d, ok := p.sink.(MediaDropper); ok {
			d.DropMedia(p.ctx, s.Dropped...)
		}
	}
	_ = os.Remove(p.snapshotPath(id))
}

// takeSnapshot keeps the title as it is before a reimport; an older snapshot of it goes (its reimport is not undone any more).
func (p *Pipeline) takeSnapshot(have model.Title) error {
	p.dropSnapshot(have.ID)
	return p.writeSnapshot(reimportSnapshot{Title: have, Created: time.Now()})
}

// keepDropped adds the images a reimport replaced to the snapshot of the title; without a snapshot they are deleted at once.
func (p *Pipeline) keepDropped(id int64, files []string) {
	if len(files) == 0 {
		return
	}
	if s, ok := p.loadSnapshot(id); ok {
		s.Dropped = append(s.Dropped, files...)
		if err := p.writeSnapshot(s); err == nil {
			return
		}
	}
	if d, ok := p.sink.(MediaDropper); ok {
		d.DropMedia(p.ctx, files...)
	}
}

// pruneSnapshots deletes the snapshots older than snapshotKeep (and the images they kept).
func (p *Pipeline) pruneSnapshots() {
	entries, err := os.ReadDir(filepath.Join(p.cfg.Dir, "snapshots"))
	if err != nil {
		return
	}
	for _, e := range entries {
		id, err := strconv.ParseInt(trimJSON(e.Name()), 10, 64)
		if err != nil {
			continue
		}
		if s, ok := p.loadSnapshot(id); !ok || time.Since(s.Created) > snapshotKeep {
			p.dropSnapshot(id)
		}
	}
}

func trimJSON(name string) string {
	if len(name) > 5 && name[len(name)-5:] == ".json" {
		return name[:len(name)-5]
	}
	return name
}

// ReimportSnapshot tells when the last reimport of the title was, when it can be undone.
func (s *Service) ReimportSnapshot(id int64) (time.Time, bool) {
	snap, ok := s.p.loadSnapshot(id)
	return snap.Created, ok
}

// SnapshotTitle keeps the title as it is now, as a reimport does before it changes anything (it can then be undone).
func (s *Service) SnapshotTitle(ctx context.Context, id int64) error {
	t, err := s.p.sink.Get(ctx, id)
	if err != nil {
		return err
	}
	return s.p.takeSnapshot(t)
}

// UndoReimport puts the title back as it was before its last reimport: its seasons, episodes, links, names, lengths and images. The images
// the reimport brought and nothing uses then are deleted, the snapshot goes.
func (s *Service) UndoReimport(ctx context.Context, id int64) error {
	snap, ok := s.p.loadSnapshot(id)
	if !ok {
		return ErrNoSnapshot
	}
	r, ok := s.p.sink.(Restorer)
	if !ok {
		return errors.New("this catalog cannot restore a title")
	}
	unused, err := r.Restore(ctx, snap.Title)
	if err != nil {
		return fmt.Errorf("restoring %q: %w", snap.Title.Name, err)
	}
	if d, ok := s.p.sink.(MediaDropper); ok {
		d.DropMedia(ctx, unused...)
	}
	_ = os.Remove(s.p.snapshotPath(id))
	s.p.catalog.Refresh(ctx)
	s.log.Infof("%s: the reimport of %s undone", snap.Title.Name, snap.Created.Format("2006-01-02 15:04"))
	return nil
}

// reKeptNote is the note of a reimport on the episodes it did not find again (see StoreSink.Replace).
var reKeptNote = regexp.MustCompile(`the new search did not find them, kept as they were: ([^;]*)`)

// EpisodeDeleter is implemented by a sink that deletes episodes and seasons (StoreSink does).
type EpisodeDeleter interface {
	DeleteEpisodes(ctx context.Context, titleID int64, codes []string) (deleted []string, unused []string, err error)
}

// DropKeptTasks deletes, for the given reimports in the review, the episodes they did not find again (what the owner judges to be the
// rest of a bad import); the season of no episode goes too. The snapshot of the reimport stays, so undoing it brings them back. The
// tasks leave the list. It returns how many tasks it handled.
func (s *Service) DropKeptTasks(ctx context.Context, ids []string) int {
	d, ok := s.p.sink.(EpisodeDeleter)
	if !ok {
		return 0
	}
	n := 0
	for _, t := range s.tasks.List() {
		if t.Kind != TaskImport || t.Status != tasks.Review || t.TitleID == 0 || !slices.Contains(ids, t.ID) {
			continue
		}
		m := reKeptNote.FindStringSubmatch(t.Detail)
		if m == nil {
			continue
		}
		codes := codesIn(m[1])
		deleted, unused, err := d.DeleteEpisodes(ctx, t.TitleID, codes)
		if err != nil {
			s.log.Warnf("%s: deleting the episodes not found again: %v", t.Label, err)
			continue
		}
		s.p.keepDropped(t.TitleID, unused)
		s.log.Infof("%s: %d episodes the reimport did not find again deleted: %s", t.Label, len(deleted), strings.Join(deleted, ", "))
		s.tasks.Dismiss([]string{t.ID})
		n++
	}
	if n > 0 {
		s.p.catalog.Refresh(ctx)
	}
	return n
}

package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
)

// ImageStore is what a sink offers for replacing images (StoreSink does); without it a rescan only checks the links.
type ImageStore interface {
	MediaWidths(ctx context.Context) (map[string]int, error)
	SetTitleImages(ctx context.Context, id int64, poster, preview string) error
	SetEpisodeImages(ctx context.Context, titleID, episodeID int64, poster, preview string) error
	DropMedia(ctx context.Context, files ...string)
}

// BrokenLink is a link that does not lead to a video any more.
type BrokenLink struct {
	TitleID int64  `json:"title_id"`
	Title   string `json:"title"`
	Where   string `json:"where"` // "film" or "1. řada, díl 3"
	URL     string `json:"url"`
	Reason  string `json:"reason"`
}

// RescanStatus is the progress and the result of the last rescan.
type RescanStatus struct {
	Running   bool         `json:"running"`
	Phase     string       `json:"phase,omitempty"` // links | images | metadata
	Done      int          `json:"done"`
	Total     int          `json:"total"`
	Refreshed int          `json:"refreshed"` // titles and episodes whose images were replaced in this run
	Finished  time.Time    `json:"finished"`
	Broken    []BrokenLink `json:"broken"`
}

// RescanOptions says what to rescan: the given titles (all when empty) and what to do with them. Links checks that the
// links still lead to a video, Images renews the small images from the larger snapshots, Metadata looks up the missing
// directors.
type RescanOptions struct {
	TitleIDs                []int64
	Links, Images, Metadata bool
}

type rescanState struct {
	mu        sync.Mutex
	status    RescanStatus
	refreshed map[string]bool // "t<title id>" / "e<episode id>": the images were renewed already (older runs, before links were kept)
	// refreshedFrom is the link the images of a title or an episode were renewed from: a new link (a switch to prehraj.to, an edit)
	// gets its images renewed again
	refreshedFrom map[string]string
	path          string
}

func loadRescan(path string) *rescanState {
	r := &rescanState{path: path, refreshed: map[string]bool{}, refreshedFrom: map[string]string{}}
	var f struct {
		Finished      time.Time         `json:"finished"`
		Broken        []BrokenLink      `json:"broken"`
		Refreshed     map[string]bool   `json:"refreshed"`
		RefreshedFrom map[string]string `json:"refreshed_from"`
	}
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &f) == nil {
		r.status.Finished, r.status.Broken = f.Finished, f.Broken
		if f.Refreshed != nil {
			r.refreshed = f.Refreshed
		}
		if f.RefreshedFrom != nil {
			r.refreshedFrom = f.RefreshedFrom
		}
	}
	return r
}

// imagesDone tells whether the images of the item were renewed from its current link. The caller holds the lock.
func (r *rescanState) imagesDone(key, link string) bool {
	if from, ok := r.refreshedFrom[key]; ok {
		return from == link
	}
	return r.refreshed[key] // a run from before the links were kept: taken as done
}

// save writes the result to disk; the caller holds the lock.
func (r *rescanState) save() {
	b, err := json.MarshalIndent(map[string]any{"finished": r.status.Finished, "broken": r.status.Broken, "refreshed": r.refreshed, "refreshed_from": r.refreshedFrom}, "", " ")
	if err == nil {
		_ = os.WriteFile(r.path, b, 0o644)
	}
}

func (r *rescanState) update(fn func(*RescanStatus)) {
	r.mu.Lock()
	fn(&r.status)
	r.mu.Unlock()
}

// RescanStatus returns the state of the rescan.
func (s *Service) RescanStatus() RescanStatus {
	s.rescan.mu.Lock()
	defer s.rescan.mu.Unlock()
	st := s.rescan.status
	st.Broken = slices.Clone(st.Broken)
	if st.Broken == nil {
		st.Broken = []BrokenLink{} // JSON: an empty list, not null
	}
	return st
}

// StartRescan checks the links of the titles and optionally renews their images (in the background). It returns false when
// a rescan is running already.
func (s *Service) StartRescan(o RescanOptions) bool {
	if !s.rescanning.CompareAndSwap(false, true) {
		return false
	}
	first := "links"
	if !o.Links {
		first = map[bool]string{true: "metadata", false: "images"}[o.Metadata]
	}
	s.rescan.update(func(st *RescanStatus) { st.Running, st.Done, st.Total, st.Refreshed, st.Phase = true, 0, 0, 0, first })
	go func() {
		defer s.rescanning.Store(false)
		defer s.rescan.update(func(st *RescanStatus) { st.Running, st.Phase = false, "" })
		s.runRescan(s.p.ctx, o)
	}()
	return true
}

// scanItem is one link to check: a film or an episode.
type scanItem struct {
	title  model.Title
	ep     *model.Episode
	season int
	url    string
}

// lacksImage tells that the title (or the episode) has no poster or no preview of its own: once renewed is not enough then.
func (it scanItem) lacksImage() bool {
	if it.ep != nil {
		return !hasText(it.ep.PosterFile) || !hasText(it.ep.PreviewFile)
	}
	return !hasText(it.title.PosterFile) || !hasText(it.title.PreviewFile)
}

func (it scanItem) key() string {
	if it.ep != nil {
		return fmt.Sprintf("e%d", it.ep.ID)
	}
	return fmt.Sprintf("t%d", it.title.ID)
}

func (it scanItem) where() string {
	if it.ep != nil {
		return fmt.Sprintf("%d. řada, díl %d", it.season, it.ep.Number)
	}
	return "film"
}

func (s *Service) runRescan(ctx context.Context, o RescanOptions) {
	all, err := s.p.sink.Catalog(ctx)
	if err != nil {
		s.log.Errorf("rescan: %v", err)
		return
	}
	var scope []model.Title
	var items []scanItem
	for _, t := range all {
		if len(o.TitleIDs) > 0 && !slices.Contains(o.TitleIDs, t.ID) {
			continue
		}
		scope = append(scope, t)
		if t.URL != nil && *t.URL != "" {
			items = append(items, scanItem{title: t, url: *t.URL})
		}
		for _, se := range t.Seasons {
			for i := range se.Episodes {
				e := se.Episodes[i]
				items = append(items, scanItem{title: t, ep: &e, season: se.Number, url: e.URL})
			}
		}
	}
	bad := map[string]bool{}
	if o.Links {
		s.checkLinks(ctx, o, scope, items, bad)
	}
	if ctx.Err() != nil {
		return
	}
	if o.Metadata {
		s.rescan.update(func(st *RescanStatus) { st.Phase, st.Done, st.Total = "metadata", 0, len(scope) })
		s.fillFromCSFD(ctx, scope) // ČSFD first, TMDB completes what is still missing
		if s.p.tmdb.Load() != nil {
			s.lookUpTitles(ctx, scope)
		}
		s.fillEpisodeNames(ctx, scope)
		s.fillResolutionsOf(ctx, scope)
	}
	if ctx.Err() != nil {
		return
	}
	if o.Images {
		s.rescan.update(func(st *RescanStatus) { st.Phase = "images" })
		// the sharp poster first: a snapshot is made only for the titles that get none (no work on a poster that is replaced at once)
		if s.p.tmdb.Load() != nil || s.p.csfd != nil || s.snapshot != nil { // TMDB first, the page on ČSFD for the titles it does not know
			s.refreshBackdrops(ctx, scope)
		}
		s.refreshImages(ctx, items, bad)
		s.refreshStoredPreviews(ctx, scope)
	}
}

// checkLinks checks the links (bad gets the keys of the broken ones) and stores the result.
func (s *Service) checkLinks(ctx context.Context, o RescanOptions, scope []model.Title, items []scanItem, bad map[string]bool) {
	s.log.Infof("rescan: checking %d links of %d titles", len(items), len(scope))
	s.rescan.update(func(st *RescanStatus) { st.Total = len(items) })

	h := &http.Client{Timeout: 20 * time.Second}
	var broken []BrokenLink
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if isBroken, reason := s.linkCheck(ctx, h, it.url); isBroken {
			broken = append(broken, BrokenLink{TitleID: it.title.ID, Title: it.title.Name, Where: it.where(), URL: it.url, Reason: reason})
			bad[it.key()] = true
			s.log.Warnf("rescan: %s (%s): %s", it.title.Name, it.where(), reason)
			noteReview(ctx, "%s: %s (%s)", it.where(), it.url, reason) // a dead link needs a look of the owner, it is not a failure of the task
		}
		s.rescan.update(func(st *RescanStatus) { st.Done++ })
	}
	s.rescan.mu.Lock()
	var keep []BrokenLink // the results of the titles that were not scanned stay
	for _, b := range s.rescan.status.Broken {
		if len(o.TitleIDs) > 0 && !slices.Contains(o.TitleIDs, b.TitleID) {
			keep = append(keep, b)
		}
	}
	s.rescan.status.Broken = append(keep, broken...)
	s.rescan.status.Finished = time.Now()
	s.rescan.save()
	s.rescan.mu.Unlock()
	s.log.Infof("rescan: links checked, %d broken", len(broken))
}

// checkLink says whether a link surely does not lead to a video. A link that cannot be judged (an unknown site, a network
// failure) is not reported.
func (s *Service) checkLink(ctx context.Context, h *http.Client, link string) (broken bool, reason string) {
	if thumb := prehraj.ThumbURL(link); thumb != "" { // the thumbnail host has no request limit
		time.Sleep(80 * time.Millisecond)
		if resp, err := h.Get(thumb); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return false, ""
			}
		}
	}
	u, err := url.Parse(link)
	if err != nil {
		return true, "neplatná adresa"
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case model.IsPrehrajHost(host):
		var st int
		var err error
		s.p.withPrehraj(false, func(c *prehraj.Client) { st, err = c.Probe(link) })
		if err != nil {
			s.log.Warnf("rescan: %s: %v", link, err)
			return false, ""
		}
		if st == http.StatusNotFound || st == http.StatusGone {
			return true, fmt.Sprintf("stránka neexistuje (HTTP %d)", st)
		}
	case strings.HasSuffix(host, "dafilms.cz") || strings.HasSuffix(host, "dafilms.com"):
		select {
		case <-time.After(1500 * time.Millisecond):
		case <-ctx.Done():
			return false, ""
		}
		resp, err := h.Get(link)
		if err != nil {
			return false, ""
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
			return true, fmt.Sprintf("stránka neexistuje (HTTP %d)", resp.StatusCode)
		}
	}
	return false, ""
}

// smallImage is the width of the images the importer made from the small snapshots; a wider image was chosen by a person.
const smallImage = 214

// refreshImages renews the poster and the preview of the films and episodes on prehraj.to from the thumbnail host: a poster
// only when it is a small one made by the importer (or missing), a preview once. The image of a series that is the same as the
// one of an episode follows the episode. Old files that nothing uses any more are deleted.
func (s *Service) refreshImages(ctx context.Context, items []scanItem, bad map[string]bool) {
	store, ok := s.p.sink.(ImageStore)
	if !ok {
		s.log.Errorf("rescan: this catalog cannot replace images")
		return
	}
	widths, err := store.MediaWidths(ctx)
	if err != nil {
		s.log.Errorf("rescan: %v", err)
		return
	}
	var todo []scanItem
	for _, it := range items {
		s.rescan.mu.Lock()
		done := s.rescan.imagesDone(it.key(), it.url)
		s.rescan.mu.Unlock()
		if (!done || it.lacksImage()) && !bad[it.key()] && prehraj.ThumbURL(it.url) != "" { // an image that is still missing is tried again
			todo = append(todo, it)
		}
	}
	s.log.Infof("rescan: renewing the images of %d items", len(todo))
	s.rescan.update(func(st *RescanStatus) { st.Phase, st.Done, st.Total = "images", 0, len(todo) })
	dir, cleanup, err := s.workDir()
	if err != nil {
		s.log.Errorf("rescan: %v", err)
		return
	}
	defer cleanup()
	for _, it := range todo {
		if ctx.Err() != nil {
			return
		}
		s.refreshOne(ctx, store, widths, dir, it)
		s.rescan.update(func(st *RescanStatus) { st.Done++ })
	}
	s.log.Infof("rescan: images renewed")
}

func (s *Service) refreshOne(ctx context.Context, store ImageStore, widths map[string]int, dir string, it scanItem) {
	if cur, err := s.p.sink.Get(ctx, it.title.ID); err == nil { // the poster may have changed since the scope was read (a sharp one from TMDB)
		it.title = cur
		if it.ep != nil {
			for _, se := range cur.Seasons {
				for i := range se.Episodes {
					if se.Episodes[i].ID == it.ep.ID {
						e := se.Episodes[i]
						it.ep = &e
					}
				}
			}
		}
	}
	var oldPoster, oldPreview *string
	id := 1_500_000_000 + int(it.title.ID)
	if it.ep != nil {
		oldPoster, oldPreview, id = it.ep.PosterFile, it.ep.PreviewFile, 2_000_000_000+int(it.ep.ID)
	} else {
		oldPoster, oldPreview = it.title.PosterFile, it.title.PreviewFile
	}
	needPoster := !hasText(oldPoster) || widths[*oldPoster] <= smallImage
	for _, f := range []string{fmt.Sprintf("posters/%d.jpg", id), fmt.Sprintf("previews/%d.gif", id)} {
		_ = os.Remove(filepath.Join(dir, f))
	}
	rec := prehraj.Result{ID: id, Title: it.title.Name, Thumb: prehraj.ThumbURL(it.url)}
	if err := prehraj.DownloadAssets(dir, rec); err != nil {
		s.log.Warnf("rescan: images of %s (%s): %v", it.title.Name, it.where(), err)
		noteFail(ctx, "images of %s: %v", it.where(), err)
	}
	img := NewImages(ctx, s.p.uploader(), filepath.Join(dir, "posters"))
	var newPoster, newPreview string
	if needPoster {
		newPoster = img.Poster(id)
	}
	newPreview = img.Preview(id)
	if newPoster == "" && newPreview == "" {
		return
	}
	var replaced []string
	var err error
	if it.ep != nil {
		// the image of the series that is the one of this episode follows it
		t := it.title
		var tp, tv string
		if newPoster != "" && hasText(t.PosterFile) && hasText(oldPoster) && *t.PosterFile == *oldPoster {
			tp = newPoster
		}
		if newPreview != "" && hasText(t.PreviewFile) && hasText(oldPreview) && *t.PreviewFile == *oldPreview {
			tv = newPreview
		}
		if tp != "" || tv != "" {
			err = store.SetTitleImages(ctx, t.ID, tp, tv)
		}
		if err == nil {
			err = store.SetEpisodeImages(ctx, t.ID, it.ep.ID, newPoster, newPreview)
		}
	} else {
		err = store.SetTitleImages(ctx, it.title.ID, newPoster, newPreview)
	}
	if err != nil {
		s.log.Warnf("rescan: images of %s (%s): %v", it.title.Name, it.where(), err)
		noteFail(ctx, "saving the images of %s: %v", it.where(), err)
		return
	}
	if newPoster != "" && hasText(oldPoster) {
		replaced = append(replaced, *oldPoster)
	}
	if newPreview != "" && hasText(oldPreview) {
		replaced = append(replaced, *oldPreview)
	}
	store.DropMedia(ctx, replaced...)
	s.rescan.mu.Lock()
	s.rescan.refreshed[it.key()] = true
	s.rescan.refreshedFrom[it.key()] = it.url
	s.rescan.status.Refreshed++
	s.rescan.save()
	s.rescan.mu.Unlock()
}

// workDir makes a directory for one run of the images and the function that removes it. The tasks of a title run several at a time, so
// they must not share one directory: the end of one run would remove the files another one is just writing ("mkdir …: no such file").
func (s *Service) workDir() (dir string, cleanup func(), err error) {
	base := filepath.Join(s.dir, "rescan")
	if err = os.MkdirAll(base, 0o755); err != nil {
		return "", nil, err
	}
	if dir, err = os.MkdirTemp(base, "run-"); err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

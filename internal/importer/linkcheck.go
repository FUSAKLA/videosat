package importer

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// defaultLinkCheckEvery is how often the links of the whole catalog are checked when nothing else is set.
const defaultLinkCheckEvery = 24 * time.Hour

// linkCheckDelay is how long after the start the first check waits, so the start of the server is not loaded with it.
const linkCheckDelay = 10 * time.Minute

func (s *Service) linkCheckEvery() time.Duration {
	if s.linkEvery == 0 {
		return defaultLinkCheckEvery
	}
	return s.linkEvery
}

func (s *Service) linkStamp() string { return filepath.Join(s.dir, "linkcheck.stamp") }

// linkCheckDue says whether the last automatic check of the links is older than the interval (or there was none). The time of
// the last one is the time of a small file, so it survives a restart and a restart does not start a check again.
func (s *Service) linkCheckDue(now time.Time) bool {
	every := s.linkCheckEvery()
	if every < 0 {
		return false
	}
	st, err := os.Stat(s.linkStamp())
	return err != nil || now.Sub(st.ModTime()) >= every
}

// enqueueLinkCheck queues the check of the links of every title; a dead link ends in the queue "to check" with the reason. Titles whose
// check is still waiting are not queued twice, and a title that was fixed since leaves the queue by its next successful check.
func (s *Service) enqueueLinkCheck(ctx context.Context) {
	n, err := s.EnqueueTasks(ctx, []string{TaskLinks}, nil)
	if err != nil {
		s.log.Warnf("the regular check of the links: %v", err)
		return
	}
	s.log.Infof("the regular check of the links: %d titles queued", n)
	if f, err := os.Create(s.linkStamp()); err == nil {
		f.Close()
	}
}

// linkCheckLoop checks the links by itself once in a while.
func (s *Service) linkCheckLoop(ctx context.Context) {
	if s.linkCheckEvery() < 0 {
		return
	}
	select {
	case <-time.After(linkCheckDelay):
	case <-ctx.Done():
		return
	}
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	for {
		if s.linkCheckDue(time.Now()) {
			s.enqueueLinkCheck(ctx)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

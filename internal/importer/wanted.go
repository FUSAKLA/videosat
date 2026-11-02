package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"katalog/internal/db"
	"katalog/internal/importer/prehraj"
)

// Source says where to look for a wanted title.
const (
	sourceAuto    = "auto" // DAFilms first, prehraj.to when DAFilms does not have it
	sourceDAFilms = "dafilms"
	sourcePrehraj = "prehraj"
)

// Wanted is one entry of the wanted list: what to find and how to describe it in the catalog.
type Wanted struct {
	prehraj.Want `yaml:",inline"`
	Source       string `json:"source,omitempty" yaml:"source,omitempty"` // auto (default) | dafilms | prehraj
}

// Key identifies the entry in the state file.
func (w Wanted) Key() string { return w.Kind + ":" + prehraj.Slug(w.DisplayName()) }

// DisplayName is the name the title gets in the catalog.
func (w Wanted) DisplayName() string {
	if w.Title != "" {
		return w.Title
	}
	return w.Name
}

func (w Wanted) source() string {
	if w.Source == "" {
		return sourceAuto
	}
	return w.Source
}

func (w Wanted) validate() error {
	if w.Name == "" {
		return fmt.Errorf("entry without a name")
	}
	if w.Kind != "film" && w.Kind != "series" {
		return fmt.Errorf("%q: kind must be film or series, not %q", w.Name, w.Kind)
	}
	switch w.source() {
	case sourceAuto, sourceDAFilms, sourcePrehraj:
		return nil
	}
	return fmt.Errorf("%q: unknown source %q", w.Name, w.Source)
}

// parseWanted reads a wanted list from text (YAML; JSON works too, as it is a subset of YAML).
func parseWanted(b []byte) ([]Wanted, error) {
	var list []Wanted
	if err := yaml.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, w := range list {
		if err := w.validate(); err != nil {
			return nil, err
		}
		if seen[w.Key()] {
			return nil, fmt.Errorf("%q is listed twice", w.DisplayName())
		}
		seen[w.Key()] = true
	}
	return list, nil
}

// WantedStore keeps the wanted list (the database).
type WantedStore interface {
	ListWanted(ctx context.Context) ([]db.WantedRow, error)
	SaveWanted(ctx context.Context, oldKey string, r db.WantedRow) error
	DeleteWanted(ctx context.Context, key string) error
}

// WantedList is the wanted list: kept in the database, with a copy in memory for the progress page.
type WantedList struct {
	store WantedStore
	mu    sync.Mutex
	list  []Wanted
}

// Reload reads the list from the database; an entry that cannot be read is skipped.
func (l *WantedList) Reload(ctx context.Context) ([]Wanted, error) {
	rows, err := l.store.ListWanted(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]Wanted, 0, len(rows))
	for _, r := range rows {
		var w Wanted
		if err := json.Unmarshal([]byte(r.Spec), &w); err == nil && w.validate() == nil {
			list = append(list, w)
		}
	}
	l.mu.Lock()
	l.list = list
	l.mu.Unlock()
	return list, nil
}

// Save adds an entry or replaces the one with oldKey (empty oldKey: the entry with the same key).
// It returns the entry as stored (normalized).
func (l *WantedList) Save(ctx context.Context, oldKey string, w Wanted) (Wanted, error) {
	w.normalize()
	if err := w.validate(); err != nil {
		return Wanted{}, err
	}
	spec, err := json.Marshal(w)
	if err != nil {
		return Wanted{}, err
	}
	if err := l.store.SaveWanted(ctx, oldKey, db.WantedRow{Key: w.Key(), Spec: string(spec)}); err != nil {
		return Wanted{}, err
	}
	_, err = l.Reload(ctx)
	return w, err
}

// Delete removes the entry with the key.
func (l *WantedList) Delete(ctx context.Context, key string) error {
	if err := l.store.DeleteWanted(ctx, key); err != nil {
		return err
	}
	_, err := l.Reload(ctx)
	return err
}

// ImportYAML adds the entries of a YAML list; an entry with a known key is replaced. It returns the number of entries.
func (l *WantedList) ImportYAML(ctx context.Context, text string) (int, error) {
	list, err := parseWanted([]byte(text))
	if err != nil {
		return 0, err
	}
	for _, w := range list {
		if _, err := l.Save(ctx, "", w); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// ExportYAML returns the whole list as YAML.
func (l *WantedList) ExportYAML() (string, error) {
	b, err := yaml.Marshal(l.All())
	return string(b), err
}

// All returns the current list.
func (l *WantedList) All() []Wanted {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Wanted(nil), l.list...)
}

// Find returns the entry with the key.
func (l *WantedList) Find(key string) (Wanted, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, w := range l.list {
		if w.Key() == key {
			return w, true
		}
	}
	return Wanted{}, false
}

// normalize trims the text fields and drops empty list items, as they come from a form.
func (w *Wanted) normalize() {
	w.Name, w.Title, w.Kind, w.Source = strings.TrimSpace(w.Name), strings.TrimSpace(w.Title), strings.TrimSpace(w.Kind), strings.TrimSpace(w.Source)
	if w.Source == sourceAuto {
		w.Source = ""
	}
	w.Aka, w.Exclude, w.Tags = cleanList(w.Aka), cleanList(w.Exclude), cleanList(w.Tags)
}

func cleanList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"videosat/internal/db"
	"videosat/internal/importer/prehraj"
)

// Source says where to look for a wanted title.
const (
	sourceAuto    = "auto" // prehraj.to first (the catalog can play and store it), DAFilms when prehraj.to does not have it
	sourceDAFilms = "dafilms"
	sourcePrehraj = "prehraj"
)

// Wanted is one entry of the wanted list: what to find and how to describe it in the catalog.
type Wanted struct {
	prehraj.Want `yaml:",inline"`
	Source       string `json:"source,omitempty" yaml:"source,omitempty"` // auto (default) | dafilms | prehraj
	// Replace makes the import a reimport of the title TitleID: what it finds replaces the links and the images of the recordings
	// instead of only completing what is missing. Set by the importer, never stored with the title.
	Replace bool  `json:"replace,omitempty" yaml:"-"`
	TitleID int64 `json:"title_id,omitempty" yaml:"-"`
}

// spec is the description kept with the title (see SpecStore): what to search for, without what belongs to one run.
func (w Wanted) spec() string {
	w.Replace, w.TitleID, w.Accepted = false, 0, nil
	b, err := json.Marshal(w)
	if err != nil {
		return ""
	}
	return string(b)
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

// WantedStore is the old wanted list in the database. It is only read once, to turn what was left in it into import tasks.
type WantedStore interface {
	ListWanted(ctx context.Context) ([]db.WantedRow, error)
	SaveWanted(ctx context.Context, oldKey string, r db.WantedRow) error
	DeleteWanted(ctx context.Context, key string) error
}

// exportWanted returns the entries as YAML.
func exportWanted(list []Wanted) (string, error) {
	b, err := yaml.Marshal(list)
	return string(b), err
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

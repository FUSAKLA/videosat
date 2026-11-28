package exchange

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"videosat/internal/db"
	"videosat/internal/model"
)

// Status is what an import does with one title of the file.
type Status string

const (
	StatusNew      Status = "new"      // not in the catalog yet: it is added
	StatusSame     Status = "same"     // nothing to change
	StatusFill     Status = "fill"     // the catalog lacks something the file has: it is filled in, no decision needed
	StatusConflict Status = "conflict" // both have a value and they differ: the owner decides
	StatusLocked   Status = "locked"   // the title is locked in the catalog: it is left alone unless the file is chosen
	StatusInvalid  Status = "invalid"  // the record cannot be imported (Problem says why)
)

// Choice decides a title that differs.
type Choice string

const (
	Mine   Choice = "mine"   // keep the catalog's values (what is only in the file is still filled in)
	Theirs Choice = "theirs" // take the file's values
)

// Item is one title of the file compared with the catalog.
type Item struct {
	Index    int // the position in the file (the key of the choices)
	Title    *Title
	Existing *model.Title // nil for a new title
	Status   Status
	Changes  []Change
	Added    int    // episodes that would be added
	Problem  string // why a record is invalid
}

// Conflicts counts the changes that are conflicts.
func (it *Item) Conflicts() int {
	n := 0
	for _, c := range it.Changes {
		if c.Conflict {
			n++
		}
	}
	return n
}

// Plan is the comparison of a file with the catalog: nothing is written until Apply.
type Plan struct {
	File  *File
	Items []Item
}

// Counts is how many titles are in each status.
func (p *Plan) Counts() map[Status]int {
	c := map[Status]int{}
	for _, it := range p.Items {
		c[it.Status]++
	}
	return c
}

// catalogIndex finds the titles of the catalog by what the file knows of them.
type catalogIndex struct {
	titles  []model.Title
	byLink  map[string]int // the hash of the link of a film
	byEp    map[string]int // the hash of the link of an episode -> its title
	byCsfd  map[string]int
	byName  map[string]int
	claimed map[int]int // title -> the first item that matched it
}

func nameKey(typ, name string, year *int) string {
	y := 0
	if year != nil {
		y = *year
	}
	return fmt.Sprintf("%s|%s|%d", typ, model.Fold(strings.Join(strings.Fields(name), " ")), y)
}

func newIndex(titles []model.Title) *catalogIndex {
	ix := &catalogIndex{titles: titles, byLink: map[string]int{}, byEp: map[string]int{}, byCsfd: map[string]int{}, byName: map[string]int{}, claimed: map[int]int{}}
	for i := range titles {
		t := &titles[i]
		if t.URL != nil && *t.URL != "" {
			ix.byLink[SrcID(*t.URL)] = i
		}
		for _, s := range t.Seasons {
			for _, e := range s.Episodes {
				if e.URL != "" {
					ix.byEp[SrcID(e.URL)] = i
				}
			}
		}
		if t.CsfdURL != nil && *t.CsfdURL != "" {
			if _, ok := ix.byCsfd[*t.CsfdURL]; !ok {
				ix.byCsfd[*t.CsfdURL] = i
			}
		}
		k := nameKey(t.Type, t.Name, t.Year)
		if _, ok := ix.byName[k]; !ok {
			ix.byName[k] = i
		}
	}
	return ix
}

// find returns the title of the catalog that is the same as the record: by the link of a film, by a link of one of its episodes,
// by the page on ČSFD, and at last by the name and the year.
func (ix *catalogIndex) find(r *Title) (int, bool) {
	ok := func(i int) bool { return ix.titles[i].Type == r.Type }
	if i, found := ix.byLink[r.SrcID]; r.SrcID != "" && found && ok(i) {
		return i, true
	}
	for _, s := range r.Seasons {
		for _, e := range s.Episodes {
			if i, found := ix.byEp[e.SrcID]; e.SrcID != "" && found && ok(i) {
				return i, true
			}
		}
	}
	if r.CsfdURL != nil {
		if i, found := ix.byCsfd[*r.CsfdURL]; found && ok(i) {
			return i, true
		}
	}
	if i, found := ix.byName[nameKey(r.Type, r.Name, r.Year)]; found {
		return i, true
	}
	return 0, false
}

// problems lists what is wrong with the record as the catalog's input (nothing when it can be imported).
func problems(in model.TitleInput) string {
	fe := in.Validate()
	if len(fe) == 0 {
		return ""
	}
	keys := make([]string, 0, len(fe))
	for k := range fe {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + fe[k]
	}
	return strings.Join(parts, "; ")
}

// BuildPlan compares the file with the catalog (the titles as LoadAll gives them). It works with an encrypted file too, because the
// titles are matched by the hash of their links; only Apply needs the file opened.
func BuildPlan(f *File, catalog []model.Title) *Plan {
	ix := newIndex(catalog)
	open := !f.Encrypted()
	p := &Plan{File: f, Items: make([]Item, 0, len(f.Titles))}
	seenLink := map[string]int{}
	for i := range f.Titles {
		rec := &f.Titles[i]
		it := Item{Index: i, Title: rec}
		in := rec.input(open)
		if !open && rec.SrcID != "" { // the address is still encrypted: check the rest of the record with a stand-in
			stand := "https://encrypted.invalid/"
			in.URL = &stand
		}
		if msg := problems(in); msg != "" {
			it.Status, it.Problem = StatusInvalid, msg
			p.Items = append(p.Items, it)
			continue
		}
		if dup := duplicateLink(rec, seenLink, i); dup >= 0 {
			it.Status, it.Problem = StatusInvalid, fmt.Sprintf("the same link as the title on line %d of the file", dup+2)
			p.Items = append(p.Items, it)
			continue
		}
		idx, found := ix.find(rec)
		if found {
			if first, taken := ix.claimed[idx]; taken {
				it.Status, it.Problem = StatusInvalid, fmt.Sprintf("the same title of the catalog as the title on line %d of the file", first+2)
				p.Items = append(p.Items, it)
				continue
			}
			ix.claimed[idx] = i
		}
		if !found {
			it.Status = StatusNew
			for _, s := range rec.Seasons {
				it.Added += len(s.Episodes)
			}
			p.Items = append(p.Items, it)
			continue
		}
		cur := &ix.titles[idx]
		it.Existing = cur
		m := mergeInto(cur, rec, open, false)
		it.Changes, it.Added = m.changes, m.added
		switch {
		case len(m.changes) == 0:
			it.Status = StatusSame
		case m.conflicts() > 0:
			it.Status = StatusConflict
		default:
			it.Status = StatusFill
		}
		if cur.Locked && it.Status != StatusSame {
			it.Status = StatusLocked
		}
		p.Items = append(p.Items, it)
	}
	return p
}

// duplicateLink returns the index of an earlier record that has one of the links of rec (-1 when none has), and remembers the links.
func duplicateLink(rec *Title, seen map[string]int, i int) int {
	ids := []string{rec.SrcID}
	for _, s := range rec.Seasons {
		for _, e := range s.Episodes {
			ids = append(ids, e.SrcID)
		}
	}
	dup := -1
	for _, id := range ids {
		if id == "" {
			continue
		}
		if j, ok := seen[id]; ok && j != i {
			dup = j
			continue
		}
		seen[id] = i
	}
	return dup
}

// Result is what Apply did.
type Result struct {
	Created, Updated, Skipped int
	Episodes                  int     // episodes added
	TitleIDs                  []int64 // the titles that were added or changed (what an update of the images and metadata is for)
}

// Apply writes the plan in one transaction. choices decides the titles that differ (Mine when missing); a locked title is
// imported only when the file is chosen for it. The file must be opened (Decrypt) when its links are encrypted. When anything
// fails, nothing is written.
func (p *Plan) Apply(ctx context.Context, st *db.Store, choices map[int]Choice) (Result, error) {
	var res Result
	if p.File.Encrypted() {
		return res, ErrNeedPassphrase
	}
	err := st.Import(ctx, func(tx *db.ImportTx) error {
		res = Result{}
		for i := range p.Items {
			it := &p.Items[i]
			theirs := choices[it.Index] == Theirs
			switch it.Status {
			case StatusNew:
				id, err := tx.CreateTitle(it.Title.input(true))
				if err != nil {
					return fmt.Errorf("%q: %w", it.Title.Name, err)
				}
				if it.Title.TmdbID != nil || it.Title.TmdbPercent != nil {
					if err := tx.SetTMDB(id, it.Title.TmdbID, it.Title.TmdbPercent); err != nil {
						return fmt.Errorf("%q: %w", it.Title.Name, err)
					}
				}
				res.Created++
				res.Episodes += it.Added
				res.TitleIDs = append(res.TitleIDs, id)
			case StatusFill, StatusConflict, StatusLocked:
				if it.Status == StatusLocked && !theirs {
					res.Skipped++
					continue
				}
				changed, added, err := applyExisting(tx, it, theirs)
				if err != nil {
					return fmt.Errorf("%q: %w", it.Title.Name, err)
				}
				if !changed {
					res.Skipped++
					continue
				}
				res.Updated++
				res.Episodes += added
				res.TitleIDs = append(res.TitleIDs, it.Existing.ID)
			default:
				res.Skipped++
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return res, nil
}

// applyExisting merges the record into the title of the catalog and writes the result.
func applyExisting(tx *db.ImportTx, it *Item, theirs bool) (changed bool, added int, err error) {
	cur := it.Existing
	m := mergeInto(cur, it.Title, true, theirs)
	if m.titleChanged(cur) {
		if err := tx.UpdateTitle(cur.ID, m.in); err != nil {
			return false, 0, err
		}
		changed = true
	}
	if m.tmdbChanged {
		if err := tx.SetTMDB(cur.ID, m.tmdbID, m.tmdbPercent); err != nil {
			return false, 0, err
		}
		changed = true
	}
	for _, op := range m.seasons {
		changed = true
		if op.add != nil {
			if _, err := tx.AddSeason(cur.ID, *op.add); err != nil {
				return false, 0, err
			}
			continue
		}
		if op.setName {
			if err := tx.SetSeasonName(op.seasonID, op.name); err != nil {
				return false, 0, err
			}
		}
		for _, eo := range op.updEps {
			if err := tx.UpdateEpisode(eo.id, eo.in); err != nil {
				return false, 0, err
			}
		}
		for _, ei := range op.addEps {
			if _, err := tx.AddEpisode(op.seasonID, ei); err != nil {
				return false, 0, err
			}
		}
	}
	return changed, m.added, nil
}

// IsPassphraseError tells a missing or wrong passphrase from other errors (the page asks for the passphrase again).
func IsPassphraseError(err error) bool {
	return errors.Is(err, ErrPassphrase) || errors.Is(err, ErrNeedPassphrase)
}

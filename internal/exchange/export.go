package exchange

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"

	"videosat/internal/model"
)

// ExportOptions are the choices of an export.
type ExportOptions struct {
	// Passphrase, when set, encrypts the links to the sources (only them).
	Passphrase string
	// Now is the time written to the header (the current time when zero); tests set it.
	Now time.Time
}

// Export writes the titles as a catalog file. The order is fixed (type, name, year, then the links), so the same catalog gives the
// same file, and a file that is not encrypted can be compared with the earlier one by diff.
func Export(w io.Writer, titles []model.Title, opt ExportOptions) error {
	var box *cipherBox
	h := Header{Format: FormatName, Version: FormatVersion}
	when := opt.Now
	if when.IsZero() {
		when = time.Now()
	}
	h.Exported = when.UTC().Format(time.RFC3339)
	if opt.Passphrase != "" {
		var err error
		if h.Encrypted, box, err = newCrypt(opt.Passphrase); err != nil {
			return err
		}
	}
	rows := make([]Title, 0, len(titles))
	for i := range titles {
		r, err := record(&titles[i], box)
		if err != nil {
			return err
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, compareTitles)

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(h); err != nil {
		return err
	}
	for i := range rows {
		if err := enc.Encode(&rows[i]); err != nil {
			return err
		}
	}
	return nil
}

func compareTitles(a, b Title) int {
	if c := strings.Compare(a.Type, b.Type); c != 0 {
		return c
	}
	if c := strings.Compare(model.Fold(a.Name), model.Fold(b.Name)); c != 0 {
		return c
	}
	ya, yb := 0, 0
	if a.Year != nil {
		ya = *a.Year
	}
	if b.Year != nil {
		yb = *b.Year
	}
	if ya != yb {
		return ya - yb
	}
	return strings.Compare(a.SrcID, b.SrcID)
}

func str(p *string) *string {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	v := *p
	return &v
}

func num(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func sorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

// link makes the pair of fields of a source link: the (possibly encrypted) address and its hash.
func link(box *cipherBox, u string) (url, id string, err error) {
	if u == "" {
		return "", "", nil
	}
	id = SrcID(u)
	if box == nil {
		return u, id, nil
	}
	url, err = box.seal(u)
	return url, id, err
}

func record(t *model.Title, box *cipherBox) (Title, error) {
	r := Title{
		Type: t.Type, Name: t.Name, OriginalName: str(t.OriginalName), Description: str(t.Description), Year: num(t.Year),
		AgeMin: num(t.AgeMin), AudioLang: str(t.AudioLang), IsDubbed: t.IsDubbed, Locked: t.Locked, SubtitleLangs: sorted(t.SubtitleLangs),
		RuntimeMin: num(t.RuntimeMin), Resolution: num(t.Resolution), CsfdPercent: num(t.CsfdPercent), CsfdURL: str(t.CsfdURL),
		TmdbID: num(t.TmdbID), TmdbPercent: num(t.TmdbPercent), Director: str(t.Director), Country: str(t.Country),
		Collections: sorted(t.Collections), Tags: sorted(t.Tags),
	}
	if t.URL != nil {
		var err error
		if r.URL, r.SrcID, err = link(box, *t.URL); err != nil {
			return r, err
		}
	}
	for _, s := range t.Seasons {
		rs := Season{Number: s.Number, Name: str(s.Name)}
		for _, e := range s.Episodes {
			re := Episode{Number: e.Number, Name: str(e.Name), RuntimeMin: num(e.RuntimeMin), Resolution: num(e.Resolution)}
			var err error
			if re.URL, re.SrcID, err = link(box, e.URL); err != nil {
				return r, err
			}
			rs.Episodes = append(rs.Episodes, re)
		}
		slices.SortFunc(rs.Episodes, func(a, b Episode) int { return a.Number - b.Number })
		r.Seasons = append(r.Seasons, rs)
	}
	slices.SortFunc(r.Seasons, func(a, b Season) int { return a.Number - b.Number })
	return r, nil
}

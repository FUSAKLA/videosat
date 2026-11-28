// Package exchange exports the catalog to a portable JSON Lines file and imports it again, without any network access.
//
// The first line of the file is the Header, every other line is one title with its seasons and episodes. Everything the owner
// made of the catalog is in it (names, descriptions, scores, tags, collections, the links to the sources); what belongs to a
// person (progress, watched, settings) and the files of images are not. The links to the sources can be encrypted with a
// passphrase (see crypt.go), the rest of the file stays readable.
package exchange

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// FormatName and FormatVersion identify the file; a newer version is refused instead of being read wrongly.
	FormatName    = "videosat-catalog"
	FormatVersion = 1

	// maxLine is the longest line read (descriptions are up to 2000 characters, a series has all its episodes on one line).
	maxLine = 4 << 20
)

// Header is the first line of the file.
type Header struct {
	Format    string `json:"format"`
	Version   int    `json:"version"`
	Exported  string `json:"exported,omitempty"`
	Encrypted *Crypt `json:"encrypted,omitempty"` // present when the links to the sources are encrypted
}

// Title is one line of the file.
type Title struct {
	Type          string   `json:"type"` // film | series | video
	Name          string   `json:"name"`
	OriginalName  *string  `json:"original_name,omitempty"`
	Description   *string  `json:"description,omitempty"`
	Year          *int     `json:"year,omitempty"`
	AgeMin        *int     `json:"age_min,omitempty"`
	AudioLang     *string  `json:"audio_lang,omitempty"`
	IsDubbed      bool     `json:"is_dubbed,omitempty"`
	Locked        bool     `json:"locked,omitempty"` // the importer leaves the title alone: it was fixed by hand
	SubtitleLangs []string `json:"subtitle_langs,omitempty"`
	RuntimeMin    *int     `json:"runtime_min,omitempty"`
	Resolution    *int     `json:"resolution,omitempty"`
	CsfdPercent   *int     `json:"csfd_percent,omitempty"`
	CsfdURL       *string  `json:"csfd_url,omitempty"`
	TmdbID        *int     `json:"tmdb_id,omitempty"`
	TmdbPercent   *int     `json:"tmdb_percent,omitempty"`
	Director      *string  `json:"director,omitempty"`
	Country       *string  `json:"country,omitempty"`
	Collections   []string `json:"collections,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	URL           string   `json:"url,omitempty"`    // the source of a film (plain, or "enc:v1:…" when encrypted)
	SrcID         string   `json:"src_id,omitempty"` // sha256 of the URL: how titles are matched without reading the URL
	Seasons       []Season `json:"seasons,omitempty"`
}

// Season is a season of a series.
type Season struct {
	Number   int       `json:"number"`
	Name     *string   `json:"name,omitempty"`
	Episodes []Episode `json:"episodes,omitempty"`
}

// Episode is an episode; one without a URL is known by its name only.
type Episode struct {
	Number     int     `json:"number"`
	Name       *string `json:"name,omitempty"`
	URL        string  `json:"url,omitempty"`
	SrcID      string  `json:"src_id,omitempty"`
	RuntimeMin *int    `json:"runtime_min,omitempty"`
	Resolution *int    `json:"resolution,omitempty"`
}

// SrcID is the identifier of a source link: the hash of its address.
func SrcID(url string) string {
	if url == "" {
		return ""
	}
	h := sha256.Sum256([]byte(url))
	return hex.EncodeToString(h[:])
}

// File is a parsed file.
type File struct {
	Header Header
	Titles []Title
	// decrypted is set when the encrypted links were opened with the passphrase (or there was nothing to open).
	decrypted bool
}

// Encrypted tells that the links in the file are encrypted and not opened yet: the file can be compared with the catalog but not
// imported.
func (f *File) Encrypted() bool { return f.Header.Encrypted != nil && !f.decrypted }

// ErrFormat is returned for a file that is not a catalog file (or is of a newer version).
var ErrFormat = errors.New("not a videosat catalog file")

// Parse reads a whole file. A problem in a line is reported with its number.
func Parse(r io.Reader) (*File, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	f := &File{}
	line := 0
	for sc.Scan() {
		line++
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		if line == 1 || f.Header.Format == "" {
			if err := json.Unmarshal(b, &f.Header); err != nil || f.Header.Format != FormatName {
				return nil, fmt.Errorf("%w: the first line is not the header", ErrFormat)
			}
			if f.Header.Version < 1 || f.Header.Version > FormatVersion {
				return nil, fmt.Errorf("%w: version %d is not supported (this program reads up to %d)", ErrFormat, f.Header.Version, FormatVersion)
			}
			continue
		}
		var t Title
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		if t.Name == "" || t.Type == "" {
			return nil, fmt.Errorf("line %d: the title has no type or name", line)
		}
		f.Titles = append(f.Titles, t)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("line %d: %w", line+1, err)
	}
	if f.Header.Format == "" {
		return nil, fmt.Errorf("%w: empty file", ErrFormat)
	}
	f.decrypted = f.Header.Encrypted == nil
	if f.decrypted {
		f.fillSrcIDs()
	}
	return f, nil
}

// fillSrcIDs adds the src_id to the links of a plain file written by hand.
func (f *File) fillSrcIDs() {
	for i := range f.Titles {
		t := &f.Titles[i]
		if t.SrcID == "" {
			t.SrcID = SrcID(t.URL)
		}
		for si := range t.Seasons {
			for ei := range t.Seasons[si].Episodes {
				e := &t.Seasons[si].Episodes[ei]
				if e.SrcID == "" {
					e.SrcID = SrcID(e.URL)
				}
			}
		}
	}
}

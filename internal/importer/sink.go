package importer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"videosat/internal/importer/titles"
	"videosat/internal/model"
)

// ErrDuplicate means the link of a new title is already in the catalog.
var ErrDuplicate = errors.New("the link is already in the catalog")

// DuplicateError is ErrDuplicate with the title that has the link already (ID 0 when not known).
type DuplicateError struct {
	ID   int64
	Name string
}

func (e *DuplicateError) Error() string {
	return fmt.Sprintf("the link is already the one of %q", e.Name)
}
func (e *DuplicateError) Is(target error) bool { return target == ErrDuplicate }

// Sink is where the found titles go: the catalog.
type Sink interface {
	// Catalog returns all titles with their seasons and episodes.
	Catalog(ctx context.Context) ([]model.Title, error)
	// Get returns one title.
	Get(ctx context.Context, id int64) (model.Title, error)
	// Create adds a new title (ErrDuplicate when its link is already there) and returns its ID.
	Create(ctx context.Context, t titles.Title, img *Images) (int64, error)
	// Fill completes an existing title from a freshly found one: it adds what the title lacks (images, description, year,
	// runtime, episodes) and never overwrites anything. It returns what was added.
	Fill(ctx context.Context, have model.Title, found titles.Title, img *Images) ([]string, error)
}

// Uploader stores an image file as catalog media and returns its name.
type Uploader interface {
	Upload(ctx context.Context, path, kind string) (string, error)
}

// Images uploads the local images of one title, every file once: posters/<film id>.jpg and the sibling previews/<film id>.gif.
type Images struct {
	ctx                     context.Context
	up                      Uploader
	postersDir, previewsDir string
	uploaded                map[string]string // local path -> media file
	errs                    []string
}

// NewImages prepares the uploads of images found in postersDir (and in the sibling previews directory).
func NewImages(ctx context.Context, up Uploader, postersDir string) *Images {
	return &Images{ctx: ctx, up: up, postersDir: postersDir, previewsDir: filepath.Join(filepath.Dir(filepath.Clean(postersDir)), "previews"),
		uploaded: map[string]string{}}
}

func (im *Images) upload(dir, name, kind string) string {
	path := filepath.Join(dir, name)
	if f, ok := im.uploaded[path]; ok {
		return f
	}
	if !fileExists(path) {
		return ""
	}
	f, err := im.up.Upload(im.ctx, path, kind)
	if err != nil {
		im.errs = append(im.errs, kind+": "+err.Error()) // a title is saved even without an image
	}
	im.uploaded[path] = f
	return f
}

// Poster uploads the poster of a film (recording) and returns its media file ("" when there is none).
func (im *Images) Poster(filmID int) string {
	return im.upload(im.postersDir, fmt.Sprintf("%d.jpg", filmID), model.KindPoster)
}

// Preview uploads the animated preview of a film (recording) and returns its media file ("" when there is none).
func (im *Images) Preview(filmID int) string {
	return im.upload(im.previewsDir, fmt.Sprintf("%d.gif", filmID), model.KindPreview)
}

// Files are the media files this upload stored.
func (im *Images) Files() []string {
	var out []string
	for _, f := range im.uploaded {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Errors returns the upload errors as one note ("" when there were none).
func (im *Images) Errors() string { return strings.Join(im.errs, "; ") }

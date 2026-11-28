// Package media stores and checks images and GIFs (no conversion and no decoding of the whole image).
package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"

	"videosat/internal/config"
	"videosat/internal/db"
	"videosat/internal/model"
)

var (
	ErrTooLarge    = errors.New("soubor je příliš velký")
	ErrUnsupported = errors.New("nepodporovaný formát souboru")
)

// InvalidError is an error in the file content (e.g. dimensions over the limit).
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

type kindSpec struct {
	formats  map[string]string // detected content type → extension
	maxBytes int64
	maxPx    int
	label    string
	// resize: an oversized image is shrunk and encoded as JPEG instead of being rejected; up to maxUpload bytes can be uploaded.
	resize    bool
	maxUpload int64
}

type Manager struct {
	mediaDir, tmpDir, incomingDir string
	store                         *db.Store
	specs                         map[string]kindSpec
	sem                           chan struct{}
}

func New(cfg *config.Config, store *db.Store) *Manager {
	return &Manager{
		mediaDir: cfg.MediaDir(), tmpDir: cfg.MediaTmpDir(), incomingDir: cfg.IncomingDir(),
		store: store,
		specs: map[string]kindSpec{
			model.KindPoster: {
				formats:  map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"},
				maxBytes: cfg.MaxPosterBytes, maxPx: cfg.MaxPosterPx, label: "JPEG, PNG nebo WebP",
				resize: true, maxUpload: max(cfg.MaxBackgroundUploadBytes, cfg.MaxPosterBytes),
			},
			model.KindBackground: {
				formats:  map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"},
				maxBytes: cfg.MaxBackgroundBytes, maxPx: cfg.MaxBackgroundPx, label: "JPEG, PNG nebo WebP",
				resize: true, maxUpload: max(cfg.MaxBackgroundUploadBytes, cfg.MaxBackgroundBytes),
			},
			model.KindPreview: {
				formats:  map[string]string{"image/gif": ".gif"},
				maxBytes: cfg.MaxPreviewBytes, maxPx: cfg.MaxPreviewPx, label: "GIF",
			},
		},
		sem: make(chan struct{}, 1),
	}
}

// CleanTmp removes leftovers of unfinished uploads (at startup).
func (m *Manager) CleanTmp() error {
	entries, err := os.ReadDir(m.tmpDir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, os.RemoveAll(filepath.Join(m.tmpDir, e.Name())))
	}
	return errors.Join(errs...)
}

func randomName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Save checks and stores one file. Only one file is processed at a time.
func (m *Manager) Save(ctx context.Context, r io.Reader, kind string) (*model.MediaFile, error) {
	spec, ok := m.specs[kind]
	if !ok {
		return nil, model.FieldErrors{"kind": "musí být poster, preview nebo background"}
	}
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	tmp, err := os.CreateTemp(m.tmpDir, "up-*")
	if err != nil {
		return nil, fmt.Errorf("temporary file: %w", err)
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		tmp.Close()
		if !keep {
			os.Remove(tmpName)
		}
	}()

	limit := spec.maxBytes
	if spec.resize {
		limit = spec.maxUpload
	}
	n, err := io.Copy(tmp, io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if n > limit {
		return nil, fmt.Errorf("%w (limit %d kB)", ErrTooLarge, limit/1024)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	head := make([]byte, 512)
	hn, _ := io.ReadFull(tmp, head)
	ext, ok := spec.formats[http.DetectContentType(head[:hn])]
	if !ok {
		return nil, fmt.Errorf("%w: pro %s je povolen %s", ErrUnsupported, kind, spec.label)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(tmp)
	if err != nil {
		return nil, &InvalidError{Msg: "soubor není platný obrázek"}
	}
	tooBig := cfg.Width > spec.maxPx || cfg.Height > spec.maxPx || n > spec.maxBytes
	if tooBig && !spec.resize {
		if n > spec.maxBytes {
			return nil, fmt.Errorf("%w (limit %d kB)", ErrTooLarge, spec.maxBytes/1024)
		}
		return nil, &InvalidError{Msg: fmt.Sprintf("delší strana obrázku je %d px, limit je %d px", max(cfg.Width, cfg.Height), spec.maxPx)}
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if tooBig {
		w, h, size, err := shrinkFile(tmpName, spec)
		if err != nil {
			return nil, err
		}
		cfg.Width, cfg.Height, n, ext = w, h, size, ".jpg"
	}

	base, err := randomName()
	if err != nil {
		return nil, err
	}
	mf := model.MediaFile{File: base + ext, Kind: kind, Bytes: n, Width: cfg.Width, Height: cfg.Height}
	final := filepath.Join(m.mediaDir, mf.File)
	if err := os.Rename(tmpName, final); err != nil {
		return nil, fmt.Errorf("storing the file: %w", err)
	}
	keep = true
	if err := m.store.AddMedia(ctx, mf); err != nil {
		os.Remove(final)
		return nil, fmt.Errorf("writing to the database: %w", err)
	}
	return &mf, nil
}

// Delete removes the record and the file; a file in use is returned as *db.InUseError.
func (m *Manager) Delete(ctx context.Context, file string) error {
	if !ValidName(file) {
		return db.ErrNotFound
	}
	if err := m.store.DeleteMedia(ctx, file); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(m.mediaDir, file)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ValidName checks that it is a file name generated by the server.
func ValidName(name string) bool {
	base, ext, ok := strings.Cut(name, ".")
	if !ok || len(base) != 16 {
		return false
	}
	if _, err := hex.DecodeString(base); err != nil || strings.ToLower(base) != base {
		return false
	}
	switch ext {
	case "jpg", "png", "webp", "gif":
		return true
	}
	return false
}

// Path returns the path to a media file.
func (m *Manager) Path(file string) string { return filepath.Join(m.mediaDir, file) }

type ImportRequest struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type Imported struct {
	Name string `json:"name"`
	model.MediaFile
}

type Rejected struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type ImportResult struct {
	Imported []Imported `json:"imported"`
	Rejected []Rejected `json:"rejected"`
}

// Import processes the files from incoming/; without a list all regular files in the folder.
func (m *Manager) Import(ctx context.Context, reqs []ImportRequest) (*ImportResult, error) {
	res := &ImportResult{Imported: []Imported{}, Rejected: []Rejected{}}
	if reqs == nil {
		entries, err := os.ReadDir(m.incomingDir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			reqs = append(reqs, ImportRequest{Name: e.Name()})
		}
	}
	for _, rq := range reqs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		mf, err := m.importOne(ctx, rq)
		if err != nil {
			res.Rejected = append(res.Rejected, Rejected{Name: rq.Name, Reason: Reason(err)})
			continue
		}
		res.Imported = append(res.Imported, Imported{Name: rq.Name, MediaFile: *mf})
	}
	return res, nil
}

func (m *Manager) importOne(ctx context.Context, rq ImportRequest) (*model.MediaFile, error) {
	if rq.Name == "" || rq.Name != filepath.Base(rq.Name) || strings.ContainsAny(rq.Name, `/\`) || rq.Name == ".." || rq.Name == "." {
		return nil, &InvalidError{Msg: "neplatný název souboru"}
	}
	path := filepath.Join(m.incomingDir, rq.Name)
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, &InvalidError{Msg: "soubor neexistuje"}
	}
	if !fi.Mode().IsRegular() {
		return nil, &InvalidError{Msg: "není běžný soubor (podsložky a odkazy se neimportují)"}
	}
	kind := rq.Kind
	if kind == "" {
		kind = model.KindPoster
		if strings.EqualFold(filepath.Ext(rq.Name), ".gif") {
			kind = model.KindPreview
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mf, err := m.Save(ctx, f, kind)
	if err != nil {
		return nil, err
	}
	f.Close()
	if err := os.Remove(path); err != nil {
		return mf, fmt.Errorf("removing from incoming: %w", err)
	}
	return mf, nil
}

// Reason converts a check error to a Czech reason for the user.
func Reason(err error) string {
	var inv *InvalidError
	var fe model.FieldErrors
	switch {
	case errors.As(err, &inv):
		return inv.Msg
	case errors.As(err, &fe):
		for _, m := range fe {
			return m
		}
	}
	return err.Error()
}

// shrinkFile shrinks the image in the file to the limits of its kind (dimension and size), rotates it according to EXIF and rewrites
// it as a JPEG. It returns the new dimensions and size.
func shrinkFile(path string, spec kindSpec) (w, h int, size int64, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, 0, err
	}
	if cfg, _, derr := image.DecodeConfig(bytes.NewReader(data)); derr == nil && cfg.Width*cfg.Height > maxSourcePixels {
		return 0, 0, 0, &InvalidError{Msg: fmt.Sprintf("obrázek má %d Mpx, zmenšit lze nejvýše %d Mpx", cfg.Width*cfg.Height/1_000_000, maxSourcePixels/1_000_000)}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, 0, 0, &InvalidError{Msg: "obrázek se nepodařilo načíst"}
	}
	data = nil // free the memory before shrinking
	small := orient(downscale(img, spec.maxPx), exifOrientation(mustRead(path)))
	out, err := encodeJPEG(small, spec.maxBytes)
	if err != nil {
		return 0, 0, 0, &InvalidError{Msg: err.Error()}
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return 0, 0, 0, err
	}
	b := small.Bounds()
	return b.Dx(), b.Dy(), int64(len(out)), nil
}

func mustRead(path string) []byte {
	b, _ := os.ReadFile(path)
	return b
}

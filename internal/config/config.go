// Package config loads and validates the configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const minTokenLen = 32

type Config struct {
	Addr               string
	DataDir            string
	AdminPIN           string
	APIToken           string
	MaxPosterBytes     int64
	MaxPosterPx        int
	MaxPreviewBytes    int64
	MaxPreviewPx       int
	MaxBackgroundBytes int64
	MaxBackgroundPx    int
	// MaxBackgroundUploadBytes is the largest uploaded background file; the server shrinks it to the limits above.
	MaxBackgroundUploadBytes int64
	// ImportEnabled turns on the importer of the administration (it fills the catalog from the wanted list).
	ImportEnabled bool
	// TMDBKey is the key to The Movie Database (v3 key or v4 token); with it the importer looks up the directors.
	TMDBKey string
	// VideoDir is the directory for locally stored videos; empty switches the downloading off.
	VideoDir string
	// Stream plays the videos of supported sites (přehraj.to) in the catalog's own player straight from the site
	// when they are not stored locally; the browser loads the video from the site, the server only reads the page of the recording.
	Stream bool
	// VideoMaxBytes caps the space the stored videos take (0 = only the free space of the disk limits it).
	VideoMaxBytes int64
	// PauseOnPlay stops the importer and the downloader while a video is being played (the Pi is slow and the sites limit requests).
	PauseOnPlay bool
	// VideoPause is the wait between two downloaded videos; VideoReserveBytes the free space always left on the disk.
	VideoPause        time.Duration
	VideoReserveBytes int64

	// HTTP server timeouts (the video file is served with the write timeout off).
	HTTPHeaderTimeout, HTTPReadTimeout, HTTPWriteTimeout, HTTPIdleTimeout time.Duration

	// TaskWorkers is how many actions of a kind (update images, update metadata, check links) run at the same time.
	TaskWorkersImages, TaskWorkersMetadata, TaskWorkersLinks, TaskWorkersPrehraj, TaskWorkersImport int

	// Importer: the shortest pause between requests to přehraj.to and to DAFilms, the number of workers, how often the catalog is read again.
	PrehrajDelay, DAFilmsDelay time.Duration
	ImportWorkers              int
	CatalogRefresh             time.Duration

	// Login: the failed attempts per address within the window, the lifetime of a login.
	LoginMaxFailures int
	LoginWindow      time.Duration
	SessionTTL       time.Duration
}

// VideoEnabled reports whether videos can be stored locally.
func (c *Config) VideoEnabled() bool { return c.VideoDir != "" }

func (c *Config) DBPath() string      { return filepath.Join(c.DataDir, "catalog.db") }
func (c *Config) MediaDir() string    { return filepath.Join(c.DataDir, "media") }
func (c *Config) IncomingDir() string { return filepath.Join(c.DataDir, "incoming") }
func (c *Config) MediaTmpDir() string { return filepath.Join(c.MediaDir(), ".tmp") }

// ImportDir holds the importer's cache, downloaded images and state.
func (c *Config) ImportDir() string { return filepath.Join(c.DataDir, "import") }

// Load loads the configuration. Secrets (PIN, token) are required only with requireSecrets.
func Load(getenv func(string) string, requireSecrets bool) (*Config, error) {
	var errs []error
	str := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	num := func(key string, def int64) int64 {
		v := getenv(key)
		if v == "" {
			return def
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive integer, got %q", key, v))
			return def
		}
		return n
	}
	flag := func(key string, def bool) bool {
		v := getenv(key)
		if v == "" {
			return def
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false, got %q", key, v))
			return def
		}
		return b
	}
	c := &Config{
		Addr:                     str("KATALOG_ADDR", ":8080"),
		DataDir:                  str("KATALOG_DATA_DIR", "/var/lib/katalog"),
		AdminPIN:                 getenv("KATALOG_ADMIN_PIN"),
		APIToken:                 getenv("KATALOG_API_TOKEN"),
		MaxPosterBytes:           num("KATALOG_MAX_POSTER_BYTES", 1<<20),
		MaxPosterPx:              int(num("KATALOG_MAX_POSTER_PX", 1200)),
		MaxPreviewBytes:          num("KATALOG_MAX_PREVIEW_BYTES", 1536<<10),
		MaxPreviewPx:             int(num("KATALOG_MAX_PREVIEW_PX", 480)),
		MaxBackgroundBytes:       num("KATALOG_MAX_BACKGROUND_BYTES", 2<<20),
		MaxBackgroundPx:          int(num("KATALOG_MAX_BACKGROUND_PX", 1920)),
		MaxBackgroundUploadBytes: num("KATALOG_MAX_BACKGROUND_UPLOAD_BYTES", 20<<20),
		ImportEnabled:            flag("KATALOG_IMPORT", true),
		TMDBKey:                  strings.TrimSpace(getenv("KATALOG_TMDB_KEY")),
		VideoDir:                 strings.TrimSpace(getenv("KATALOG_VIDEO_DIR")),
		Stream:                   flag("KATALOG_STREAM", true),

		PauseOnPlay: true,
		VideoPause:  5 * time.Second, VideoReserveBytes: 1 << 30,
		HTTPHeaderTimeout: 10 * time.Second, HTTPReadTimeout: 30 * time.Second, HTTPWriteTimeout: 30 * time.Second, HTTPIdleTimeout: 60 * time.Second,
		TaskWorkersImages: 2, TaskWorkersMetadata: 2, TaskWorkersLinks: 1, TaskWorkersPrehraj: 1, TaskWorkersImport: 4,
		PrehrajDelay: time.Second, DAFilmsDelay: 1500 * time.Millisecond, ImportWorkers: 2, CatalogRefresh: 30 * time.Second,
		LoginMaxFailures: 5, LoginWindow: 15 * time.Minute, SessionTTL: 30 * 24 * time.Hour,
	}
	if getenv("KATALOG_VIDEO_MAX_GB") != "" {
		c.VideoMaxBytes = num("KATALOG_VIDEO_MAX_GB", 0) << 30
	}
	// The PIN and the token are optional: without them the first visit of the administration sets them (/admin/setup).
	if requireSecrets && c.APIToken != "" && len(c.APIToken) < minTokenLen {
		errs = append(errs, fmt.Errorf("KATALOG_API_TOKEN must have at least %d characters (or leave it empty and generate the token in the administration)", minTokenLen))
	}
	return c, errors.Join(errs...)
}

// EnsureDirs creates missing directories and checks that they are writable.
func (c *Config) EnsureDirs() error {
	for _, d := range []string{c.DataDir, c.MediaDir(), c.IncomingDir(), c.MediaTmpDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("cannot create directory %s: %w", d, err)
		}
	}
	for _, d := range []string{c.DataDir, c.MediaDir(), c.IncomingDir()} {
		f, err := os.CreateTemp(d, ".write-test-*")
		if err != nil {
			return fmt.Errorf("directory %s is not writable: %w", d, err)
		}
		f.Close()
		os.Remove(f.Name())
	}
	return nil
}

// MaxUploadBytes is the largest uploaded file body across all media kinds.
func (c *Config) MaxUploadBytes() int64 {
	return max(c.MaxPosterBytes, c.MaxPreviewBytes, c.MaxBackgroundBytes, c.MaxBackgroundUploadBytes)
}

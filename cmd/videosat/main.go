// Command videosat: serve | backup <file> | export | import <file> | hash-pin <PIN> | reset-auth | attach-video | video-thumbs | version.
package main

import (
	"context"
	cryptotls "crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"videosat/internal/api"
	"videosat/internal/auth"
	"videosat/internal/config"
	"videosat/internal/db"
	"videosat/internal/importer"
	"videosat/internal/media"
	"videosat/internal/model"
	"videosat/internal/pages"
	"videosat/internal/playback"
	"videosat/internal/settings"
	"videosat/internal/tlsutil"
	"videosat/internal/videodl"
	"videosat/web"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "chyba:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "version":
		fmt.Println(version)
		return nil
	case "serve":
		if err := serve(); err != nil {
			return err
		}
		if restartRequested.Load() {
			return reexec()
		}
		return nil
	case "hash-pin":
		if len(args) != 1 {
			return errors.New("usage: videosat hash-pin <PIN>   (put the output into VIDEOSAT_ADMIN_PIN)")
		}
		h, err := auth.HashPIN(args[0])
		if err != nil {
			return err
		}
		fmt.Println(h)
		return nil
	case "reset-auth":
		return withStore(false, func(ctx context.Context, _ *config.Config, st *db.Store) error {
			for _, k := range []string{db.SettingPINHash, db.SettingTokenHash, db.SettingAdminOpen, db.SettingAPIOpen} {
				if err := st.DeleteSetting(ctx, k); err != nil {
					return err
				}
			}
			fmt.Println("PIN and API token are again those of VIDEOSAT_ADMIN_PIN and VIDEOSAT_API_TOKEN and the login and the token are required again (restart the server)")
			return nil
		})
	case "attach-video":
		return attachVideo(args)
	case "video-thumbs":
		return videoThumbs()
	case "export":
		return exportCmd(args)
	case "import":
		return importCmd(args)
	case "backup":
		if len(args) != 1 {
			return errors.New("usage: videosat backup <file>")
		}
		return withStore(false, func(ctx context.Context, _ *config.Config, st *db.Store) error {
			if err := st.Backup(ctx, args[0]); err != nil {
				return fmt.Errorf("backup: %w", err)
			}
			fmt.Println("backup saved:", args[0])
			return nil
		})
	}
	return fmt.Errorf("unknown command %q (serve | backup | export | import | hash-pin | reset-auth | attach-video | video-thumbs | version)", cmd)
}

func withStore(secrets bool, fn func(context.Context, *config.Config, *db.Store) error) error {
	cfg, err := config.Load(os.Getenv, secrets)
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	st, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	return fn(ctx, cfg, st)
}

// restartRequested is set by the administration (save & restart); serve then returns and run starts the program again.
var restartRequested atomic.Bool

func serve() error {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := config.Load(os.Getenv, true)
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	sigctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigctx)
	defer cancel()

	st, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()

	// the environment gives the defaults, what was saved in the administration wins
	base := *cfg
	if err := config.Overlay(cfg, func(k string) (string, bool, error) { return st.Setting(ctx, k) }); err != nil {
		log.Warn("some saved settings are invalid and were skipped", "err", err)
	}
	if v, ok, err := st.Setting(ctx, db.SettingTMDBKey); err != nil {
		return err
	} else if ok {
		cfg.TMDBKey = v // empty = switched off
	}

	firecrawlKey, _, err := st.Setting(ctx, db.SettingFirecrawlKey)
	if err != nil {
		return err
	}

	mm := media.New(cfg, st)
	if err := mm.CleanTmp(); err != nil {
		return fmt.Errorf("cleaning media/.tmp: %w", err)
	}
	authz := auth.New(cfg.AdminPIN, cfg.APIToken)
	authz.Configure(cfg.LoginMaxFailures, cfg.LoginWindow, cfg.SessionTTL)
	if err := loadAuthOverrides(ctx, st, authz); err != nil {
		return err
	}
	tracker := playback.New() // somebody is watching: the importer and the downloader wait
	tracker.SetEnabled(cfg.PauseOnPlay)
	srv := api.New(cfg, st, mm, authz, web.FS, version, log)
	var imp *importer.Service
	if cfg.ImportEnabled {
		imp, err = importer.New(importer.Options{
			Dir: cfg.ImportDir(), Wanted: st, Logger: log, TMDBKey: cfg.TMDBKey, FirecrawlKey: firecrawlKey,
			Gate: tracker.Wait, Workers: cfg.ImportWorkers,
			LinkCheckEvery: linkCheckEvery(cfg.LinkCheckEvery),
			TaskWorkers:    importer.TaskWorkers{Update: cfg.TaskWorkersImages, Links: cfg.TaskWorkersLinks, Import: cfg.TaskWorkersImport}, PrehrajDelay: cfg.PrehrajDelay, DAFilmsDelay: cfg.DAFilmsDelay, Refresh: cfg.CatalogRefresh,
			Sink: &importer.StoreSink{Store: st, Media: mm, Reload: srv.Reload},
		})
		if err != nil {
			return fmt.Errorf("importer: %w", err)
		}
		srv.SetImporter(imp)
	}
	vs, err := videoSettings(ctx, st, cfg)
	if err != nil {
		return err
	}
	vd := videodl.NewController(ctx, st, log, tracker, vs) // the downloader follows the settings of the administration
	srv.SetVideos(vd)
	if imp != nil {
		imp.SetSnapshotter(func(ctx context.Context, t model.Title) string { return storedSnapshot(ctx, st, vd, t) })
		imp.SetFrames(func(ctx context.Context, t model.Title, episodeID int64) []string {
			return storedFrames(ctx, st, vd, t, episodeID)
		})
	}
	srv.SetPlayback(tracker)

	// the settings that can change while the server runs
	apply := func(c *config.Config) {
		cur := vd.Settings()
		cur.MaxBytes, cur.Reserve, cur.Pause = c.VideoMaxBytes, c.VideoReserveBytes, c.VideoPause
		vd.Apply(cur)
		authz.Configure(c.LoginMaxFailures, c.LoginWindow, c.SessionTTL)
		tracker.SetEnabled(c.PauseOnPlay)
		if imp != nil {
			imp.SetEnabled(c.ImportEnabled) // a switch that works at once (turning it on is only possible when the server started with it on)
		}
	}
	restart := func() {
		restartRequested.Store(true)
		go func() { time.Sleep(500 * time.Millisecond); cancel() }() // after the response has been sent
	}
	sm := settings.New(st, base, *cfg, apply, restart)
	srv.SetSettings(sm)
	if (cfg.TLSCert != "") != (cfg.TLSKey != "") {
		return errors.New("https needs both the certificate and its key (VIDEOSAT_TLS_CERT and VIDEOSAT_TLS_KEY)")
	}
	certFile, keyFile := cfg.TLSCert, cfg.TLSKey
	if certFile == "" && cfg.TLSSelfSigned { // no certificate given: one of our own, kept in the data directory
		var fingerprint string
		var cerr error
		certFile, keyFile, fingerprint, cerr = tlsutil.Ensure(filepath.Join(cfg.DataDir, "tls"), tlsutil.Hosts(cfg.TLSHosts))
		if cerr != nil {
			return fmt.Errorf("self-signed certificate: %w", cerr)
		}
		log.Info("https with a self-signed certificate: trust it once on every device (download: /admin/certificate.crt)", "sha256", fingerprint)
	}
	srv.SetPages(pages.New(pages.Deps{
		Catalog: srv.Catalog(), Store: st, Media: mm, Auth: authz, Cfg: cfg, Reload: srv.Reload, Version: version, Log: log, Importer: imp, Videos: vd, Streamer: vd, Settings: sm, Playback: tracker, CertFile: certFile, HTTPS: certFile != "" && keyFile != "",
	}))
	if err := srv.Reload(ctx); err != nil {
		return fmt.Errorf("loading the catalog: %w", err)
	}

	if imp != nil {
		imp.Start(ctx) // runs until the server stops; it only works on what was queued (or on start with the autostart setting)
	}

	hs := &http.Server{
		Addr: cfg.Addr, Handler: srv.Handler(),
		ReadHeaderTimeout: cfg.HTTPHeaderTimeout, ReadTimeout: cfg.HTTPReadTimeout,
		WriteTimeout: cfg.HTTPWriteTimeout, IdleTimeout: cfg.HTTPIdleTimeout,
	}
	errc := make(chan error, 2)
	tls := certFile != "" && keyFile != ""
	go func() { errc <- hs.ListenAndServe() }() // plain http always (cfg.Addr)
	var hss *http.Server
	if tls { // and https on its own address, only with a certificate
		hss = &http.Server{
			Addr: cfg.TLSAddr, Handler: srv.Handler(),
			ReadHeaderTimeout: cfg.HTTPHeaderTimeout, ReadTimeout: cfg.HTTPReadTimeout,
			WriteTimeout: cfg.HTTPWriteTimeout, IdleTimeout: cfg.HTTPIdleTimeout,
			TLSConfig: &cryptotls.Config{MinVersion: cryptotls.VersionTLS12, GetCertificate: tlsutil.Reloader(certFile, keyFile)},
		}
		go func() { errc <- hss.ListenAndServeTLS("", "") }()
	}
	log.Info("catalog is running", "addr", cfg.Addr, "https_addr", map[bool]string{true: cfg.TLSAddr, false: ""}[tls], "version", version, "data_dir", cfg.DataDir)
	if authz.SetupNeeded() {
		log.Warn("no PIN is set yet: open /admin/setup in the browser to set it (the first visitor sets it)")
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down", "restart", restartRequested.Load())
	sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer scancel()
	if hss != nil {
		_ = hss.Shutdown(sctx)
	}
	return hs.Shutdown(sctx)
}

// reexec replaces the process by a fresh one (the same binary and arguments), which is what "save & restart" does.
func reexec() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(exe, os.Args, os.Environ())
}

// videoSettings starts from the environment (the directory enables downloading, VIDEOSAT_STREAM) and lets what was saved
// in the administration override it.
func videoSettings(ctx context.Context, st *db.Store, cfg *config.Config) (videodl.Settings, error) {
	s := videodl.Settings{Dir: cfg.VideoDir, Download: cfg.VideoDir != "", Stream: cfg.Stream, MaxBytes: cfg.VideoMaxBytes, Reserve: cfg.VideoReserveBytes, Pause: cfg.VideoPause}
	if v, ok, err := st.Setting(ctx, db.SettingVideoDir); err != nil {
		return s, err
	} else if ok {
		s.Dir = v
	}
	if v, ok, err := st.Setting(ctx, db.SettingVideoDownload); err != nil {
		return s, err
	} else if ok {
		s.Download = v == "1"
	}
	if v, ok, err := st.Setting(ctx, db.SettingStream); err != nil {
		return s, err
	} else if ok {
		s.Stream = v == "1"
	}
	return s, nil
}

// loadAuthOverrides applies the PIN and the API token changed in the administration (stored as hashes).
func loadAuthOverrides(ctx context.Context, st *db.Store, a *auth.Auth) error {
	if v, ok, err := st.Setting(ctx, db.SettingAPIOpen); err != nil {
		return err
	} else if ok {
		a.SetAPIOpen(v == "1")
	}
	if v, ok, err := st.Setting(ctx, db.SettingAdminOpen); err != nil {
		return err
	} else if ok {
		a.SetOpen(v == "1")
	}
	if v, ok, err := st.Setting(ctx, db.SettingPINHash); err != nil {
		return err
	} else if ok {
		a.SetPINHash(v)
	}
	if v, ok, err := st.Setting(ctx, db.SettingTokenHash); err != nil {
		return err
	} else if ok {
		a.SetTokenHash(v)
	}
	return nil
}

// attachVideo puts a video file made by hand (e.g. downloaded from a site the catalog does not read) into the video directory and
// records it as the local video of an episode or of a film. The server picks it up without a restart.
func attachVideo(args []string) error {
	usage := errors.New("usage: videosat attach-video episode <episode id> <file.mp4> | videosat attach-video film <title id> <file.mp4>   (needs VIDEOSAT_VIDEO_DIR)")
	if len(args) != 3 {
		return usage
	}
	id, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || id < 1 {
		return usage
	}
	return withStore(false, func(ctx context.Context, cfg *config.Config, st *db.Store) error {
		if !cfg.VideoEnabled() {
			return errors.New("VIDEOSAT_VIDEO_DIR is not set")
		}
		var titleID, episodeID int64
		switch args[0] {
		case "episode":
			ep, err := st.GetEpisode(ctx, id)
			if err != nil {
				return fmt.Errorf("episode %d: %w", id, err)
			}
			if titleID, err = st.EpisodeTitleID(ctx, ep.ID); err != nil {
				return err
			}
			episodeID = ep.ID
		case "film":
			titleID = id
		default:
			return usage
		}
		name, size, err := videodl.Attach(cfg.VideoDir, args[2])
		if err != nil {
			return err
		}
		replaced, err := st.AttachLocal(ctx, titleID, episodeID, name, size)
		if err != nil {
			_ = os.Remove(filepath.Join(cfg.VideoDir, name))
			return err
		}
		if replaced != "" && videodl.ValidName(replaced) {
			_ = os.Remove(filepath.Join(cfg.VideoDir, replaced))
			_ = videodl.RemoveThumbs(cfg.VideoDir, replaced)
		}
		fmt.Printf("attached %s (%d MB) as %s\n", filepath.Base(args[2]), size>>20, name)
		if err := videodl.MakeThumbs(ctx, cfg.VideoDir, name); err != nil { // the preview of the seek bar; the video plays without it
			fmt.Fprintln(os.Stderr, "no snapshots for the seek bar (videosat video-thumbs makes them later):", err)
		}
		return nil
	})
}

// videoThumbs makes the snapshots for the preview of the seek bar of the stored videos that have none (needs ffmpeg).
func videoThumbs() error {
	return withStore(false, func(ctx context.Context, cfg *config.Config, st *db.Store) error {
		if !cfg.VideoEnabled() {
			return errors.New("VIDEOSAT_VIDEO_DIR is not set")
		}
		rows, err := st.ListAllLocal(ctx)
		if err != nil {
			return err
		}
		made, failed := 0, 0
		for _, r := range rows {
			if r.Status != db.LocalDone || !videodl.ValidName(r.File) || videodl.HasThumbs(cfg.VideoDir, r.File) {
				continue
			}
			if err := videodl.MakeThumbs(ctx, cfg.VideoDir, r.File); err != nil {
				if errors.Is(err, videodl.ErrNoFFmpeg) {
					return err
				}
				failed++
				fmt.Fprintf(os.Stderr, "%s %s: %v\n", r.TitleName, r.Label, err)
				continue
			}
			made++
		}
		fmt.Printf("snapshots made for %d videos, %d failed\n", made, failed)
		return nil
	})
}

// storedFrames lists the snapshots (in the order of the video) of the stored video of a title (the film, or the first stored episode of a
// series), made with ffmpeg when it has none yet; nil when the title has no stored video or there is nothing to take pictures from.
func storedFrames(ctx context.Context, st *db.Store, vd *videodl.Controller, t model.Title, episodeID int64) []string {
	if !vd.Stored() {
		return nil
	}
	file := ""
	if episodeID != 0 {
		if f, err := st.LocalFile(ctx, t.ID, episodeID); err == nil {
			file = f
		}
	} else if t.Type == model.TypeSeries {
		for _, se := range t.Seasons {
			for _, e := range se.Episodes {
				if f, err := st.LocalFile(ctx, t.ID, e.ID); err == nil && f != "" {
					file = f
					break
				}
			}
			if file != "" {
				break
			}
		}
	} else if f, err := st.LocalFile(ctx, t.ID, 0); err == nil {
		file = f
	}
	if file == "" || !videodl.ValidName(file) {
		return nil
	}
	dir := vd.Dir()
	if !videodl.HasThumbs(dir, file) {
		if err := videodl.MakeThumbs(ctx, dir, file); err != nil {
			return nil
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "thumbs", file))
	if err != nil {
		return nil
	}
	n := 0
	for _, e := range entries {
		if videodl.ValidThumb(e.Name()) {
			n++
		}
	}
	out := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, videodl.ThumbPath(dir, file, strconv.Itoa(i)+".jpg"))
	}
	return out
}

// storedSnapshot is a picture from the middle of the stored video of a title; "" when there is none.
func storedSnapshot(ctx context.Context, st *db.Store, vd *videodl.Controller, t model.Title) string {
	frames := storedFrames(ctx, st, vd, t, 0)
	if len(frames) == 0 {
		return ""
	}
	return frames[(len(frames)-1)/2]
}

// linkCheckEvery turns the setting (0 = never) into what the importer takes (0 = the default, negative = never).
func linkCheckEvery(d time.Duration) time.Duration {
	if d <= 0 {
		return -1
	}
	return d
}

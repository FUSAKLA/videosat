// Command katalog: serve | backup <file> | hash-pin <PIN> | reset-auth | version.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"katalog/internal/api"
	"katalog/internal/auth"
	"katalog/internal/config"
	"katalog/internal/db"
	"katalog/internal/importer"
	"katalog/internal/media"
	"katalog/internal/pages"
	"katalog/internal/playback"
	"katalog/internal/settings"
	"katalog/internal/videodl"
	"katalog/web"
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
			return errors.New("usage: katalog hash-pin <PIN>   (put the output into KATALOG_ADMIN_PIN)")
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
			fmt.Println("PIN and API token are again those of KATALOG_ADMIN_PIN and KATALOG_API_TOKEN and the login and the token are required again (restart the server)")
			return nil
		})
	case "backup":
		if len(args) != 1 {
			return errors.New("usage: katalog backup <file>")
		}
		return withStore(false, func(ctx context.Context, _ *config.Config, st *db.Store) error {
			if err := st.Backup(ctx, args[0]); err != nil {
				return fmt.Errorf("backup: %w", err)
			}
			fmt.Println("backup saved:", args[0])
			return nil
		})
	}
	return fmt.Errorf("unknown command %q (serve | backup | hash-pin | reset-auth | version)", cmd)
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
			Dir: cfg.ImportDir(), Wanted: st, Logger: log, TMDBKey: cfg.TMDBKey,
			Gate: tracker.Wait, Workers: cfg.ImportWorkers,
			TaskWorkers: importer.TaskWorkers{Images: cfg.TaskWorkersImages, Metadata: cfg.TaskWorkersMetadata, Links: cfg.TaskWorkersLinks, Prehraj: cfg.TaskWorkersPrehraj, Import: cfg.TaskWorkersImport}, PrehrajDelay: cfg.PrehrajDelay, DAFilmsDelay: cfg.DAFilmsDelay, Refresh: cfg.CatalogRefresh,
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
	srv.SetPlayback(tracker)

	// the settings that can change while the server runs
	apply := func(c *config.Config) {
		cur := vd.Settings()
		cur.MaxBytes, cur.Reserve, cur.Pause = c.VideoMaxBytes, c.VideoReserveBytes, c.VideoPause
		vd.Apply(cur)
		authz.Configure(c.LoginMaxFailures, c.LoginWindow, c.SessionTTL)
		tracker.SetEnabled(c.PauseOnPlay)
	}
	restart := func() {
		restartRequested.Store(true)
		go func() { time.Sleep(500 * time.Millisecond); cancel() }() // after the response has been sent
	}
	sm := settings.New(st, base, *cfg, apply, restart)
	srv.SetSettings(sm)
	srv.SetPages(pages.New(pages.Deps{
		Catalog: srv.Catalog(), Store: st, Media: mm, Auth: authz, Cfg: cfg, Reload: srv.Reload, Version: version, Log: log, Importer: imp, Videos: vd, Streamer: vd, Settings: sm, Playback: tracker,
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
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("catalog is running", "addr", cfg.Addr, "version", version, "data_dir", cfg.DataDir)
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

// videoSettings starts from the environment (the directory enables downloading, KATALOG_STREAM) and lets what was saved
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

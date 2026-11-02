// Command katalog: serve | backup <file> | version.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"katalog/internal/api"
	"katalog/internal/auth"
	"katalog/internal/config"
	"katalog/internal/db"
	"katalog/internal/importer"
	"katalog/internal/media"
	"katalog/internal/pages"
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
		return serve()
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
	return fmt.Errorf("unknown command %q (serve | backup | version)", cmd)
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

func serve() error {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := config.Load(os.Getenv, true)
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
	mm := media.New(cfg, st)
	if err := mm.CleanTmp(); err != nil {
		return fmt.Errorf("cleaning media/.tmp: %w", err)
	}
	authz := auth.New(cfg.AdminPIN, cfg.APIToken)
	srv := api.New(cfg, st, mm, authz, web.FS, version, log)
	var imp *importer.Service
	if cfg.ImportEnabled {
		imp, err = importer.New(importer.Options{
			Dir: cfg.ImportDir(), Wanted: st, Logger: log, AutoStart: cfg.ImportAutoStart, TMDBKey: cfg.TMDBKey,
			Sink: &importer.StoreSink{Store: st, Media: mm, Reload: srv.Reload},
		})
		if err != nil {
			return fmt.Errorf("importer: %w", err)
		}
		srv.SetImporter(imp)
	}
	srv.SetPages(pages.New(pages.Deps{
		Catalog: srv.Catalog(), Store: st, Media: mm, Auth: authz, Cfg: cfg, Reload: srv.Reload, Version: version, Log: log, Importer: imp,
	}))
	if err := srv.Reload(ctx); err != nil {
		return fmt.Errorf("loading the catalog: %w", err)
	}

	if imp != nil {
		imp.Start(ctx) // runs until the server stops; it only works on what was queued (or on start with KATALOG_IMPORT_AUTOSTART)
	}

	hs := &http.Server{
		Addr: cfg.Addr, Handler: srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("catalog is running", "addr", cfg.Addr, "version", version, "data_dir", cfg.DataDir)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return hs.Shutdown(sctx)
}

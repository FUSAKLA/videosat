// Package api obsahuje HTTP handlery, route table a middleware REST API.
package api

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"katalog/internal/auth"
	"katalog/internal/catalog"
	"katalog/internal/config"
	"katalog/internal/db"
	"katalog/internal/importer"
	"katalog/internal/media"
	"katalog/internal/playback"
	"katalog/internal/settings"
	"katalog/internal/web"
)

type Server struct {
	cfg     *config.Config
	store   *db.Store
	cat     *catalog.Catalog
	media   *media.Manager
	auth    *auth.Auth
	log     *slog.Logger
	version string
	ui      fs.FS

	pages    Mounter
	importer *importer.Service
	videos   Videos
	settings *settings.Manager
	playback *playback.Tracker

	reloadMu sync.Mutex
}

func New(cfg *config.Config, store *db.Store, m *media.Manager, a *auth.Auth, ui fs.FS, version string, log *slog.Logger) *Server {
	return &Server{cfg: cfg, store: store, cat: catalog.New(), media: m, auth: a, ui: ui, version: version, log: log}
}

// Reload rebuilds the in-memory snapshot from the database.
func (s *Server) Reload(ctx context.Context) error {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	titles, err := s.store.LoadAll(ctx)
	if err != nil {
		return err
	}
	theme, err := s.store.Theme(ctx)
	if err != nil {
		return err
	}
	paging, err := s.store.Paging(ctx)
	if err != nil {
		return err
	}
	bg, err := s.store.Background(ctx)
	if err != nil {
		return err
	}
	s.cat.Replace(catalog.Build(titles))
	s.cat.SetSettings(catalog.Settings{Theme: theme, Paging: paging, Background: bg})
	return nil
}

// Catalog returns the in-memory snapshot (shared with the server-side rendered pages).
func (s *Server) Catalog() *catalog.Catalog { return s.cat }

// Mounter registers additional routes (HTML pages) on the same mux.
type Mounter interface{ Mount(mux *http.ServeMux) }

// SetPages attaches the HTML pages for browsing the catalog and the administration.
func (s *Server) SetPages(m Mounter) { s.pages = m }

// Route is a route table item; handlers are registered from it and the match with openapi.yaml is checked.
type Route struct {
	Method  string
	Path    string
	Auth    bool
	Handler http.HandlerFunc
}

func (s *Server) Routes() []Route {
	const v = "/api/v1"
	return []Route{
		{"GET", "/healthz", false, s.healthz},
		{"GET", "/media/{file}", false, s.serveMedia},
		{"GET", "/video/{file}", false, s.serveVideo},
		{"GET", v + "/openapi.yaml", false, s.openapi},
		{"GET", v + "/titles", false, s.listTitles},
		{"GET", v + "/titles/{id}", false, s.getTitle},
		{"GET", v + "/titles/{id}/random-episode", false, s.randomEpisode},
		{"GET", v + "/suggest", false, s.suggest},
		{"GET", v + "/search-history", false, s.searchHistory},
		{"DELETE", v + "/search-history", false, s.clearSearchHistory},
		{"GET", v + "/filters", false, s.filters},
		{"GET", v + "/tags", false, s.listTags},
		{"GET", v + "/settings", false, s.getSettings},
		{"GET", v + "/wanted", true, s.listWanted},
		{"GET", v + "/importer/log", true, s.importerLog},
		{"GET", v + "/tmdb/search", true, s.tmdbSearch},
		{"GET", v + "/config", true, s.getConfig},

		{"POST", v + "/titles", true, s.createTitle},
		{"PATCH", v + "/titles/{id}", true, s.patchTitle},
		{"DELETE", v + "/titles/{id}", true, s.deleteTitle},
		{"POST", v + "/titles/{id}/download", true, s.startDownload},
		{"DELETE", v + "/titles/{id}/download", true, s.stopDownload},
		{"POST", v + "/titles/{id}/seasons", true, s.addSeason},
		{"PATCH", v + "/seasons/{id}", true, s.patchSeason},
		{"DELETE", v + "/seasons/{id}", true, s.deleteSeason},
		{"POST", v + "/seasons/{id}/episodes", true, s.addEpisodes},
		{"PATCH", v + "/episodes/{id}", true, s.patchEpisode},
		{"DELETE", v + "/episodes/{id}", true, s.deleteEpisode},
		{"PATCH", v + "/tags/{id}", true, s.renameTag},
		{"DELETE", v + "/tags/{id}", true, s.deleteTag},

		{"POST", v + "/auth/login", false, s.login},
		{"POST", v + "/auth/logout", true, s.logout},
		{"POST", v + "/wanted", true, s.saveWanted},
		{"PUT", v + "/wanted/{key}", true, s.saveWanted},
		{"DELETE", v + "/wanted/{key}", true, s.deleteWanted},
		{"POST", v + "/wanted/process", true, s.processWanted},
		{"GET", v + "/rescan", true, s.rescanStatus},
		{"POST", v + "/rescan", true, s.startRescan},
		{"PATCH", v + "/settings", true, s.patchSettings},
		{"PATCH", v + "/config", true, s.patchConfig},
		{"POST", v + "/config/reload", true, s.reloadConfig},
		{"POST", v + "/restart", true, s.restartServer},
		{"GET", v + "/admin/stats", true, s.stats},
		{"GET", v + "/admin/backup", true, s.backup},

		{"GET", v + "/media", true, s.listMedia},
		{"POST", v + "/media", true, s.uploadMedia},
		{"POST", v + "/media/import", true, s.importMedia},
		{"DELETE", v + "/media/{file}", true, s.deleteMedia},
	}
}

// Handler builds the whole HTTP handler including the static UI and middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.Routes() {
		h := http.Handler(rt.Handler)
		if rt.Auth {
			h = s.requireAuth(h)
		}
		mux.Handle(rt.Method+" "+rt.Path, h)
	}
	if s.pages != nil {
		s.pages.Mount(mux)
	}
	static := web.Static(http.FS(s.ui))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErrorf(w, http.StatusNotFound, "not_found", "Neznámá cesta API.")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		static.ServeHTTP(w, r)
	})
	return web.RequestLog(s.log, web.SecurityHeaders(mux))
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch s.auth.Check(r) {
		case auth.Token:
		case auth.Session:
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(auth.CSRFHeader) != "1" {
				writeErrorf(w, http.StatusUnauthorized, "unauthorized", "Chybí hlavička "+auth.CSRFHeader+": 1.")
				return
			}
		default:
			writeErrorf(w, http.StatusUnauthorized, "unauthorized", "Je nutné se přihlásit.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

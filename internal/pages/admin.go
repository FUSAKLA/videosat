package pages

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"videosat/internal/auth"
	"videosat/internal/db"
	"videosat/internal/media"
	"videosat/internal/model"
)

// NavItem is an item of the administration navigation.
type NavItem struct {
	Label, Href, Key string
	Badge            int    // a number on the tab (what waits for the owner), 0 = none
	BadgeTitle       string // what the number means
}

var adminNav = []NavItem{
	{Label: "Tituly", Href: "/admin/titles", Key: "titles"},
	{Label: "Fronta", Href: "/admin/importer", Key: "importer"}, {Label: "Přidat", Href: "/admin/importer/add", Key: "importer-add"}, {Label: "Export / import", Href: "/admin/data", Key: "data"}, {Label: "Nastavení", Href: "/admin/settings", Key: "settings"},
}

// adminBase is the common base of the administration pages.
type adminBase struct {
	Title  string
	Active string
	Nav    []NavItem
	CSRF   string
	Flash  string
	Error  string
	// Theme is the theme chosen in the settings; the administration follows the catalog
	Theme string
	// Background: the catalog has a background image, which the administration shows under a strong veil
	Background bool
}

func (p *Pages) base(r *http.Request, sid, title, active string) adminBase {
	nav := slices.Clone(adminNav)
	if n, hint := p.attention(); n > 0 {
		for i := range nav {
			if nav[i].Key == "importer" {
				nav[i].Badge, nav[i].BadgeTitle = n, hint
			}
		}
	}
	b := adminBase{Title: title, Active: active, Nav: nav, CSRF: p.Auth.CSRFToken(sid), Flash: r.URL.Query().Get("ok"), Error: r.URL.Query().Get("err"),
		Background: p.Catalog.Settings().Background != nil, Theme: p.Catalog.Settings().Theme}
	return b
}

// adminHandler requires a PIN login (cookie) and, for POST, a valid CSRF token.
type adminHandler func(w http.ResponseWriter, r *http.Request, sid string)

func (p *Pages) guard(h adminHandler) http.HandlerFunc { return p.guardLimit(0, h) }

// guardLimit is guard for a page that takes a larger upload than the images (the body may be up to maxBody bytes).
func (p *Pages) guardLimit(maxBody int64, h adminHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if p.Auth.Check(r) != auth.Session && p.Auth.Open() {
			// the login is switched off: a session is opened for the visitor so that the forms have their CSRF token
			id, err := p.Auth.StartSession()
			if err != nil {
				http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
				return
			}
			cookie := p.Auth.Cookie(id)
			http.SetCookie(w, auth.Secure(cookie, r))
			old := r.Cookies() // a stale session cookie must not hide the new one
			r.Header.Del("Cookie")
			for _, c := range old {
				if c.Name != auth.CookieName {
					r.AddCookie(c)
				}
			}
			r.AddCookie(cookie)
		}
		if p.Auth.Check(r) != auth.Session {
			if p.Auth.SetupNeeded() {
				http.Redirect(w, r, "/admin/setup", http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		sid := p.Auth.SessionOf(r)
		if r.Method == http.MethodPost {
			limit := max(p.Cfg.MaxUploadBytes(), maxBody) + formMemory
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			var err error
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
				err = r.ParseMultipartForm(formMemory)
			} else {
				err = r.ParseForm()
			}
			if err != nil {
				p.adminError(w, r, sid, http.StatusRequestEntityTooLarge, "Požadavek je příliš velký nebo neplatný.")
				return
			}
			if !p.Auth.ValidCSRF(sid, r.PostFormValue("_csrf")) {
				p.adminError(w, r, sid, http.StatusForbidden, "Neplatný bezpečnostní token. Načti stránku znovu.")
				return
			}
		}
		h(w, r, sid)
	}
}

type errorPage struct {
	adminBase
	Message string
}

func (p *Pages) adminError(w http.ResponseWriter, r *http.Request, sid string, status int, msg string) {
	p.render(w, status, "admin_error.html", errorPage{adminBase: p.base(r, sid, "Chyba", ""), Message: msg})
}

// serverError logs an internal error and shows a generic message.
func (p *Pages) serverError(w http.ResponseWriter, r *http.Request, sid string, err error) {
	p.Log.Error("admin", "path", r.URL.Path, "error", err)
	p.adminError(w, r, sid, http.StatusInternalServerError, "Interní chyba serveru.")
}

func (p *Pages) notFound(w http.ResponseWriter, r *http.Request, sid string) {
	p.adminError(w, r, sid, http.StatusNotFound, "Záznam neexistuje.")
}

// redirectOK redirects (Post/Redirect/Get) with a short confirmation.
func redirectOK(w http.ResponseWriter, r *http.Request, to, msg string) {
	sep := "?"
	frag := ""
	if i := strings.Index(to, "#"); i >= 0 {
		to, frag = to[:i], to[i:]
	}
	if strings.Contains(to, "?") {
		sep = "&"
	}
	if msg != "" {
		to += sep + "ok=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, to+frag, http.StatusSeeOther)
}

func (p *Pages) reloadOrFail(w http.ResponseWriter, r *http.Request, sid string) bool {
	if err := p.Reload(r.Context()); err != nil {
		p.serverError(w, r, sid, err)
		return false
	}
	return true
}

// fieldErrors converts a write error to field descriptions and a possible link to the duplicate.
func fieldErrors(err error) (fields map[string]string, dupHref, general string) {
	var fe model.FieldErrors
	var dup *db.DuplicateError
	var inv *media.InvalidError
	switch {
	case errors.As(err, &fe):
		return fe, "", ""
	case errors.As(err, &dup):
		return map[string]string{"url": "Tento odkaz už v katalogu je: " + dup.Existing.Name}, "/admin/titles/" + itoa(dup.Existing.TitleID), ""
	case errors.As(err, &inv):
		return nil, "", inv.Msg
	case errors.Is(err, media.ErrTooLarge), errors.Is(err, media.ErrUnsupported):
		return nil, "", err.Error()
	}
	return nil, "", ""
}

func (p *Pages) mountAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/titles", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /admin/setup", p.setupPage)
	mux.HandleFunc("POST /admin/setup", p.setupSubmit)
	mux.HandleFunc("GET /admin/login", p.loginPage)
	mux.HandleFunc("POST /admin/login", p.loginSubmit)
	mux.HandleFunc("POST /admin/logout", p.guard(p.logout))

	mux.HandleFunc("GET /admin/titles", p.guard(p.titlesList))
	mux.HandleFunc("GET /admin/titles/new", p.guard(p.titleNew))
	mux.HandleFunc("POST /admin/titles", p.guard(p.titleCreate))
	mux.HandleFunc("GET /admin/titles/{id}", p.guard(p.titleEdit))
	mux.HandleFunc("POST /admin/titles/{id}", p.guard(p.titleUpdate))
	mux.HandleFunc("GET /admin/titles/{id}/delete", p.guard(p.titleDeleteConfirm))
	mux.HandleFunc("POST /admin/titles/{id}/delete", p.guard(p.titleDelete))

	mux.HandleFunc("POST /admin/titles/{id}/seasons", p.guard(p.seasonAdd))
	mux.HandleFunc("POST /admin/seasons/{id}", p.guard(p.seasonUpdate))
	mux.HandleFunc("GET /admin/seasons/{id}/delete", p.guard(p.seasonDeleteConfirm))
	mux.HandleFunc("POST /admin/seasons/{id}/delete", p.guard(p.seasonDelete))
	mux.HandleFunc("POST /admin/seasons/{id}/episodes", p.guard(p.episodesBulk))
	mux.HandleFunc("POST /admin/seasons/{id}/episodes/save", p.guard(p.episodesSave))
	mux.HandleFunc("POST /admin/episodes/{id}", p.guard(p.episodeUpdate))
	mux.HandleFunc("GET /admin/episodes/{id}/delete", p.guard(p.episodeDeleteConfirm))
	mux.HandleFunc("POST /admin/episodes/{id}/delete", p.guard(p.episodeDelete))

	mux.HandleFunc("POST /admin/collections/add", p.guard(p.collectionAdd))
	mux.HandleFunc("POST /admin/collections/remove", p.guard(p.collectionRemove))
	mux.HandleFunc("GET /admin/rename", p.guard(p.renamePage))
	mux.HandleFunc("POST /admin/rename", p.guard(p.renameDo))
	mux.HandleFunc("POST /admin/bulk", p.guard(p.bulkPage))
	mux.HandleFunc("POST /admin/titles/delete", p.guard(p.titlesDelete))
	mux.HandleFunc("GET /admin/certificate.crt", p.guard(p.certificate))
	mux.HandleFunc("POST /admin/settings/https", p.guard(p.settingsHTTPS))
	mux.HandleFunc("GET /admin/titles/{id}/reset-progress", p.guard(p.titleResetConfirm))
	mux.HandleFunc("POST /admin/titles/{id}/reset-progress", p.guard(p.titleReset))
	mux.HandleFunc("POST /admin/titles/{id}/undo-reimport", p.guard(p.titleUndoReimport))
	mux.HandleFunc("POST /admin/titles/reset-progress", p.guard(p.titlesReset))
	mux.HandleFunc("POST /admin/titles/seen", p.guard(p.titlesSeen))
	mux.HandleFunc("POST /admin/tags/add", p.guard(p.tagAdd))
	mux.HandleFunc("POST /admin/tags/remove", p.guard(p.tagRemove))

	p.mountExchange(mux)

	mux.HandleFunc("GET /admin/media", p.guard(p.mediaList))
	mux.HandleFunc("POST /admin/media", p.guard(p.mediaUpload))
	mux.HandleFunc("GET /admin/media/{file}/delete", p.guard(p.mediaDeleteConfirm))
	mux.HandleFunc("POST /admin/media/{file}/delete", p.guard(p.mediaDelete))
	mux.HandleFunc("POST /admin/background", p.guard(p.backgroundSet))

	mux.HandleFunc("GET /admin/importer", p.guard(p.importerPage))
	mux.HandleFunc("GET /admin/importer/add", p.guard(p.importerAddPage))
	mux.HandleFunc("GET /admin/importer/state.json", p.guard(p.importerState))
	mux.HandleFunc("GET /admin/importer/log.json", p.guard(p.importerLogJSON))
	mux.HandleFunc("POST /admin/importer/save", p.guard(p.importerSave))
	mux.HandleFunc("POST /admin/importer/quick", p.guard(p.importerQuick))
	mux.HandleFunc("POST /admin/importer/rescan", p.guard(p.importerRescan))
	mux.HandleFunc("GET /admin/importer/delete", p.guard(p.importerDeleteConfirm))
	mux.HandleFunc("POST /admin/importer/delete", p.guard(p.importerDelete))
	mux.HandleFunc("POST /admin/importer/tasks/pause", p.guard(p.importerTasksPause))
	mux.HandleFunc("POST /admin/importer/tasks/retry", p.guard(p.importerTasksRetry))
	mux.HandleFunc("POST /admin/importer/tasks/dismiss", p.guard(p.importerTasksDismiss))
	mux.HandleFunc("POST /admin/importer/tasks/accept", p.guard(p.importerTasksAccept))
	mux.HandleFunc("POST /admin/importer/tasks/discard", p.guard(p.importerTasksDiscard))
	mux.HandleFunc("POST /admin/importer/tasks/pick", p.guard(p.importerTasksPick))
	mux.HandleFunc("POST /admin/importer/tasks/drop-kept", p.guard(p.importerTasksDropKept))
	mux.HandleFunc("POST /admin/importer/tasks/top", p.guard(p.importerTasksTop))
	mux.HandleFunc("POST /admin/importer/yaml", p.guard(p.importerImportYAML))
	mux.HandleFunc("GET /admin/importer/export.yaml", p.guard(p.importerExportYAML))
	mux.HandleFunc("GET /admin/downloads", p.guard(p.downloadsPage))
	mux.HandleFunc("POST /admin/downloads/start", p.guard(p.downloadsStart))
	mux.HandleFunc("POST /admin/downloads/stop", p.guard(p.downloadsStop))
	mux.HandleFunc("GET /admin/downloads/delete", p.guard(p.downloadsDeleteConfirm))
	mux.HandleFunc("POST /admin/downloads/delete", p.guard(p.downloadsDelete))
	mux.HandleFunc("GET /admin/settings", p.guard(p.settingsPage))
	mux.HandleFunc("GET /admin/settings/check", p.guard(p.settingsCheck))
	mux.HandleFunc("GET /admin/settings/{section}", p.guard(p.settingsPage))
	mux.HandleFunc("POST /admin/settings", p.guard(p.settingsSave))
	mux.HandleFunc("POST /admin/settings/video", p.guard(p.settingsVideo))
	mux.HandleFunc("POST /admin/settings/server", p.guard(p.settingsServer))
	mux.HandleFunc("POST /admin/settings/reload", p.guard(p.settingsReload))
	mux.HandleFunc("POST /admin/settings/restart", p.guard(p.settingsRestart))
	mux.HandleFunc("POST /admin/settings/tmdb", p.guard(p.settingsTMDB))
	mux.HandleFunc("POST /admin/settings/firecrawl", p.guard(p.settingsFirecrawl))
	mux.HandleFunc("POST /admin/settings/pin", p.guard(p.settingsPIN))
	mux.HandleFunc("POST /admin/settings/open", p.guard(p.settingsOpen))
	mux.HandleFunc("POST /admin/settings/api-open", p.guard(p.settingsAPIOpen))
	mux.HandleFunc("GET /admin/settings/token", p.guard(p.settingsTokenConfirm))
	mux.HandleFunc("POST /admin/settings/token", p.guard(p.settingsToken))
}

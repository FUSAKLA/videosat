// Package pages renders HTML pages on the server: browsing the catalog and the administration (no client-side JS).
package pages

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"videosat/internal/auth"
	"videosat/internal/catalog"
	"videosat/internal/config"
	"videosat/internal/db"
	"videosat/internal/importer"
	"videosat/internal/media"
	"videosat/internal/playback"
	"videosat/internal/settings"
	"videosat/internal/videodl"
)

//go:embed templates/*.html
var templateFS embed.FS

// Tunable values of the catalog UI (formerly web/js/config.js). They must match the cols-N / rows-N classes in catalog.css.
const (
	GridRows         = 3 // tile rows (classes rows-1…rows-6)
	PickerCols       = 4 // columns in the tag and language picker
	PickerRows       = 6
	PickerPerPage    = PickerCols * PickerRows
	ListRows         = 9 // rows in the "list" view of the catalog
	EpisodeColsLess  = 2 // the episode tiles of a series are this many columns fewer than the tiles of the catalog (bigger, 16:9)
	EpisodeRows      = 2 // episode tiles have a 16:9 ratio (class wide), so two rows fit
	EpisodeListRows  = 6 // episode rows in the "list" view
	SeasonsPerRow    = 4
	DetailImagePlays = true // the image in the detail is also a play link
	maxQueryLen      = 100
	formMemory       = 1 << 20
)

type Deps struct {
	Catalog *catalog.Catalog
	Store   *db.Store
	Media   *media.Manager
	Auth    *auth.Auth
	Cfg     *config.Config
	Reload  func(context.Context) error
	Version string
	Log     *slog.Logger
	// CertFile is the self-signed certificate of the server (empty without one): the administration offers it for download, so a device can trust it.
	CertFile string
	// HTTPS tells that the server speaks https now (turning it on needs a restart, a new certificate does not).
	HTTPS bool
	// Importer fills the catalog from the wanted list (nil: the feature is off).
	Importer *importer.Service
	// Videos stores videos locally (nil: the feature is off).
	Videos Videos
	// Settings is the configuration edited in the administration (nil: not available, as in some tests).
	Settings *settings.Manager
	// Playback is told that a video is playing, so that the importer and the downloader wait (nil: nobody is told).
	Playback *playback.Tracker
	// Streamer finds the video of a recording on its site so that the player can stream it (nil: streaming is off).
	Streamer Streamer
}

// Streamer resolves the address of the video on the page of a recording.
type Streamer interface {
	Supports(page string) bool
	Source(ctx context.Context, page string) (string, error)
}

// Videos is the local video storage the pages control.
type Videos interface {
	Remove(files []string) error
	Wake()
	// Stored: a directory for the videos is set and exists, so the stored videos play. Downloading: the downloader runs.
	Stored() bool
	Downloading() bool
	// Dir is the directory of the stored videos.
	Dir() string
	// Settings and Apply read and change what the administration switches while the server runs.
	Settings() videodl.Settings
	Apply(videodl.Settings)
	// Speed is the download speed in bytes per second (0 when not known yet).
	Speed() int64
}

type Pages struct {
	Deps
	tmpl map[string]*template.Template
	// imports holds the files of the catalog import between the upload and the confirmation.
	imports exchangeStore
	// setupMu serializes the first-visit setup of the PIN (see claimSetup).
	setupMu sync.Mutex
}

// videosStored reports whether stored videos can be played; videosOn whether the downloading is on (the administration offers it).
func (p *Pages) videosStored() bool { return p.Videos != nil && p.Videos.Stored() }
func (p *Pages) videosOn() bool     { return p.Videos != nil && p.Videos.Downloading() }

func New(d Deps) *Pages {
	p := &Pages{Deps: d, tmpl: map[string]*template.Template{}}
	entries, err := templateFS.ReadDir("templates")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, "_base.html") {
			continue
		}
		base := "templates/site_base.html"
		if strings.HasPrefix(name, "admin_") {
			base = "templates/admin_base.html"
		}
		t, err := template.New(name).Funcs(funcs).ParseFS(templateFS, base, "templates/"+name)
		if err != nil {
			panic(err) // a template error is a programming error, a test will reveal it
		}
		p.tmpl[name] = t
	}
	return p
}

var funcs = template.FuncMap{
	"seasonsLabel":  seasonsLabel,
	"episodesLabel": episodesLabel,
	"typeLabel":     typeLabel,
	"langName":      langName,
	"intStr":        intStr,
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
	"deref": func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	},
}

// Mount registruje cesty katalogu a administrace.
func (p *Pages) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", p.catalogPage)
	mux.HandleFunc("GET /title.html", p.titlePage)
	mux.HandleFunc("GET /pick.html", p.pickPage)
	mux.HandleFunc("GET /play", p.playPage)
	mux.HandleFunc("GET /watch", p.watchPage)
	mux.HandleFunc("POST /position", p.positionPage)
	mux.HandleFunc("POST /pin", p.pinPage)
	mux.HandleFunc("POST /reset-progress", p.resetProgressPage)
	mux.HandleFunc("POST /seen", p.seenPage)
	mux.HandleFunc("GET /bg.css", p.backgroundCSS)
	p.mountAdmin(mux)
}

// render renders a page into a buffer (a template error does not send half a page).
func (p *Pages) render(w http.ResponseWriter, status int, page string, data any) {
	t, ok := p.tmpl[page]
	if !ok {
		p.Log.Error("unknown template", "page", page)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base", data); err != nil {
		p.Log.Error("template", "page", page, "error", err)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// backgroundCSS passes the background URL as a CSS variable (CSP forbids inline styles).
func (p *Pages) backgroundCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if bg := p.Catalog.Settings().Background; bg != nil && media.ValidName(*bg) {
		_, _ = w.Write([]byte(`body.has-bg { --bg-image: url("/media/` + *bg + `"); }` + "\n"))
	}
}

// Btn is a button of the catalog UI (a link, a dimmed one or a hidden placeholder).
type Btn struct {
	Label    string
	Title    string // label for screen readers and hints (for icon buttons)
	Href     string
	Class    string
	Icon     string // name of an inline icon shown before the label (grid, list)
	On       bool
	Disabled bool
	Hidden   bool
}

// Pager is the paging; a disabled button stays in place. Off = scroll mode, the paging is not shown.
type Pager struct {
	Page, Pages int
	Prev, Next  Btn
	Off         bool
}

const maxScrollItems = 1000

// perPage returns the number of items per page; in scroll mode everything is on one page.
func (c common) perPage(base int) int {
	if c.Paging == "scroll" {
		return maxScrollItems
	}
	return base
}

func (c common) scroll() bool { return c.Paging == "scroll" }

// withOff turns the paging display off in scroll mode.
func (pg Pager) withOff(off bool) Pager {
	pg.Off = off
	return pg
}

func newPager(page, pages int, href func(page int) string) Pager {
	return Pager{
		Page: page, Pages: pages,
		Prev: Btn{Label: "◀ Předchozí", Href: href(page - 1), Disabled: page <= 1},
		Next: Btn{Label: "Další ▶", Href: href(page + 1), Disabled: page >= pages},
	}
}

// paginate returns the clamped page and the item range.
func paginate(total, perPage, page int) (cur, pages, from, to int) {
	pages = max(1, (total+perPage-1)/perPage)
	cur = min(max(1, page), pages)
	from = (cur - 1) * perPage
	to = min(total, from+perPage)
	return
}

// common is the base of all catalog pages.
type common struct {
	Title      string
	Theme      string
	Paging     string // pages | scroll
	TileCols   int    // tiles in a row of the catalog
	UIScale    int    // size of the text and the controls in percent (100 = normal)
	CollApart  bool   // the titles of a collection are listed on their own as well
	Background bool
	Scripts    []string // small scripts of the page (progressive enhancement)
	// AdminBadge is how many things wait for the owner (to check or failed), shown on the icon of the administration; 0 = nothing.
	AdminBadge      int
	AdminBadgeTitle string
}

// episodeCols is how many episode tiles a row has: two fewer than the catalog (at least three).
// importer is the importer when it is switched on (nil otherwise: the pages then behave as without it).
func (p *Pages) importer() *importer.Service {
	if p.Importer == nil || !p.Importer.Enabled() {
		return nil
	}
	return p.Importer
}

func (c common) episodeCols() int { return max(c.TileCols-EpisodeColsLess, 3) }

func (c *common) addScript(src string) {
	for _, s := range c.Scripts {
		if s == src {
			return
		}
	}
	c.Scripts = append(c.Scripts, src)
}

func (p *Pages) common(title string) common {
	s := p.Catalog.Settings()
	c := common{Title: title, Theme: s.Theme, Paging: s.Paging, TileCols: max(s.TileCols, 1), UIScale: s.UIScale, CollApart: s.CollApart, Background: s.Background != nil}
	c.AdminBadge, c.AdminBadgeTitle = p.attention()
	return c
}

// attention is the number of things that wait for the owner in the queue (to check and failed) and what it says as a hint; 0 without the importer.
func (p *Pages) attention() (int, string) {
	imp := p.importer()
	if imp == nil {
		return 0, ""
	}
	review, failed := imp.Attention()
	if review+failed == 0 {
		return 0, ""
	}
	return review + failed, fmt.Sprintf("ke kontrole: %d, selhalo: %d", review, failed)
}

func encodeQuery(v url.Values) string { return v.Encode() }

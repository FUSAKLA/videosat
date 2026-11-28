package pages

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"videosat/internal/auth"
	"videosat/internal/config"
	"videosat/internal/db"
	"videosat/internal/media"
	"videosat/internal/model"
	"videosat/internal/settings"
	"videosat/internal/tlsutil"
	"videosat/internal/videodl"
)

// ---- tags ----

// ---- media ----

type mediaView struct {
	db.MediaInfo
	URL    string
	Size   string
	IsBG   bool
	Unused bool
}

// backgrounds lists the uploaded backgrounds (title posters and previews belong to their titles); bg tells whether one is in use.
func (p *Pages) backgrounds(r *http.Request) (items []mediaView, bg bool, err error) {
	all, err := p.Store.ListMedia(r.Context())
	if err != nil {
		return nil, false, err
	}
	cur := p.Catalog.Settings().Background
	for _, m := range all {
		if m.Kind != model.KindBackground {
			continue
		}
		v := mediaView{MediaInfo: m, URL: "/media/" + m.File, Size: kb(m.Bytes), Unused: len(m.UsedBy) == 0}
		v.IsBG = cur != nil && *cur == m.File
		bg = bg || v.IsBG
		items = append(items, v)
	}
	return items, bg, nil
}

// mediaList is the old address of the background settings, now a part of the settings page.
func (p *Pages) mediaList(w http.ResponseWriter, r *http.Request, sid string) {
	http.Redirect(w, r, "/admin/settings/vzhled", http.StatusSeeOther)
}

func (p *Pages) mediaUpload(w http.ResponseWriter, r *http.Request, sid string) {
	file, _, err := r.FormFile("file")
	if err != nil {
		redirectErr(w, r, "/admin/settings/vzhled", "Vyber soubor k nahrání.")
		return
	}
	defer file.Close()
	kind := r.PostFormValue("kind")
	mf, err := p.Media.Save(r.Context(), file, kind)
	if err != nil {
		fe, _, gen := fieldErrors(err)
		msg := firstNonEmpty(gen, media.Reason(err))
		if len(fe) == 0 && gen == "" && !errors.As(err, new(model.FieldErrors)) {
			p.serverError(w, r, sid, err)
			return
		}
		redirectErr(w, r, "/admin/settings/vzhled", msg)
		return
	}
	if kind == model.KindBackground {
		// an uploaded background is meant to be used, so it is switched on right away
		p.writeResult(w, r, sid, p.Store.SetBackground(r.Context(), &mf.File), "/admin/settings/vzhled", "Nahráno a nastaveno jako pozadí katalogu")
		return
	}
	redirectOK(w, r, "/admin/settings/vzhled", "Nahráno")
}

func (p *Pages) mediaDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	file := r.PathValue("file")
	if !media.ValidName(file) {
		p.notFound(w, r, sid)
		return
	}
	p.confirm(w, r, sid, "Opravdu smazat soubor "+file+"?", "/admin/media/"+file+"/delete", "/admin/settings/vzhled")
}

func (p *Pages) mediaDelete(w http.ResponseWriter, r *http.Request, sid string) {
	err := p.Media.Delete(r.Context(), r.PathValue("file"))
	var use *db.InUseError
	if errors.As(err, &use) {
		redirectErr(w, r, "/admin/settings/vzhled", "Soubor se používá, nelze smazat.")
		return
	}
	p.writeResult(w, r, sid, err, "/admin/settings/vzhled", "Smazáno")
}

// backgroundSet sets the background (file) or removes it (empty file).
func (p *Pages) backgroundSet(w http.ResponseWriter, r *http.Request, sid string) {
	file := strings.TrimSpace(r.PostFormValue("file"))
	var f *string
	if file != "" {
		f = &file
	}
	p.writeResult(w, r, sid, p.Store.SetBackground(r.Context(), f), "/admin/settings/vzhled", "Pozadí uloženo")
}

// ---- settings ----

// settingsTab is one page of the settings.
type settingsTab struct{ Label, Href, Key string }

type settingsPageData struct {
	adminBase
	Section   string // the page shown: prehled, server, vzhled, videa, tmdb or pristup
	Tabs      []settingsTab
	Stats     db.Stats
	Version   string
	Theme     string
	Paging    string
	TileCols  int
	UIScale   int
	UIScales  []int
	CollApart bool
	Free      string
	Media     string
	// the backgrounds: the tiles, whether one is in use and the limits of the upload
	Items      []mediaView
	Background bool
	Limits     map[string]string
	// local videos
	Video videoSettingsView
	// PIN and token
	PINMin int
	// the application settings by group, those waiting for a restart or reload, whether the server can restart itself
	Groups     []settingsGroup
	Pending    []settings.Item
	CanRestart bool
	// the administration needs no login
	AdminOpen bool
	// the API needs no token
	APIOpen bool
	// TMDB: shown when the importer runs; TMDBHint is the end of the saved key (never the whole key)
	TMDB     bool
	TMDBHint string
	HTTPS    httpsView
	// Firecrawl: the end of the saved key (never the whole key)
	FirecrawlHint string
}

type settingsGroup struct {
	Name  string
	Items []settings.Item
}

type videoSettingsView struct {
	Dir              string // the directory in the form
	Download, Stream bool
	Stored           bool // the directory exists: the stored videos play
	Used, Cap, Free  string
}

func (p *Pages) settingsPage(w http.ResponseWriter, r *http.Request, sid string) {
	section := r.PathValue("section")
	if section == "pozadi" { // the background is a part of the appearance now
		http.Redirect(w, r, "/admin/settings/vzhled", http.StatusMovedPermanently)
		return
	}
	if section == "" {
		section = "prehled"
	}
	st, err := p.Store.Stats(r.Context(), p.Cfg.DataDir)
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	items, bg, err := p.backgrounds(r)
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	var vs videoSettingsView
	if p.Videos != nil {
		cur := p.Videos.Settings()
		vs = videoSettingsView{Dir: cur.Dir, Download: cur.Download, Stream: cur.Stream, Stored: p.Videos.Stored()}
		if vs.Stored {
			used, err := p.Store.LocalBytes(r.Context())
			if err != nil {
				p.serverError(w, r, sid, err)
				return
			}
			vs.Used = kb(used)
			if cur.MaxBytes > 0 {
				vs.Cap = kb(cur.MaxBytes)
			}
			if free, err := videodl.FreeBytes(cur.Dir); err == nil {
				vs.Free = kb(free)
			}
		}
	}
	var groups []settingsGroup
	var pending []settings.Item
	if p.Settings != nil {
		items, err := p.Settings.List(r.Context())
		if err != nil {
			p.serverError(w, r, sid, err)
			return
		}
		for _, it := range items {
			if n := len(groups); n == 0 || groups[n-1].Name != it.Group {
				groups = append(groups, settingsGroup{Name: it.Group})
			}
			groups[len(groups)-1].Items = append(groups[len(groups)-1].Items, it)
			if it.Pending {
				pending = append(pending, it)
			}
		}
	}
	var tmdbHint, fcHint string
	if p.importer() != nil {
		if k, ok, err := p.Store.Setting(r.Context(), db.SettingTMDBKey); err != nil {
			p.serverError(w, r, sid, err)
			return
		} else if ok {
			if k != "" { // a saved empty key means "removed": the environment does not apply
				tmdbHint = keyHint(k)
			}
		} else if p.Cfg.TMDBKey != "" {
			tmdbHint = keyHint(p.Cfg.TMDBKey)
		}
		if k, ok, err := p.Store.Setting(r.Context(), db.SettingFirecrawlKey); err != nil {
			p.serverError(w, r, sid, err)
			return
		} else if ok && k != "" {
			fcHint = keyHint(k)
		}
	}
	tabs := []settingsTab{{"Přehled", "/admin/settings", "prehled"}}
	if len(groups) > 0 {
		tabs = append(tabs, settingsTab{"Server a limity", "/admin/settings/server", "server"})
	}
	tabs = append(tabs, settingsTab{"Vzhled a pozadí", "/admin/settings/vzhled", "vzhled"}, settingsTab{"Videa", "/admin/settings/videa", "videa"})
	if p.importer() != nil {
		tabs = append(tabs, settingsTab{"Klíče (TMDB, Firecrawl)", "/admin/settings/tmdb", "tmdb"})
	}
	tabs = append(tabs, settingsTab{"HTTPS", "/admin/settings/https", "https"}, settingsTab{"Přístup", "/admin/settings/pristup", "pristup"})
	known := false
	for _, t := range tabs {
		known = known || t.Key == section
	}
	if !known {
		http.NotFound(w, r)
		return
	}
	p.render(w, http.StatusOK, "admin_settings.html", settingsPageData{Section: section, Tabs: tabs, Video: vs, PINMin: auth.MinPINLen, Groups: groups, Pending: pending, AdminOpen: p.Auth.Open(), APIOpen: p.Auth.APIOpen(), CanRestart: p.Settings != nil && p.Settings.CanRestart(), TMDB: p.importer() != nil, TMDBHint: tmdbHint, FirecrawlHint: fcHint, HTTPS: p.httpsView(r),
		Items: items, Background: bg, Limits: p.limitHints(),
		adminBase: p.base(r, sid, "Nastavení", "settings"), Stats: st, Version: p.Version,
		Theme: p.Catalog.Settings().Theme, Paging: p.Catalog.Settings().Paging, TileCols: p.Catalog.Settings().TileCols, UIScale: p.Catalog.Settings().UIScale, UIScales: db.UIScales, CollApart: p.Catalog.Settings().CollApart, Free: kb(st.DiskFree), Media: kb(st.MediaBytes),
	})
}

// dirProblem says in Czech why the directory for the videos is refused.
func dirProblem(err error) string {
	switch {
	case errors.Is(err, videodl.ErrDirNotAbsolute):
		return "cesta musí být úplná (začínat lomítkem)"
	case errors.Is(err, videodl.ErrDirMissing):
		return "složka neexistuje (je připojený disk?)"
	case errors.Is(err, videodl.ErrDirNotWritable):
		return "do složky nejde zapisovat"
	}
	return err.Error()
}

// settingsVideo saves where the videos are stored and whether they are downloaded and streamed; it takes effect at once.
func (p *Pages) settingsVideo(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/videa"
	if p.Videos == nil {
		redirectErr(w, r, back, "Ukládání videí není k dispozici.")
		return
	}
	s := p.Videos.Settings() // keeps the limits of the downloader, the form changes only these three
	s.Dir, s.Download, s.Stream = strings.TrimSpace(r.PostFormValue("video_dir")), r.PostFormValue("video_download") == "1", r.PostFormValue("stream") == "1"
	if s.Dir != "" {
		s.Dir = filepath.Clean(s.Dir)
		if err := videodl.CheckDir(s.Dir); err != nil {
			redirectErr(w, r, back, "Složka „"+s.Dir+"“: "+dirProblem(err)+".")
			return
		}
	} else if s.Download {
		redirectErr(w, r, back, "Pro ukládání videí zadej složku na disku.")
		return
	}
	ctx := r.Context()
	b := map[bool]string{false: "0", true: "1"}
	for k, v := range map[string]string{db.SettingVideoDir: s.Dir, db.SettingVideoDownload: b[s.Download], db.SettingStream: b[s.Stream]} {
		if err := p.Store.SetSetting(ctx, k, v); err != nil {
			p.serverError(w, r, sid, err)
			return
		}
	}
	p.Videos.Apply(s)
	redirectOK(w, r, back, "Nastavení videí uloženo")
}

// keyHint shows only the end of a key, enough to recognise it.
func keyHint(k string) string {
	if len(k) <= 8 {
		return "••••"
	}
	return "••••" + k[len(k)-4:]
}

// settingsTMDB saves the TMDB key (empty or "remove" switches the lookups off); it takes effect at once.
func (p *Pages) settingsTMDB(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/tmdb"
	if p.importer() == nil {
		redirectErr(w, r, back, "Importér je vypnutý (VIDEOSAT_IMPORT).")
		return
	}
	key := strings.TrimSpace(r.PostFormValue("tmdb_key"))
	remove := r.PostFormValue("remove") == "1"
	if key == "" && !remove {
		redirectErr(w, r, back, "Zadej klíč, nebo zaškrtni odebrání.")
		return
	}
	if remove {
		key = ""
	}
	if len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
		redirectErr(w, r, back, "Klíč je neplatný (bez mezer, nejvýš 512 znaků).")
		return
	}
	if err := p.Store.SetSetting(r.Context(), db.SettingTMDBKey, key); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.importer().SetTMDBKey(key)
	if key == "" {
		redirectOK(w, r, back, "Klíč k TMDB odebrán")
		return
	}
	redirectOK(w, r, back, "Klíč k TMDB uložen")
}

// settingsFirecrawl saves the key of Firecrawl (empty or "remove" switches the web search for titles prehraj.to does not know off); it
// takes effect at once.
func (p *Pages) settingsFirecrawl(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/tmdb"
	if p.importer() == nil {
		redirectErr(w, r, back, "Importér je vypnutý (VIDEOSAT_IMPORT).")
		return
	}
	key := strings.TrimSpace(r.PostFormValue("firecrawl_key"))
	remove := r.PostFormValue("remove") == "1"
	if key == "" && !remove {
		redirectErr(w, r, back, "Zadej klíč, nebo zaškrtni odebrání.")
		return
	}
	if remove {
		key = ""
	}
	if len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
		redirectErr(w, r, back, "Klíč je neplatný (bez mezer, nejvýš 512 znaků).")
		return
	}
	if err := p.Store.SetSetting(r.Context(), db.SettingFirecrawlKey, key); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.importer().SetFirecrawlKey(key)
	if key == "" {
		redirectOK(w, r, back, "Klíč k Firecrawl odebrán")
		return
	}
	redirectOK(w, r, back, "Klíč k Firecrawl uložen")
}

// settingsCheck tells whether a value of an application setting is acceptable, so the form can say it while typing.
func (p *Pages) settingsCheck(w http.ResponseWriter, r *http.Request, sid string) {
	out := map[string]string{}
	if p.Settings != nil {
		if err := p.Settings.Check(r.URL.Query().Get("key"), r.URL.Query().Get("value")); err != nil {
			out["error"] = err.Error()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// settingsServer saves the application settings and puts the hot ones into use; "restart" also restarts the server.
func (p *Pages) settingsServer(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/server"
	if p.Settings == nil {
		redirectErr(w, r, back, "Nastavení není k dispozici.")
		return
	}
	values := map[string]string{}
	for _, f := range config.Fields() {
		if f.Kind == "bool" { // an unchecked box is not sent
			values[f.Key] = map[bool]string{false: "false", true: "true"}[r.PostFormValue(f.Key) == "1"]
		} else if _, sent := r.PostForm[f.Key]; sent {
			values[f.Key] = strings.TrimSpace(r.PostFormValue(f.Key))
		}
	}
	if err := p.Settings.Save(r.Context(), values); err != nil {
		var e settings.Errors
		if errors.As(err, &e) {
			redirectErr(w, r, back, "Neplatné hodnoty: "+e.Error()+".")
			return
		}
		p.serverError(w, r, sid, err)
		return
	}
	switch r.PostFormValue("action") {
	case "restart":
		p.restartPage(w, r, sid)
	default: // save: what can be applied without a restart is applied now, the rest waits for it
		if err := p.Settings.Reload(r.Context()); err != nil {
			p.serverError(w, r, sid, err)
			return
		}
		if pending, err := p.Settings.Pending(r.Context()); err == nil && len(pending) > 0 {
			redirectOK(w, r, back, "Uloženo, část nastavení se projeví po restartu")
			return
		}
		redirectOK(w, r, back, "Uloženo")
	}
}

// settingsReload reads the saved settings again and applies the hot ones.
func (p *Pages) settingsReload(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/server"
	if p.Settings == nil {
		redirectErr(w, r, back, "Nastavení není k dispozici.")
		return
	}
	if err := p.Settings.Reload(r.Context()); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	redirectOK(w, r, back, "Nastavení načteno znovu")
}

// settingsRestart restarts the server.
func (p *Pages) settingsRestart(w http.ResponseWriter, r *http.Request, sid string) {
	if p.Settings == nil || !p.Settings.CanRestart() {
		redirectErr(w, r, "/admin/settings/server", "Server se nemůže sám restartovat.")
		return
	}
	p.restartPage(w, r, sid)
}

// restartPage answers first and lets the server restart a moment later; the page waits until it is back.
func (p *Pages) restartPage(w http.ResponseWriter, r *http.Request, sid string) {
	if !p.Settings.CanRestart() {
		redirectErr(w, r, "/admin/settings/server", "Uloženo, ale server se nemůže sám restartovat; restartuj ho ručně.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, http.StatusOK, "admin_restart.html", struct{ adminBase }{p.base(r, sid, "Restart", "settings")})
	p.Settings.Restart()
}

// settingsOpen switches the login of the administration off or on. Switching it off asks for the PIN (when there is one).
func (p *Pages) settingsOpen(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/pristup"
	open := r.PostFormValue("open") == "1"
	if open && !p.Auth.SetupNeeded() {
		switch err := p.Auth.VerifyPIN(auth.ClientIP(r), r.PostFormValue("current")); {
		case errors.Is(err, auth.ErrRateLimited):
			redirectErr(w, r, back, "Příliš mnoho pokusů, zkus to později.")
			return
		case err != nil:
			redirectErr(w, r, back, "Nesprávný aktuální PIN.")
			return
		}
	}
	if err := p.Store.SetSetting(r.Context(), db.SettingAdminOpen, map[bool]string{false: "0", true: "1"}[open]); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.Auth.SetOpen(open)
	if open {
		redirectOK(w, r, back, "Administrace je bez přihlášení")
		return
	}
	redirectOK(w, r, back, "Přihlášení je zase vyžadováno")
}

// settingsAPIOpen switches the token of the API off or on. Switching it off asks for the PIN (when there is one).
func (p *Pages) settingsAPIOpen(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/pristup"
	open := r.PostFormValue("open") == "1"
	if open && !p.Auth.SetupNeeded() {
		switch err := p.Auth.VerifyPIN(auth.ClientIP(r), r.PostFormValue("current")); {
		case errors.Is(err, auth.ErrRateLimited):
			redirectErr(w, r, back, "Příliš mnoho pokusů, zkus to později.")
			return
		case err != nil:
			redirectErr(w, r, back, "Nesprávný aktuální PIN.")
			return
		}
	}
	if err := p.Store.SetSetting(r.Context(), db.SettingAPIOpen, map[bool]string{false: "0", true: "1"}[open]); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.Auth.SetAPIOpen(open)
	if open {
		redirectOK(w, r, back, "API je bez tokenu")
		return
	}
	redirectOK(w, r, back, "API zase vyžaduje token")
}

// settingsPIN changes the PIN of the administration; the other sessions are logged out.
func (p *Pages) settingsPIN(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/pristup"
	switch err := p.Auth.VerifyPIN(auth.ClientIP(r), r.PostFormValue("current")); {
	case errors.Is(err, auth.ErrRateLimited):
		redirectErr(w, r, back, "Příliš mnoho pokusů, zkus to později.")
		return
	case err != nil:
		redirectErr(w, r, back, "Nesprávný aktuální PIN.")
		return
	}
	pin := r.PostFormValue("new")
	if pin != r.PostFormValue("again") {
		redirectErr(w, r, back, "Nový PIN a jeho zopakování se liší.")
		return
	}
	h, err := auth.HashPIN(pin)
	if errors.Is(err, auth.ErrWeakPIN) {
		redirectErr(w, r, back, err.Error()+".")
		return
	} else if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	if err := p.Store.SetSetting(r.Context(), db.SettingPINHash, h); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.Auth.SetPINHash(h)
	p.Auth.LogoutOthers(sid)
	redirectOK(w, r, back, "PIN změněn, ostatní přihlášení byla ukončena")
}

type tokenPageData struct {
	adminBase
	Token string
}

// settingsTokenConfirm asks before the API token is replaced (the old one stops working at once).
func (p *Pages) settingsTokenConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	p.render(w, http.StatusOK, "admin_confirm.html", confirmData{adminBase: p.base(r, sid, "Potvrzení", "settings"),
		Message: "Vygenerovat nový API token? Starý přestane platit hned, takže agent (Claude Code) bude potřebovat nový.",
		Action:  "/admin/settings/token", Back: "/admin/settings/pristup", Label: "Vygenerovat"})
}

// settingsToken generates a new API token and shows it once; only its hash is stored.
func (p *Pages) settingsToken(w http.ResponseWriter, r *http.Request, sid string) {
	tok, err := auth.NewToken()
	if err == nil {
		err = p.Store.SetSetting(r.Context(), db.SettingTokenHash, auth.HashToken(tok))
	}
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.Auth.SetTokenHash(auth.HashToken(tok))
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, http.StatusOK, "admin_token.html", tokenPageData{adminBase: p.base(r, sid, "Nový API token", "settings"), Token: tok})
}

func (p *Pages) settingsSave(w http.ResponseWriter, r *http.Request, sid string) {
	err := p.Store.SetTheme(r.Context(), r.PostFormValue("theme"))
	if paging := r.PostFormValue("paging"); err == nil && paging != "" {
		err = p.Store.SetPaging(r.Context(), paging)
	}
	if cols := r.PostFormValue("tile_cols"); err == nil && cols != "" {
		n, convErr := strconv.Atoi(cols)
		if convErr != nil {
			n = 0
		}
		err = p.Store.SetTileCols(r.Context(), n)
	}
	if v := r.PostFormValue("ui_scale"); err == nil && v != "" {
		n, convErr := strconv.Atoi(v)
		if convErr != nil {
			n = 0
		}
		err = p.Store.SetUIScale(r.Context(), n)
	}
	if v := r.PostFormValue("coll_titles"); err == nil && v != "" {
		err = p.Store.SetCollTitles(r.Context(), v)
	}
	p.writeResult(w, r, sid, err, "/admin/settings/vzhled", "Uloženo")
}

// certificate offers the self-signed certificate of the server for download (to install it on a phone or a computer as trusted).
func (p *Pages) certificate(w http.ResponseWriter, r *http.Request, sid string) {
	file := filepath.Join(p.Cfg.DataDir, "tls", "cert.pem") // the one the server made (also when it speaks https only after a restart)
	if _, err := os.Stat(file); err != nil {
		file = p.CertFile
	}
	if file == "" {
		p.notFound(w, r, sid)
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		p.notFound(w, r, sid)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="videosat.crt"`)
	_, _ = w.Write(b)
}

// httpsView is what the section HTTPS of the settings shows: whether the server speaks https, its own certificate and the names it has.
type httpsView struct {
	Running      bool     // the server speaks https now
	Own          bool     // there is a certificate made by the server
	External     bool     // a certificate was given by files: the generated one is not used
	Hosts        string   // the names and addresses for a new certificate (what is typed in the field)
	Names        []string // the names and addresses in the certificate that exists
	Fingerprint  string
	Expires      string
	Switched     bool // the setting to use the own certificate is saved
	NeedsRestart bool // saved, but the server does not speak https yet
}

func (p *Pages) httpsView(r *http.Request) httpsView {
	v := httpsView{Running: p.HTTPS, External: p.Cfg.TLSCert != ""}
	dir := filepath.Join(p.Cfg.DataDir, "tls")
	if info, ok := tlsutil.Describe(dir); ok {
		v.Own, v.Names, v.Fingerprint, v.Expires = true, info.Hosts, info.Fingerprint, info.NotAfter.Format("2. 1. 2006")
	}
	v.Hosts = strings.Join(v.Names, ", ")
	if saved, ok, err := p.Store.Setting(r.Context(), "tls_hosts"); err == nil && ok && strings.TrimSpace(saved) != "" {
		v.Hosts = strings.ReplaceAll(saved, ",", ", ")
	}
	if v.Hosts == "" {
		v.Hosts = strings.Join(tlsutil.Hosts(""), ", ")
	}
	if on, ok, err := p.Store.Setting(r.Context(), "tls_self_signed"); err == nil && ok {
		v.Switched = on == "true"
	} else {
		v.Switched = p.Cfg.TLSSelfSigned
	}
	v.NeedsRestart = v.Switched && !v.Running && !v.External
	return v
}

// settingsHTTPS makes the self-signed certificate for the names typed (or for the machine and its addresses), saves the use of it
// and tells whether it is in use at once (when the server speaks https already) or after a restart.
func (p *Pages) settingsHTTPS(w http.ResponseWriter, r *http.Request, sid string) {
	const back = "/admin/settings/https"
	if p.Settings == nil {
		redirectErr(w, r, back, "Nastavení není k dispozici.")
		return
	}
	hosts := tlsutil.Hosts(r.PostFormValue("hosts"))
	if _, _, _, err := tlsutil.Make(filepath.Join(p.Cfg.DataDir, "tls"), hosts); err != nil {
		p.Log.Error("self-signed certificate", "error", err)
		redirectErr(w, r, back, "Certifikát se nepodařilo vytvořit.")
		return
	}
	if err := p.Settings.Save(r.Context(), map[string]string{"tls_self_signed": "true", "tls_hosts": strings.Join(hosts, ",")}); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	if p.HTTPS && p.Cfg.TLSCert == "" {
		redirectOK(w, r, back, "Certifikát vytvořen a už se používá")
		return
	}
	redirectOK(w, r, back, "Certifikát vytvořen. https se zapne po restartu serveru")
}

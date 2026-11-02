package pages

import (
	"errors"
	"net/http"
	"strings"

	"katalog/internal/db"
	"katalog/internal/media"
	"katalog/internal/model"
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
	http.Redirect(w, r, "/admin/settings#pozadi", http.StatusSeeOther)
}

func (p *Pages) mediaUpload(w http.ResponseWriter, r *http.Request, sid string) {
	file, _, err := r.FormFile("file")
	if err != nil {
		redirectErr(w, r, "/admin/settings", "Vyber soubor k nahrání.")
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
		redirectErr(w, r, "/admin/settings", msg)
		return
	}
	if kind == model.KindBackground {
		// an uploaded background is meant to be used, so it is switched on right away
		p.writeResult(w, r, sid, p.Store.SetBackground(r.Context(), &mf.File), "/admin/settings", "Nahráno a nastaveno jako pozadí katalogu")
		return
	}
	redirectOK(w, r, "/admin/settings", "Nahráno")
}

func (p *Pages) mediaDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	file := r.PathValue("file")
	if !media.ValidName(file) {
		p.notFound(w, r, sid)
		return
	}
	p.confirm(w, r, sid, "Opravdu smazat soubor "+file+"?", "/admin/media/"+file+"/delete", "/admin/settings")
}

func (p *Pages) mediaDelete(w http.ResponseWriter, r *http.Request, sid string) {
	err := p.Media.Delete(r.Context(), r.PathValue("file"))
	var use *db.InUseError
	if errors.As(err, &use) {
		redirectErr(w, r, "/admin/settings", "Soubor se používá, nelze smazat.")
		return
	}
	p.writeResult(w, r, sid, err, "/admin/settings", "Smazáno")
}

// backgroundSet sets the background (file) or removes it (empty file).
func (p *Pages) backgroundSet(w http.ResponseWriter, r *http.Request, sid string) {
	file := strings.TrimSpace(r.PostFormValue("file"))
	var f *string
	if file != "" {
		f = &file
	}
	p.writeResult(w, r, sid, p.Store.SetBackground(r.Context(), f), "/admin/settings", "Pozadí uloženo")
}

// ---- settings ----

type settingsPageData struct {
	adminBase
	Stats   db.Stats
	Version string
	Theme   string
	Paging  string
	Free    string
	Media   string
	// the backgrounds: the tiles, whether one is in use and the limits of the upload
	Items      []mediaView
	Background bool
	Limits     map[string]string
}

func (p *Pages) settingsPage(w http.ResponseWriter, r *http.Request, sid string) {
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
	p.render(w, http.StatusOK, "admin_settings.html", settingsPageData{Items: items, Background: bg, Limits: p.limitHints(),
		adminBase: p.base(r, sid, "Nastavení", "settings"), Stats: st, Version: p.Version,
		Theme: p.Catalog.Settings().Theme, Paging: p.Catalog.Settings().Paging, Free: kb(st.DiskFree), Media: kb(st.MediaBytes),
	})
}

func (p *Pages) settingsSave(w http.ResponseWriter, r *http.Request, sid string) {
	err := p.Store.SetTheme(r.Context(), r.PostFormValue("theme"))
	if paging := r.PostFormValue("paging"); err == nil && paging != "" {
		err = p.Store.SetPaging(r.Context(), paging)
	}
	p.writeResult(w, r, sid, err, "/admin/settings", "Uloženo")
}

package pages

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"katalog/internal/db"
	"katalog/internal/media"
	"katalog/internal/model"
)

// ---- tags ----

type tagsPageData struct {
	adminBase
	Tags []db.TagCount
}

func (p *Pages) tagsList(w http.ResponseWriter, r *http.Request, sid string) {
	tags, err := p.Store.ListTags(r.Context())
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.render(w, http.StatusOK, "admin_tags.html", tagsPageData{adminBase: p.base(r, sid, "Štítky", "tags"), Tags: tags})
}

func (p *Pages) tagRename(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	name := model.NormalizeTag(r.PostFormValue("name"))
	tags, err := p.Store.ListTags(r.Context())
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	for _, t := range tags {
		if t.ID != id && t.Name == name && r.PostFormValue("confirm") != "1" {
			d := confirmData{adminBase: p.base(r, sid, "Potvrzení", ""), Action: "/admin/tags/" + itoa(id), Back: "/admin/tags", Label: "Sloučit",
				Message: "Štítek „" + name + "“ už existuje. Sloučit?", Hidden: [][2]string{{"name", name}, {"confirm", "1"}}}
			p.render(w, http.StatusOK, "admin_confirm.html", d)
			return
		}
	}
	p.writeResult(w, r, sid, p.Store.RenameTag(r.Context(), id, name), "/admin/tags", "Uloženo")
}

func (p *Pages) tagDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	tags, err := p.Store.ListTags(r.Context())
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	for _, t := range tags {
		if t.ID == id {
			p.confirm(w, r, sid, "Opravdu smazat štítek „"+t.Name+"“ ze všech titulů?", "/admin/tags/"+itoa(id)+"/delete", "/admin/tags")
			return
		}
	}
	p.notFound(w, r, sid)
}

func (p *Pages) tagDelete(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p.writeResult(w, r, sid, p.Store.DeleteTag(r.Context(), id), "/admin/tags", "Smazáno")
}

// ---- media ----

type mediaView struct {
	db.MediaInfo
	URL    string
	Size   string
	IsBG   bool
	Unused bool
}

type mediaPageData struct {
	adminBase
	Items      []mediaView
	Limits     map[string]string
	Background string
}

func (p *Pages) mediaList(w http.ResponseWriter, r *http.Request, sid string) {
	items, err := p.Store.ListMedia(r.Context())
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	d := mediaPageData{adminBase: p.base(r, sid, "Pozadí a obrázky", "media"), Limits: p.limitHints()}
	bg := p.Catalog.Settings().Background
	for _, m := range items {
		v := mediaView{MediaInfo: m, URL: "/media/" + m.File, Size: kb(m.Bytes), Unused: len(m.UsedBy) == 0}
		v.IsBG = bg != nil && *bg == m.File
		if v.IsBG {
			d.Background = v.URL
		}
		d.Items = append(d.Items, v)
	}
	p.render(w, http.StatusOK, "admin_media.html", d)
}

func (p *Pages) mediaUpload(w http.ResponseWriter, r *http.Request, sid string) {
	file, _, err := r.FormFile("file")
	if err != nil {
		redirectErr(w, r, "/admin/media", "Vyber soubor k nahrání.")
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
		redirectErr(w, r, "/admin/media", msg)
		return
	}
	if kind == model.KindBackground {
		// an uploaded background is meant to be used, so it is switched on right away
		p.writeResult(w, r, sid, p.Store.SetBackground(r.Context(), &mf.File), "/admin/media", "Nahráno a nastaveno jako pozadí katalogu")
		return
	}
	redirectOK(w, r, "/admin/media", "Nahráno")
}

func (p *Pages) mediaDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	file := r.PathValue("file")
	if !media.ValidName(file) {
		p.notFound(w, r, sid)
		return
	}
	p.confirm(w, r, sid, "Opravdu smazat soubor "+file+"?", "/admin/media/"+file+"/delete", "/admin/media")
}

func (p *Pages) mediaDelete(w http.ResponseWriter, r *http.Request, sid string) {
	err := p.Media.Delete(r.Context(), r.PathValue("file"))
	var use *db.InUseError
	if errors.As(err, &use) {
		redirectErr(w, r, "/admin/media", "Soubor se používá, nelze smazat.")
		return
	}
	p.writeResult(w, r, sid, err, "/admin/media", "Smazáno")
}

// backgroundSet sets the background (file) or removes it (empty file).
func (p *Pages) backgroundSet(w http.ResponseWriter, r *http.Request, sid string) {
	file := strings.TrimSpace(r.PostFormValue("file"))
	var f *string
	if file != "" {
		f = &file
	}
	p.writeResult(w, r, sid, p.Store.SetBackground(r.Context(), f), "/admin/media", "Pozadí uloženo")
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
}

func (p *Pages) settingsPage(w http.ResponseWriter, r *http.Request, sid string) {
	st, err := p.Store.Stats(r.Context(), p.Cfg.DataDir)
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.render(w, http.StatusOK, "admin_settings.html", settingsPageData{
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

package pages

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"katalog/internal/catalog"
	"katalog/internal/db"
	"katalog/internal/media"
	"katalog/internal/model"
)

type titleRow struct {
	ID     int64
	Name   string
	Type   string
	Tags   []string
	Info   string
	Poster string
}

type titlesPageData struct {
	adminBase
	Q, Type string
	Rows    []titleRow
}

func (p *Pages) titlesList(w http.ResponseWriter, r *http.Request, sid string) {
	q := r.URL.Query()
	d := titlesPageData{adminBase: p.base(r, sid, "Tituly", "titles"), Q: strings.TrimSpace(q.Get("q")), Type: q.Get("type")}
	for _, it := range p.Catalog.Snapshot().List(catalog.Query{Q: d.Q, Type: d.Type, Sort: "name"}) {
		row := titleRow{ID: it.ID, Name: it.Name, Type: typeLabel(it.Type), Tags: it.Tags}
		if it.Type == model.TypeSeries {
			row.Info = seasonsLabel(it.SeasonCount) + ", " + episodesLabel(it.EpisodeCount)
		} else {
			row.Info = runtimeLabel(it.RuntimeMin)
		}
		if it.PosterFile != nil {
			row.Poster = "/media/" + *it.PosterFile
		}
		d.Rows = append(d.Rows, row)
	}
	p.render(w, http.StatusOK, "admin_titles.html", d)
}

// titleForm carries the title form values as text (so that on an error exactly what the user typed is shown).
type titleForm struct {
	Type, Name, OriginalName, Description, Year, AgeMin string
	AudioLang, URL, RuntimeMin, CsfdPercent, CsfdURL    string
	IsDubbed                                            bool
	SubtitleLangs, Tags                                 string
	PosterFile, PreviewFile                             string
}

type mediaChoice struct {
	File, URL string
	Selected  bool
}

type seasonView struct {
	ID       int64
	Number   int
	Name     string
	Episodes []episodeRow
}

type episodeRow struct {
	ID          int64
	Number      int
	Name, URL   string
	Runtime     string
	Poster      string
	Preview     string
	First, Last bool
}

type titleEditData struct {
	adminBase
	ID       int64 // 0 = a new title
	IsSeries bool
	Form     titleForm
	Fields   map[string]string
	DupHref  string
	General  string
	Source   string
	Posters  []mediaChoice
	Previews []mediaChoice
	Seasons  []seasonView
	Limits   map[string]string
	Types    []Btn
}

func (p *Pages) mediaChoices(r *http.Request, kind, selected string) ([]mediaChoice, error) {
	all, err := p.Store.ListMedia(r.Context())
	if err != nil {
		return nil, err
	}
	var out []mediaChoice
	for _, m := range all {
		if m.Kind == kind {
			out = append(out, mediaChoice{File: m.File, URL: "/media/" + m.File, Selected: m.File == selected})
		}
	}
	return out, nil
}

func (p *Pages) limitHints() map[string]string {
	c := p.Cfg
	return map[string]string{
		"poster":     "JPEG, PNG nebo WebP, do " + kb(c.MaxPosterBytes) + ", větší se zmenší na " + strconv.Itoa(c.MaxPosterPx) + " px",
		"preview":    "GIF, do " + kb(c.MaxPreviewBytes) + ", delší strana do " + strconv.Itoa(c.MaxPreviewPx) + " px",
		"background": "JPEG, PNG nebo WebP, nahrát lze až " + kb(c.MaxBackgroundUploadBytes) + "; server ho zmenší na " + strconv.Itoa(c.MaxBackgroundPx) + " px a " + kb(c.MaxBackgroundBytes),
	}
}

func kb(n int64) string {
	if n >= 1<<20 {
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', -1, 64) + " MB"
	}
	return strconv.FormatInt(n/1024, 10) + " kB"
}

func (p *Pages) editData(r *http.Request, sid string, id int64, f titleForm) (titleEditData, error) {
	d := titleEditData{adminBase: p.base(r, sid, "Titul", "titles"), ID: id, Form: f, IsSeries: f.Type == model.TypeSeries, Limits: p.limitHints()}
	var err error
	if d.Posters, err = p.mediaChoices(r, model.KindPoster, f.PosterFile); err != nil {
		return d, err
	}
	d.Previews, err = p.mediaChoices(r, model.KindPreview, f.PreviewFile)
	return d, err
}

func (p *Pages) titleNew(w http.ResponseWriter, r *http.Request, sid string) {
	typ := r.URL.Query().Get("type")
	if typ != model.TypeSeries && typ != model.TypeVideo {
		typ = model.TypeFilm
	}
	d, err := p.editData(r, sid, 0, titleForm{Type: typ, AudioLang: "cs"})
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	for _, o := range [][2]string{{model.TypeFilm, "Film"}, {model.TypeSeries, "Seriál"}, {model.TypeVideo, "Video"}} {
		d.Types = append(d.Types, Btn{Label: o[1], Href: "/admin/titles/new?type=" + o[0], On: typ == o[0]})
	}
	p.render(w, http.StatusOK, "admin_title.html", d)
}

func formFromTitle(t *model.Title) titleForm {
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return titleForm{
		Type: t.Type, Name: t.Name, OriginalName: str(t.OriginalName), Description: str(t.Description),
		Year: intStr(t.Year), AgeMin: intStr(t.AgeMin), AudioLang: str(t.AudioLang), URL: str(t.URL),
		RuntimeMin: intStr(t.RuntimeMin), CsfdPercent: intStr(t.CsfdPercent), CsfdURL: str(t.CsfdURL),
		IsDubbed: t.IsDubbed, SubtitleLangs: strings.Join(t.SubtitleLangs, ", "), Tags: strings.Join(t.Tags, ", "),
		PosterFile: str(t.PosterFile), PreviewFile: str(t.PreviewFile),
	}
}

func (p *Pages) titleEdit(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	t, err := p.Store.GetTitle(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		p.notFound(w, r, sid)
		return
	} else if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	d, err := p.editData(r, sid, id, formFromTitle(t))
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	d.Source = map[string]string{"prehrajto": "přehraj.to", "dafilms": "DAFilms", "other": "jiný"}[t.Source]
	if t.URL == nil {
		d.Source = ""
	}
	d.Seasons = seasonViews(t)
	p.render(w, http.StatusOK, "admin_title.html", d)
}

func seasonViews(t *model.Title) []seasonView {
	var out []seasonView
	for _, s := range t.Seasons {
		sv := seasonView{ID: s.ID, Number: s.Number}
		if s.Name != nil {
			sv.Name = *s.Name
		}
		for i, e := range s.Episodes {
			er := episodeRow{ID: e.ID, Number: e.Number, URL: e.URL, Runtime: intStr(e.RuntimeMin), First: i == 0, Last: i == len(s.Episodes)-1}
			if e.PosterFile != nil {
				er.Poster = *e.PosterFile
			}
			if e.PreviewFile != nil {
				er.Preview = *e.PreviewFile
			}
			if e.Name != nil {
				er.Name = *e.Name
			}
			sv.Episodes = append(sv.Episodes, er)
		}
		out = append(out, sv)
	}
	return out
}

// parseInt converts a form field to *int; the error is written to fields.
func parseInt(v, field string, fields map[string]string) *int {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		fields[field] = "musí být celé číslo"
		return nil
	}
	return &n
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		out = append(out, part)
	}
	return out
}

func opt(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// readTitleForm reads the form and optionally an uploaded image (kind poster/preview). Field errors are returned as a map.
func (p *Pages) readTitleForm(r *http.Request, typ string) (titleForm, model.TitleInput, map[string]string, string) {
	v := r.PostFormValue
	f := titleForm{
		Type: typ, Name: v("name"), OriginalName: v("original_name"), Description: v("description"), Year: v("year"),
		AgeMin: v("age_min"), AudioLang: v("audio_lang"), URL: v("url"), RuntimeMin: v("runtime_min"),
		CsfdPercent: v("csfd_percent"), CsfdURL: v("csfd_url"), IsDubbed: v("is_dubbed") != "",
		SubtitleLangs: v("subtitle_langs"), Tags: v("tags"), PosterFile: v("poster_file"), PreviewFile: v("preview_file"),
	}
	fields := map[string]string{}
	general := ""
	for _, up := range []struct {
		field, kind string
		target      *string
	}{{"poster_upload", model.KindPoster, &f.PosterFile}, {"preview_upload", model.KindPreview, &f.PreviewFile}} {
		file, _, err := r.FormFile(up.field)
		if errors.Is(err, http.ErrMissingFile) || errors.Is(err, http.ErrNotMultipart) {
			continue
		}
		if err != nil {
			general = "Soubor se nepodařilo přečíst."
			continue
		}
		mf, err := p.Media.Save(r.Context(), file, up.kind)
		file.Close()
		if err != nil {
			fe, _, gen := fieldErrors(err)
			if gen == "" && fe == nil {
				gen = media.Reason(err)
			}
			fields[strings.TrimSuffix(up.field, "_upload")+"_file"] = firstNonEmpty(gen, media.Reason(err))
			continue
		}
		*up.target = mf.File
	}
	in := model.TitleInput{
		Type: typ, Name: f.Name, OriginalName: opt(f.OriginalName), Description: opt(f.Description),
		Year: parseInt(f.Year, "year", fields), AgeMin: parseInt(f.AgeMin, "age_min", fields),
		AudioLang: opt(f.AudioLang), IsDubbed: f.IsDubbed, SubtitleLangs: splitList(f.SubtitleLangs),
		URL: opt(f.URL), RuntimeMin: parseInt(f.RuntimeMin, "runtime_min", fields),
		CsfdPercent: parseInt(f.CsfdPercent, "csfd_percent", fields), CsfdURL: opt(f.CsfdURL),
		PosterFile: opt(f.PosterFile), PreviewFile: opt(f.PreviewFile), Tags: splitList(f.Tags),
	}
	return f, in, fields, general
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (p *Pages) saveTitle(w http.ResponseWriter, r *http.Request, sid string, id int64, typ string) {
	f, in, fields, general := p.readTitleForm(r, typ)
	var err error
	if len(fields) > 0 {
		// a non-numeric field must not hide the other errors: show them all at once
		in.Normalize()
		for k, msg := range in.Validate() {
			if _, seen := fields[k]; !seen {
				fields[k] = msg
			}
		}
	} else {
		if id == 0 {
			id, err = p.Store.CreateTitle(r.Context(), in)
		} else {
			err = p.Store.UpdateTitle(r.Context(), id, in)
		}
		if err == nil {
			if p.reloadOrFail(w, r, sid) {
				redirectOK(w, r, "/admin/titles/"+itoa(id), "Uloženo")
			}
			return
		}
	}
	var dupHref string
	if err != nil {
		var fe map[string]string
		var gen string
		fe, dupHref, gen = fieldErrors(err)
		if fe == nil && gen == "" {
			p.serverError(w, r, sid, err)
			return
		}
		for k, v := range fe {
			fields[k] = v
		}
		general = firstNonEmpty(general, gen)
	}
	d, derr := p.editData(r, sid, id, f)
	if derr != nil {
		p.serverError(w, r, sid, derr)
		return
	}
	d.Fields, d.DupHref, d.General = fields, dupHref, general
	if id != 0 {
		if t, gerr := p.Store.GetTitle(r.Context(), id); gerr == nil {
			d.Seasons = seasonViews(t)
		}
	}
	p.render(w, http.StatusBadRequest, "admin_title.html", d)
}

func (p *Pages) titleCreate(w http.ResponseWriter, r *http.Request, sid string) {
	typ := r.PostFormValue("type")
	if typ != model.TypeSeries && typ != model.TypeVideo {
		typ = model.TypeFilm
	}
	p.saveTitle(w, r, sid, 0, typ)
}

func (p *Pages) titleUpdate(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	t, err := p.Store.GetTitle(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		p.notFound(w, r, sid)
		return
	} else if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	p.saveTitle(w, r, sid, id, t.Type)
}

type confirmData struct {
	adminBase
	Message string
	Action  string
	Back    string
	Label   string
	Hidden  [][2]string
}

func (p *Pages) confirm(w http.ResponseWriter, r *http.Request, sid, msg, action, back string, hidden ...[2]string) {
	p.render(w, http.StatusOK, "admin_confirm.html", confirmData{
		adminBase: p.base(r, sid, "Potvrzení", ""), Message: msg, Action: action, Back: back, Label: "Smazat", Hidden: hidden,
	})
}

func (p *Pages) titleDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	it := p.Catalog.Snapshot().Get(id)
	if it == nil {
		p.notFound(w, r, sid)
		return
	}
	p.confirm(w, r, sid, "Opravdu smazat titul „"+it.Name+"“ včetně řad a epizod?", "/admin/titles/"+itoa(id)+"/delete", "/admin/titles/"+itoa(id))
}

func (p *Pages) titleDelete(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := p.Store.DeleteTitle(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		p.notFound(w, r, sid)
		return
	} else if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	if p.reloadOrFail(w, r, sid) {
		redirectOK(w, r, "/admin/titles", "Smazáno")
	}
}

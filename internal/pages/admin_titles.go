package pages

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"katalog/internal/catalog"
	"katalog/internal/db"
	"katalog/internal/media"
	"katalog/internal/model"
)

type titleRow struct {
	ID      int64
	Name    string
	Type    string
	Tags    []string
	Colls   []string // the collections of the title (without the automatic ones)
	Info    string
	Saved   string // "Uloženo 3/12": how many of its videos are stored locally (empty without local videos)
	Poster  string
	Missing string // what the title lacks ("plakát, preview"), empty when complete
}

type titlesPageData struct {
	adminBase
	Q, Type string
	Rows    []titleRow
	// CanRescan: the importer runs, so the links can be checked; CanDirectors: a TMDB key is set
	CanRescan, CanDirectors bool
	CanDownload             bool   // local videos are on: the bulk actions of the downloading
	HasVideos               bool   // the type filter offers videos only when there are some
	Back                    string // the query of this page, to come back to after a bulk action
}

func (p *Pages) titlesList(w http.ResponseWriter, r *http.Request, sid string) {
	q := r.URL.Query()
	d := titlesPageData{adminBase: p.base(r, sid, "Tituly", "titles"), Q: strings.TrimSpace(q.Get("q")), Type: q.Get("type"), CanRescan: p.Importer != nil}
	d.CanDirectors = d.CanRescan && p.Importer.CanLookupDirectors()
	d.CanDownload = p.videosOn()
	var local map[int64]db.LocalSummary
	if d.CanDownload {
		var err error
		if local, err = p.Store.LocalSummaries(r.Context()); err != nil {
			p.serverError(w, r, sid, err)
			return
		}
	}
	d.HasVideos = slices.ContainsFunc(p.Catalog.Snapshot().List(catalog.Query{Type: model.TypeVideo}), func(*catalog.Item) bool { return true })
	d.Back = "?" + r.URL.RawQuery
	for _, it := range p.Catalog.Snapshot().List(catalog.Query{Q: d.Q, Type: d.Type, Sort: "name"}) {
		row := titleRow{ID: it.ID, Name: it.Name, Type: typeLabel(it.Type), Tags: it.Tags, Colls: it.Collections}
		if it.Type == model.TypeSeries {
			row.Info = seasonsLabel(it.SeasonCount) + ", " + episodesLabel(it.EpisodeCount)
		} else {
			row.Info = runtimeLabel(it.RuntimeMin)
		}
		if it.PosterFile != nil {
			row.Poster = "/media/" + *it.PosterFile
		}
		if l, ok := local[it.ID]; ok {
			row.Saved = "Uloženo " + strconv.Itoa(l.Done) + "/" + strconv.Itoa(l.Total)
			if l.Failed > 0 {
				row.Saved += ", chyb " + strconv.Itoa(l.Failed)
			}
		}
		row.Missing = strings.Join(missingParts(it), ", ")
		d.Rows = append(d.Rows, row)
	}
	p.render(w, http.StatusOK, "admin_titles.html", d)
}

// missingParts lists what a title lacks: the images, the runtime and link of a film, the episodes of a series. A GIF preview is not
// expected from DAFilms (there is no recording to make it from).
func missingParts(it *catalog.Item) []string {
	var out []string
	if it.PosterFile == nil {
		out = append(out, "plakát")
	}
	if it.Type != model.TypeSeries {
		if it.PreviewFile == nil && it.Source != "dafilms" {
			out = append(out, "preview")
		}
		if it.RuntimeMin == nil {
			out = append(out, "délka")
		}
		if it.PlayURL == nil {
			out = append(out, "odkaz")
		}
		return out
	}
	if it.EpisodeCount == 0 {
		return append(out, "díly")
	}
	noPoster, noPreview := 0, 0
	for _, se := range it.Seasons {
		for _, e := range se.Episodes {
			if e.PosterFile == nil {
				noPoster++
			}
			if e.PreviewFile == nil && model.SourceOf(e.URL) != "dafilms" {
				noPreview++
			}
		}
	}
	if noPoster > 0 {
		out = append(out, fmt.Sprintf("plakáty dílů (%d)", noPoster))
	}
	if noPreview > 0 {
		out = append(out, fmt.Sprintf("preview dílů (%d)", noPreview))
	}
	return out
}

// titleForm carries the title form values as text (so that on an error exactly what the user typed is shown).
type titleForm struct {
	Type, Name, OriginalName, Description, Year, AgeMin string
	AudioLang, URL, RuntimeMin, CsfdPercent, CsfdURL    string
	IsDubbed                                            bool
	Pinned                                              bool
	SubtitleLangs, Tags                                 string
	PosterFile, PreviewFile                             string
	Collection, Director                                string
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
	ID int64 // 0 = a new title
	// CanRescan: the importer runs; CanDirectors: a TMDB key is set (the metadata can be updated)
	CanRescan, CanDirectors bool
	IsSeries                bool
	Form                    titleForm
	Fields                  map[string]string
	DupHref                 string
	General                 string
	Source                  string
	Posters                 []mediaChoice // the images of this title (its own and those of its episodes)
	Previews                []mediaChoice
	MorePosters             []mediaChoice // all the other images of the library (collapsed)
	MorePreviews            []mediaChoice
	Seasons                 []seasonView
	Limits                  map[string]string
	Collections             []string // the existing collections (suggestions)
	Types                   []Btn
	// the local video of the title (shown when local videos are on)
	CanDownload bool
	DL          db.LocalSummary
	DLOn        bool
}

// titleMediaFiles are the images of a title of the given kind: its own and those of its episodes, the chosen one first.
func (p *Pages) titleMediaFiles(id int64, kind, selected string) []string {
	var files []string
	add := func(f *string) {
		if f != nil && *f != "" && !slices.Contains(files, *f) {
			files = append(files, *f)
		}
	}
	if selected != "" {
		add(&selected)
	}
	if it := p.Catalog.Snapshot().Get(id); it != nil {
		if kind == model.KindPoster {
			add(it.PosterFile)
		} else {
			add(it.PreviewFile)
		}
		for _, se := range it.Seasons {
			for _, e := range se.Episodes {
				if kind == model.KindPoster {
					add(e.PosterFile)
				} else {
					add(e.PreviewFile)
				}
			}
		}
	}
	return files
}

// mediaChoices splits the images of the library: the ones of this title (offered first) and all the others.
func (p *Pages) mediaChoices(r *http.Request, id int64, kind, selected string) (mine, more []mediaChoice, err error) {
	all, err := p.Store.ListMedia(r.Context())
	if err != nil {
		return nil, nil, err
	}
	own := p.titleMediaFiles(id, kind, selected)
	byFile := map[string]mediaChoice{}
	for _, m := range all {
		if m.Kind == kind {
			byFile[m.File] = mediaChoice{File: m.File, URL: "/media/" + m.File, Selected: m.File == selected}
		}
	}
	for _, f := range own {
		if c, ok := byFile[f]; ok {
			mine = append(mine, c)
			delete(byFile, f)
		}
	}
	for _, m := range all { // the library in its order
		if c, ok := byFile[m.File]; ok && m.Kind == kind {
			more = append(more, c)
		}
	}
	return mine, more, nil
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
	if n >= 1<<30 {
		return strconv.FormatFloat(math.Round(float64(n)/(1<<30)*10)/10, 'f', -1, 64) + " GB"
	}
	if n >= 1<<20 {
		return strconv.FormatFloat(math.Round(float64(n)/(1<<20)*10)/10, 'f', -1, 64) + " MB"
	}
	return strconv.FormatInt(n/1024, 10) + " kB"
}

func (p *Pages) editData(r *http.Request, sid string, id int64, f titleForm) (titleEditData, error) {
	d := titleEditData{adminBase: p.base(r, sid, "Titul", "titles"), ID: id, Form: f, IsSeries: f.Type == model.TypeSeries, CanRescan: p.Importer != nil, CanDirectors: p.Importer != nil && p.Importer.CanLookupDirectors(), Limits: p.limitHints(), Collections: p.Catalog.Snapshot().Collections()}
	if id == 0 && p.Importer != nil { // adding a title by hand is a tab of the Add page
		d.Active = "importer-add"
	}
	var err error
	if d.Posters, d.MorePosters, err = p.mediaChoices(r, id, model.KindPoster, f.PosterFile); err != nil {
		return d, err
	}
	d.Previews, d.MorePreviews, err = p.mediaChoices(r, id, model.KindPreview, f.PreviewFile)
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
	types := [][2]string{{model.TypeFilm, "Film"}, {model.TypeSeries, "Seriál"}}
	if typ == model.TypeVideo { // there are no videos in this catalog, the type is offered only when asked for by the address
		types = append(types, [2]string{model.TypeVideo, "Video"})
	}
	for _, o := range types {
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
		IsDubbed: t.IsDubbed, Pinned: t.Pinned, SubtitleLangs: strings.Join(t.SubtitleLangs, ", "), Tags: strings.Join(t.Tags, ", "),
		PosterFile: str(t.PosterFile), PreviewFile: str(t.PreviewFile), Collection: strings.Join(t.Collections, ", "), Director: str(t.Director),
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
	if d.CanDownload = p.videosOn() && (t.URL != nil || t.Type == model.TypeSeries); d.CanDownload {
		sum, err := p.Store.LocalSummaries(r.Context())
		if err == nil {
			d.DL = sum[id]
			d.DLOn, err = p.Store.DownloadOn(r.Context(), id)
		}
		if err != nil {
			p.serverError(w, r, sid, err)
			return
		}
	}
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
		CsfdPercent: v("csfd_percent"), CsfdURL: v("csfd_url"), IsDubbed: v("is_dubbed") != "", Pinned: v("pinned") != "",
		SubtitleLangs: v("subtitle_langs"), Tags: v("tags"), PosterFile: v("poster_file"), PreviewFile: v("preview_file"), Collection: v("collection"), Director: v("director"),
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
		AudioLang: opt(f.AudioLang), IsDubbed: f.IsDubbed, Pinned: f.Pinned, SubtitleLangs: splitList(f.SubtitleLangs),
		URL: opt(f.URL), RuntimeMin: parseInt(f.RuntimeMin, "runtime_min", fields),
		CsfdPercent: parseInt(f.CsfdPercent, "csfd_percent", fields), CsfdURL: opt(f.CsfdURL),
		PosterFile: opt(f.PosterFile), PreviewFile: opt(f.PreviewFile), Collections: splitList(f.Collection), Director: opt(f.Director), Tags: splitList(f.Tags),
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

// titlesDelete deletes the ticked titles of the list (the bulk page asked first).
func (p *Pages) titlesDelete(w http.ResponseWriter, r *http.Request, sid string) {
	n := 0
	for _, v := range r.PostForm["title"] {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			continue
		}
		if err := p.Store.DeleteTitle(r.Context(), id); err != nil && !errors.Is(err, db.ErrNotFound) {
			p.serverError(w, r, sid, err)
			return
		} else if err == nil {
			n++
		}
	}
	if p.reloadOrFail(w, r, sid) {
		redirectOK(w, r, "/admin/titles", "Smazáno titulů: "+itoa(int64(n)))
	}
}

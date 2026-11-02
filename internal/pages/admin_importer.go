package pages

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"katalog/internal/importer"
	"katalog/internal/importer/prehraj"
)

// importerForm is the form for one entry of the wanted list.
type importerForm struct {
	OldKey, Name, Title, Kind, Source string
	Aka, Exclude, Tags                string // comma or line separated
	Lang, Eps, Desc, Collection       string
	Year, Age, MinMin                 string
	Dub                               bool
}

type importerData struct {
	adminBase
	Form    importerForm
	Editing bool
	// CanDirectors: a TMDB key is set, so the directors can be looked up
	CanDirectors bool
	// Advanced: the tab with the detailed form and YAML (always on when an item is edited)
	Advanced bool
}

func formFromWanted(w importer.Wanted) importerForm {
	num := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	return importerForm{
		OldKey: w.Key(), Name: w.Name, Title: w.Title, Kind: w.Kind, Source: w.Source, Lang: w.Lang, Eps: w.Eps, Desc: w.Desc, Collection: w.Collection,
		Aka: strings.Join(w.Aka, ", "), Exclude: strings.Join(w.Exclude, ", "), Tags: strings.Join(w.Tags, ", "),
		Year: num(w.Year), Age: num(w.Age), MinMin: num(w.MinMin), Dub: w.Dub,
	}
}

// wantedFromForm reads the form; the number fields that are not numbers are reported as an error message.
func wantedFromForm(r *http.Request) (importer.Wanted, string) {
	num := func(field, label string) (int, string) {
		v := strings.TrimSpace(r.PostFormValue(field))
		if v == "" {
			return 0, ""
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, label + " musí být číslo."
		}
		return n, ""
	}
	var msgs []string
	year, m1 := num("year", "Rok")
	age, m2 := num("age", "Věk")
	minMin, m3 := num("min_min", "Nejmenší délka")
	for _, m := range []string{m1, m2, m3} {
		if m != "" {
			msgs = append(msgs, m)
		}
	}
	w := importer.Wanted{
		Want: prehraj.Want{
			Name: r.PostFormValue("name"), Title: r.PostFormValue("title"), Kind: r.PostFormValue("kind"),
			Aka: splitList(r.PostFormValue("aka")), Exclude: splitList(r.PostFormValue("exclude")), Tags: splitList(r.PostFormValue("tags")),
			Lang: strings.TrimSpace(r.PostFormValue("lang")), Desc: strings.TrimSpace(r.PostFormValue("desc")), Eps: strings.TrimSpace(r.PostFormValue("eps")), Collection: strings.TrimSpace(r.PostFormValue("collection")),
			Year: year, Age: age, MinMin: minMin, Dub: r.PostFormValue("dub") != "",
		},
		Source: r.PostFormValue("source"),
	}
	return w, strings.Join(msgs, " ")
}

func (p *Pages) importerOff(w http.ResponseWriter, r *http.Request, sid string) bool {
	if p.Importer != nil {
		return false
	}
	p.adminError(w, r, sid, http.StatusNotFound, "Import titulů je vypnutý (KATALOG_IMPORT=false).")
	return true
}

func (p *Pages) importerPage(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	d := importerData{adminBase: p.base(r, sid, "Fronta", "importer"), Form: importerForm{Kind: "film"}, CanDirectors: p.Importer.CanLookupDirectors()}
	p.render(w, http.StatusOK, "admin_importer.html", d)
}

// importerAddPage is the page for adding to (and editing) the wanted list.
func (p *Pages) importerAddPage(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	d := importerData{adminBase: p.base(r, sid, "Přidat do seznamu", "importer-add"), Form: importerForm{Kind: "film"}}
	if key := r.URL.Query().Get("edit"); key != "" {
		if wnt, ok := p.Importer.Wanted().Find(key); ok {
			d.Form, d.Editing = formFromWanted(wnt), true
		}
	}
	d.Advanced = d.Editing || r.URL.Query().Get("tab") == "advanced"
	p.render(w, http.StatusOK, "admin_importer_add.html", d)
}

func (p *Pages) importerState(w http.ResponseWriter, r *http.Request, sid string) {
	if p.Importer == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(p.Importer.Snapshot())
}

func (p *Pages) importerSave(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	wnt, msg := wantedFromForm(r)
	if msg != "" {
		redirectErr(w, r, "/admin/importer/add", msg)
		return
	}
	saved, err := p.Importer.Wanted().Save(r.Context(), r.PostFormValue("old_key"), wnt)
	if err != nil {
		redirectErr(w, r, "/admin/importer/add", err.Error())
		return
	}
	if r.PostFormValue("queue") != "" {
		p.Importer.Reprocess([]string{saved.Key()}, false)
	}
	redirectOK(w, r, "/admin/importer", "Uloženo")
}

// parseQuickList reads the simple add form: one title per line, "(seriál)" at the end marks a series, anything else is a film.
func parseQuickList(text string) []importer.Wanted {
	var out []importer.Wanted
	for _, line := range strings.Split(text, "\n") {
		line, kind := strings.TrimSpace(line), "film"
		for _, m := range []struct{ suffix, kind string }{{"(seriál)", "series"}, {"(serial)", "series"}, {"(film)", "film"}} {
			if strings.HasSuffix(strings.ToLower(line), m.suffix) {
				line, kind = strings.TrimSpace(line[:len(line)-len(m.suffix)]), m.kind
				break
			}
		}
		if line != "" {
			out = append(out, importer.Wanted{Want: prehraj.Want{Name: line, Kind: kind}})
		}
	}
	return out
}

// importerQuick adds the titles of the simple form to the wanted list and queues them right away.
func (p *Pages) importerQuick(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	list := parseQuickList(r.PostFormValue("names"))
	if len(list) == 0 {
		redirectErr(w, r, "/admin/importer/add", "Napiš aspoň jeden název.")
		return
	}
	var keys []string
	for _, wnt := range list {
		saved, err := p.Importer.Wanted().Save(r.Context(), "", wnt)
		if err != nil {
			redirectErr(w, r, "/admin/importer/add", err.Error())
			return
		}
		keys = append(keys, saved.Key())
	}
	p.Importer.Reprocess(keys, false)
	redirectOK(w, r, "/admin/importer", "Přidáno a zařazeno: "+strconv.Itoa(len(keys)))
}

// importerRescan starts the check of the links (all titles, or the ones in the title fields) in the background.
func (p *Pages) importerRescan(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	var ids []int64
	for _, v := range r.PostForm["title"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	do := r.PostFormValue("do")
	if do != "links" && do != "images" && do != "metadata" {
		do = "links"
	}
	back := "/admin/titles"
	if q := r.PostFormValue("back"); strings.HasPrefix(q, "?") {
		back += q
	}
	if len(ids) == 1 && r.PostFormValue("back") == "" {
		back = "/admin/titles/" + strconv.FormatInt(ids[0], 10)
	}
	if !p.Importer.StartRescan(importer.RescanOptions{TitleIDs: ids, Links: do == "links", Images: do == "images", Metadata: do == "metadata"}) {
		redirectErr(w, r, back, "Kontrola už běží.")
		return
	}
	redirectOK(w, r, back, "Kontrola odkazů běží na pozadí, výsledek je na stránce Tituly")
}

func (p *Pages) importerDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	key := r.URL.Query().Get("key")
	wnt, ok := p.Importer.Wanted().Find(key)
	if !ok {
		p.notFound(w, r, sid)
		return
	}
	p.confirm(w, r, sid, "Odebrat „"+wnt.DisplayName()+"“ ze seznamu? To, co už je v katalogu, zůstane.", "/admin/importer/delete", "/admin/importer", [2]string{"key", key})
}

func (p *Pages) importerDelete(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	if keys := r.PostForm["keys"]; len(keys) > 0 { // the selection of the queue page (it asks first and shows the answer itself)
		n := 0
		for _, k := range keys {
			if p.Importer.Wanted().Delete(r.Context(), k) == nil {
				n++
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{"deleted": n})
		return
	}
	err := p.Importer.Wanted().Delete(r.Context(), r.PostFormValue("key"))
	p.writeResult(w, r, sid, err, "/admin/importer", "Odebráno")
}

// importerProcess queues the selected titles (the page sends it with fetch and shows the answer).
func (p *Pages) importerProcess(w http.ResponseWriter, r *http.Request, sid string) {
	if p.Importer == nil {
		http.NotFound(w, r)
		return
	}
	var queued, skipped int
	if r.PostFormValue("all") != "" {
		queued = p.Importer.EnqueueUnfinished()
	} else {
		queued, skipped = p.Importer.Reprocess(r.PostForm["keys"], r.PostFormValue("fresh") != "")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int{"queued": queued, "skipped": skipped})
}

// importerPause takes the selected titles off the queue (the page sends it with fetch and shows the answer).
func (p *Pages) importerPause(w http.ResponseWriter, r *http.Request, sid string) {
	if p.Importer == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int{"paused": p.Importer.Pause(r.PostForm["keys"])})
}

func (p *Pages) importerImportYAML(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	n, err := p.Importer.Wanted().ImportYAML(r.Context(), r.PostFormValue("yaml"))
	if err != nil {
		redirectErr(w, r, "/admin/importer/add", "Seznam se nepodařilo načíst: "+err.Error())
		return
	}
	redirectOK(w, r, "/admin/importer", "Načteno "+strconv.Itoa(n)+" položek")
}

func (p *Pages) importerExportYAML(w http.ResponseWriter, r *http.Request, sid string) {
	if p.Importer == nil {
		http.NotFound(w, r)
		return
	}
	text, err := p.Importer.Wanted().ExportYAML()
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="wanted.yaml"`)
	_, _ = w.Write([]byte(text))
}

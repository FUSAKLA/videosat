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
	Lang, Eps, Desc                   string
	Year, Age, MinMin                 string
	Dub                               bool
}

type importerData struct {
	adminBase
	Form    importerForm
	Editing bool
}

func formFromWanted(w importer.Wanted) importerForm {
	num := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	return importerForm{
		OldKey: w.Key(), Name: w.Name, Title: w.Title, Kind: w.Kind, Source: w.Source, Lang: w.Lang, Eps: w.Eps, Desc: w.Desc,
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
			Lang: strings.TrimSpace(r.PostFormValue("lang")), Desc: strings.TrimSpace(r.PostFormValue("desc")), Eps: strings.TrimSpace(r.PostFormValue("eps")),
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
	d := importerData{adminBase: p.base(r, sid, "Import titulů", "importer"), Form: importerForm{Kind: "film"}}
	if key := r.URL.Query().Get("edit"); key != "" {
		if wnt, ok := p.Importer.Wanted().Find(key); ok {
			d.Form, d.Editing = formFromWanted(wnt), true
		}
	}
	p.render(w, http.StatusOK, "admin_importer.html", d)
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
		redirectErr(w, r, "/admin/importer", msg)
		return
	}
	saved, err := p.Importer.Wanted().Save(r.Context(), r.PostFormValue("old_key"), wnt)
	if err != nil {
		redirectErr(w, r, "/admin/importer", err.Error())
		return
	}
	if r.PostFormValue("queue") != "" {
		p.Importer.Reprocess([]string{saved.Key()}, false)
	}
	redirectOK(w, r, "/admin/importer", "Uloženo")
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

func (p *Pages) importerImportYAML(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	n, err := p.Importer.Wanted().ImportYAML(r.Context(), r.PostFormValue("yaml"))
	if err != nil {
		redirectErr(w, r, "/admin/importer", "Seznam se nepodařilo načíst: "+err.Error())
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

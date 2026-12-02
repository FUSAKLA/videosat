package pages

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"videosat/internal/importer"
	"videosat/internal/importer/csfd"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/tmdb"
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
	// MadeTitle: the edited import made this title, and saving runs the import again without it
	MadeTitle string
	// CanDirectors: a TMDB key is set, so the directors can be looked up
	CanDirectors bool
	// Advanced: the tab with the detailed form and YAML (always on when an item is edited)
	Advanced bool
	// CanDownload: local videos are on, so the queue page has the tab of the downloads
	CanDownload bool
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
	if p.importer() != nil {
		return false
	}
	p.adminError(w, r, sid, http.StatusNotFound, "Import titulů je vypnutý (VIDEOSAT_IMPORT=false).")
	return true
}

func (p *Pages) importerPage(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	d := importerData{CanDownload: p.videosOn(), adminBase: p.base(r, sid, "Fronta", "importer"), Form: importerForm{Kind: "film"}, CanDirectors: p.importer().CanLookupDirectors()}
	p.render(w, http.StatusOK, "admin_importer.html", d)
}

// importerAddPage is the page for adding to the queue of imports (and for editing a title in it).
func (p *Pages) importerAddPage(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	d := importerData{adminBase: p.base(r, sid, "Přidat titul", "importer-add"), Form: importerForm{Kind: "film"}}
	if key := r.URL.Query().Get("edit"); key != "" {
		if wnt, ok := p.importer().WantedOf(key); ok {
			d.Form, d.Editing = formFromWanted(wnt), true
			d.MadeTitle = p.importer().MadeTitle(key)
		}
	}
	d.Advanced = d.Editing || r.URL.Query().Get("tab") == "advanced"
	p.render(w, http.StatusOK, "admin_importer_add.html", d)
}

func (p *Pages) importerState(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importer() == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(p.importer().Snapshot())
}

// importerLogJSON returns the importer log of a period for the queue page: ?since= RFC 3339 or "start" (since the importer started),
// ?level= the lowest level, ?q= a text to contain. At most logLimit lines, the newest.
func (p *Pages) importerLogJSON(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importer() == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	since := p.importer().Started()
	if v := q.Get("since"); v != "" && v != "start" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			http.Error(w, "since: RFC 3339", http.StatusBadRequest)
			return
		}
		since = t
	}
	level := q.Get("level")
	switch level {
	case importer.LevelDebug, importer.LevelInfo, importer.LevelWarn, importer.LevelError:
	default:
		level = importer.LevelInfo
	}
	lines := p.importer().LogSince(level, q.Get("q"), since, logLimit)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"lines": lines, "limit": logLimit})
}

// logLimit is how many lines of the log the queue page shows at most (the newest).
const logLimit = 3000

func (p *Pages) importerSave(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	wnt, msg := wantedFromForm(r)
	if msg != "" {
		redirectErr(w, r, "/admin/importer/add", msg)
		return
	}
	if _, err := p.importer().ReplaceImport(r.PostFormValue("old_key"), wnt); err != nil {
		if errors.Is(err, importer.ErrBusy) {
			redirectErr(w, r, "/admin/importer/add", "Titul se právě importuje, zkus to za chvíli.")
			return
		}
		redirectErr(w, r, "/admin/importer/add", err.Error())
		return
	}
	redirectOK(w, r, "/admin/importer", "Zařazeno do fronty")
}

// importerQuick queues an import for every line of the simple form. A line is the address of the
// title on TMDB (the best way: the name, kind, year and other names are then exact and the link to the source is kept) or just
// a name ("(seriál)" at the end marks a series).
func (p *Pages) importerQuick(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	text := r.PostFormValue("names")
	if strings.TrimSpace(text) == "" {
		redirectErr(w, r, "/admin/importer/add", "Vlož aspoň jeden odkaz nebo název.")
		return
	}
	var added int
	var failed []string
	for _, res := range p.importer().AddLines(r.Context(), text, true) {
		if res.Error != "" {
			failed = append(failed, linkProblem(res))
		} else {
			added++
		}
	}
	if len(failed) > 0 {
		msg := "Nepřidáno: " + strings.Join(failed, "; ")
		if added > 0 {
			msg = "Přidáno " + strconv.Itoa(added) + ". " + msg
		}
		redirectErr(w, r, "/admin/importer/add", msg)
		return
	}
	redirectOK(w, r, "/admin/importer", "Přidáno a zařazeno: "+strconv.Itoa(added))
}

// linkProblem says in Czech what is wrong with a line of the list; the lower layer returns English errors.
func linkProblem(r importer.LinkResult) string {
	switch {
	case errors.Is(r.Err, importer.ErrNoTMDB):
		return r.Line + ": chybí klíč k TMDB (VIDEOSAT_TMDB_KEY)"
	case errors.Is(r.Err, importer.ErrNotOnCSFD), errors.Is(r.Err, csfd.ErrNotPage):
		return r.Line + ": není to stránka filmu ani seriálu na csfd.cz"
	case errors.Is(r.Err, csfd.ErrNoData):
		return r.Line + ": stránku ČSFD se nepodařilo přečíst (možná se změnila)"
	case errors.Is(r.Err, tmdb.ErrNotRef):
		return r.Line + ": není to odkaz na film ani seriál na themoviedb.org"
	case errors.Is(r.Err, importer.ErrNotOnTMDB):
		return r.Line + ": na TMDB takový titul není"
	}
	return r.Error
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
	if do == "" {
		do = r.URL.Query().Get("do") // the quick actions of a row of the list
	}
	kinds := []string{do}
	switch do {
	case importer.TaskLinks, importer.TaskUpdate, importer.TaskReimport, importer.TaskSources:
	case importer.TaskImages, importer.TaskMetadata:
		kinds = []string{importer.TaskUpdate}
	case "prehraj": // the old button of the switch to prehraj.to
		kinds = []string{importer.TaskReimport}
	case "all": // refresh: the metadata, the images and the check of the links; nothing is replaced here (that is the explicit reimport)
		kinds = []string{importer.TaskUpdate, importer.TaskLinks}
	default:
		kinds = []string{importer.TaskLinks}
	}
	back := "/admin/titles"
	if q := r.PostFormValue("back"); strings.HasPrefix(q, "?") {
		back += q
	}
	if len(ids) == 1 && r.PostFormValue("back") == "" {
		back = "/admin/titles/" + strconv.FormatInt(ids[0], 10)
	}
	n, err := p.importer().EnqueueTasks(r.Context(), kinds, ids)
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	if n == 0 {
		redirectOK(w, r, back, "Tyto úlohy už ve frontě jsou")
		return
	}
	redirectOK(w, r, back, "Zařazeno úloh: "+strconv.Itoa(n)+". Průběh a případné chyby jsou ve Frontě.")
}

// importerTasksRetry queues tasks that failed (or need a look) again; importerTasksDismiss removes them from the list.
func (p *Pages) importerTasksRetry(w http.ResponseWriter, r *http.Request, sid string) {
	p.taskAction(w, r, p.importer().RetryTasks)
}

func (p *Pages) importerTasksDismiss(w http.ResponseWriter, r *http.Request, sid string) {
	p.taskAction(w, r, p.importer().DismissTasks)
}

// importerTasksTop moves the selected tasks that wait before the others (the page sends it with fetch).
// importerTasksDropKept deletes the episodes the selected reimports did not find again (the page sends it with fetch).
func (p *Pages) importerTasksDropKept(w http.ResponseWriter, r *http.Request, sid string) {
	p.taskAction(w, r, func(ids []string) int { return p.importer().DropKeptTasks(r.Context(), ids) })
}

func (p *Pages) importerTasksTop(w http.ResponseWriter, r *http.Request, sid string) {
	p.taskAction(w, r, p.importer().PrioritizeTasks)
}

// importerTasksPick is the owner's choice of a recording in the review of an import (the page sends it with fetch).
func (p *Pages) importerTasksPick(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importer() == nil {
		http.NotFound(w, r)
		return
	}
	err := p.importer().PickRecording(r.PostFormValue("id"), strings.TrimSpace(r.PostFormValue("url")), r.PostFormValue("episode"), r.PostFormValue("reject") != "")
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		msg := "Volbu nejde uložit."
		switch {
		case errors.Is(err, importer.ErrBusy):
			msg = "Titul se právě importuje, zkus to za chvíli."
		case errors.Is(err, importer.ErrBadEpisode):
			msg = "Díl zadej jako 1x05."
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]int{"n": 1})
}

// importerTasksAccept takes the selected tasks that need a look as fine ("Je to OK").
func (p *Pages) importerTasksAccept(w http.ResponseWriter, r *http.Request, sid string) {
	p.taskAction(w, r, p.importer().AcceptTasks)
}

// importerTasksDiscard gives the selected imports up ("Zahodit"): the titles they made are deleted with them.
func (p *Pages) importerTasksDiscard(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importer() == nil {
		http.NotFound(w, r)
		return
	}
	res, err := p.importer().DiscardTasks(r.Context(), r.PostForm["ids"])
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		slog.Warn("discarding imports", "err", err)
		w.WriteHeader(http.StatusInternalServerError)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"n": res.Removed, "deleted": res.Deleted, "kept": res.Kept})
}

func (p *Pages) taskAction(w http.ResponseWriter, r *http.Request, do func([]string) int) {
	if p.importer() == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int{"n": do(r.PostForm["ids"])})
}

func (p *Pages) importerDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	key := r.URL.Query().Get("key")
	wnt, ok := p.importer().WantedOf(key)
	if !ok {
		p.notFound(w, r, sid)
		return
	}
	p.confirm(w, r, sid, "Odebrat „"+wnt.DisplayName()+"“ z fronty? To, co už je v katalogu, zůstane.", "/admin/importer/delete", "/admin/importer", [2]string{"key", key})
}

func (p *Pages) importerDelete(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	if !p.importer().DismissImport(r.PostFormValue("key")) {
		redirectErr(w, r, "/admin/importer", "Položku nejde odebrat (neexistuje, nebo se právě importuje).")
		return
	}
	redirectOK(w, r, "/admin/importer", "Odebráno")
}

// importerTasksPause takes the selected tasks that wait for their turn off the queue (the page sends it with fetch).
func (p *Pages) importerTasksPause(w http.ResponseWriter, r *http.Request, sid string) {
	p.taskAction(w, r, p.importer().PauseTasks)
}

func (p *Pages) importerImportYAML(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importerOff(w, r, sid) {
		return
	}
	n, err := p.importer().ImportYAML(r.PostFormValue("yaml"))
	if err != nil {
		redirectErr(w, r, "/admin/importer/add", "Seznam se nepodařilo načíst: "+err.Error())
		return
	}
	redirectOK(w, r, "/admin/importer", "Načteno "+strconv.Itoa(n)+" položek")
}

func (p *Pages) importerExportYAML(w http.ResponseWriter, r *http.Request, sid string) {
	if p.importer() == nil {
		http.NotFound(w, r)
		return
	}
	text, err := p.importer().ExportYAML()
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="queue.yaml"`)
	_, _ = w.Write([]byte(text))
}

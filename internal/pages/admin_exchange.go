package pages

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"videosat/internal/catalog"
	"videosat/internal/exchange"
	"videosat/internal/importer"
)

const (
	// exchangeMaxBody is the largest catalog file that is uploaded (the file of a few hundred titles is under 1 MB).
	exchangeMaxBody = 64 << 20
	// exchangeKeep is how long an uploaded file waits for the confirmation; exchangeMaxPending how many wait at once.
	exchangeKeep       = 30 * time.Minute
	exchangeMaxPending = 4
)

// exchangeStore keeps the parsed files between the upload and the confirmation. They are in memory only: the opened links of an
// encrypted file are never written anywhere.
type exchangeStore struct {
	mu sync.Mutex
	m  map[string]*pendingImport
}

type pendingImport struct {
	file    *exchange.File
	name    string
	sid     string
	expires time.Time
}

func (s *exchangeStore) put(pi *pendingImport) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*pendingImport{}
	}
	now := time.Now()
	for k, v := range s.m {
		if now.After(v.expires) {
			delete(s.m, k)
		}
	}
	for len(s.m) >= exchangeMaxPending { // the oldest one gives way
		var oldest string
		for k, v := range s.m {
			if oldest == "" || v.expires.Before(s.m[oldest].expires) {
				oldest = k
			}
		}
		delete(s.m, oldest)
	}
	pi.expires = now.Add(exchangeKeep)
	s.m[token] = pi
	return token, nil
}

// get returns the file of the session with the token (nil when it is gone, expired, or of another session).
func (s *exchangeStore) get(token, sid string) *pendingImport {
	s.mu.Lock()
	defer s.mu.Unlock()
	pi := s.m[token]
	if pi == nil || pi.sid != sid || time.Now().After(pi.expires) {
		return nil
	}
	return pi
}

func (s *exchangeStore) drop(token string) {
	s.mu.Lock()
	delete(s.m, token)
	s.mu.Unlock()
}

func (p *Pages) mountExchange(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/data", p.guard(p.exchangePage))
	mux.HandleFunc("POST /admin/data/export", p.guard(p.exchangeExport))
	mux.HandleFunc("POST /admin/data/import", p.guardLimit(exchangeMaxBody, p.exchangeUpload))
	mux.HandleFunc("GET /admin/data/import/{token}", p.guard(p.exchangeReview))
	mux.HandleFunc("POST /admin/data/import/{token}", p.guard(p.exchangeApply))
}

type exchangePageData struct {
	adminBase
	Count int
}

func (p *Pages) exchangePage(w http.ResponseWriter, r *http.Request, sid string) {
	d := exchangePageData{adminBase: p.base(r, sid, "Export a import", "data"), Count: len(p.Catalog.Snapshot().List(catalog.Query{}))}
	p.render(w, http.StatusOK, "admin_exchange.html", d)
}

// exchangeExport sends the catalog as a file. The passphrase comes in the body of the POST, not in the address.
func (p *Pages) exchangeExport(w http.ResponseWriter, r *http.Request, sid string) {
	pass := r.PostFormValue("passphrase")
	if pass != r.PostFormValue("passphrase2") {
		redirectErr(w, r, "/admin/data", "Hesla se neshodují.")
		return
	}
	all, err := p.Store.LoadAll(r.Context())
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	var buf strings.Builder
	if err := exchange.Export(&buf, all, exchange.ExportOptions{Passphrase: pass}); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	name := "videosat-katalog-" + time.Now().Format("2006-01-02") + ".jsonl"
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(buf.String()))
}

// exchangeUpload reads the uploaded file and shows what importing it would do; nothing is written yet.
func (p *Pages) exchangeUpload(w http.ResponseWriter, r *http.Request, sid string) {
	file, hdr, err := r.FormFile("file")
	if err != nil {
		redirectErr(w, r, "/admin/data", "Vyber soubor k importu.")
		return
	}
	defer file.Close()
	parsed, err := exchange.Parse(file)
	if err != nil {
		if errors.Is(err, exchange.ErrFormat) {
			redirectErr(w, r, "/admin/data", "Tohle není export katalogu Videosat, nebo je z novější verze programu.")
			return
		}
		redirectErr(w, r, "/admin/data", "Soubor se nepodařilo přečíst: "+err.Error())
		return
	}
	if err := parsed.Decrypt(r.PostFormValue("passphrase")); err != nil {
		switch {
		case errors.Is(err, exchange.ErrNeedPassphrase):
			redirectErr(w, r, "/admin/data", "Odkazy v souboru jsou zašifrované. Zadej heslo, kterým byl soubor exportován.")
		case errors.Is(err, exchange.ErrPassphrase):
			redirectErr(w, r, "/admin/data", "Špatné heslo.")
		default:
			redirectErr(w, r, "/admin/data", "Soubor se nepodařilo otevřít: "+err.Error())
		}
		return
	}
	token, err := p.imports.put(&pendingImport{file: parsed, name: hdr.Filename, sid: sid})
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	http.Redirect(w, r, "/admin/data/import/"+token, http.StatusSeeOther)
}

type reviewChange struct {
	Where, Field, Old, New string
	Conflict               bool
}

type reviewItem struct {
	Index    int
	ID       int64 // the title in the catalog (0 for a new one)
	Name     string
	Type     string
	Added    int
	Problem  string
	Changes  []reviewChange
	Conflict int
}

type exchangeReviewData struct {
	adminBase
	Token, FileName string
	Total           int
	News            []reviewItem
	Same            int
	Fills           []reviewItem
	Conflicts       []reviewItem
	Locked          []reviewItem
	Invalid         []reviewItem
	NewEpisodes     int
	CanRefresh      bool
	Nothing         bool // there is nothing to import
}

var fieldLabels = map[string]string{
	"name": "Název", "original_name": "Původní název", "description": "Popis", "year": "Rok", "age_min": "Věk od",
	"audio_lang": "Jazyk zvuku", "is_dubbed": "Dabing", "locked": "Zamčeno", "subtitle_langs": "Titulky", "runtime_min": "Délka (min)",
	"resolution": "Rozlišení", "csfd_percent": "ČSFD %", "csfd_url": "ČSFD odkaz", "tmdb_id": "TMDB", "tmdb_percent": "TMDB %",
	"director": "Režie", "country": "Země", "collections": "Kolekce", "tags": "Štítky", "url": "Zdroj",
	"season": "Nová řada", "episode": "Nový díl",
}

func changeWhere(c exchange.Change) string {
	switch {
	case c.Episode > 0:
		return strconv.Itoa(c.Season) + ". řada, díl " + strconv.Itoa(c.Episode)
	case c.Season > 0:
		return strconv.Itoa(c.Season) + ". řada"
	}
	return ""
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func reviewOf(it exchange.Item) reviewItem {
	ri := reviewItem{Index: it.Index, Name: it.Title.Name, Type: typeLabel(it.Title.Type), Added: it.Added, Problem: it.Problem, Conflict: it.Conflicts()}
	if it.Existing != nil {
		ri.ID = it.Existing.ID
	}
	for _, c := range it.Changes {
		label := fieldLabels[c.Field]
		if label == "" {
			label = c.Field
		}
		newVal := c.New
		if c.Field == "season" {
			newVal = newVal + " dílů"
		}
		ri.Changes = append(ri.Changes, reviewChange{Where: changeWhere(c), Field: label, Old: clip(c.Old, 300), New: clip(newVal, 300), Conflict: c.Conflict})
	}
	return ri
}

func (p *Pages) exchangePlan(r *http.Request, pi *pendingImport) (*exchange.Plan, error) {
	all, err := p.Store.LoadAll(r.Context())
	if err != nil {
		return nil, err
	}
	return exchange.BuildPlan(pi.file, all), nil
}

func (p *Pages) exchangeReview(w http.ResponseWriter, r *http.Request, sid string) {
	token := r.PathValue("token")
	pi := p.imports.get(token, sid)
	if pi == nil {
		redirectErr(w, r, "/admin/data", "Nahraný soubor už neplatí (vypršel čas nebo se server restartoval). Nahraj ho znovu.")
		return
	}
	plan, err := p.exchangePlan(r, pi)
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	d := exchangeReviewData{adminBase: p.base(r, sid, "Import katalogu", "data"), Token: token, FileName: pi.name, Total: len(plan.Items), CanRefresh: p.importer() != nil}
	for _, it := range plan.Items {
		switch it.Status {
		case exchange.StatusNew:
			d.News = append(d.News, reviewOf(it))
			d.NewEpisodes += it.Added
		case exchange.StatusSame:
			d.Same++
		case exchange.StatusFill:
			d.Fills = append(d.Fills, reviewOf(it))
			d.NewEpisodes += it.Added
		case exchange.StatusConflict:
			d.Conflicts = append(d.Conflicts, reviewOf(it))
			d.NewEpisodes += it.Added
		case exchange.StatusLocked:
			d.Locked = append(d.Locked, reviewOf(it))
		case exchange.StatusInvalid:
			d.Invalid = append(d.Invalid, reviewOf(it))
		}
	}
	d.Nothing = len(d.News)+len(d.Fills)+len(d.Conflicts)+len(d.Locked) == 0
	p.render(w, http.StatusOK, "admin_exchange_review.html", d)
}

// exchangeApply writes the file: the plan is made again from the catalog as it is now, with the choices of the owner.
func (p *Pages) exchangeApply(w http.ResponseWriter, r *http.Request, sid string) {
	token := r.PathValue("token")
	pi := p.imports.get(token, sid)
	if pi == nil {
		redirectErr(w, r, "/admin/data", "Nahraný soubor už neplatí (vypršel čas nebo se server restartoval). Nahraj ho znovu.")
		return
	}
	plan, err := p.exchangePlan(r, pi)
	if err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	choices := map[int]exchange.Choice{}
	for k, v := range r.PostForm {
		if idx, ok := strings.CutPrefix(k, "choice-"); ok && len(v) > 0 && v[0] == "theirs" {
			if i, err := strconv.Atoi(idx); err == nil {
				choices[i] = exchange.Theirs
			}
		}
	}
	res, err := plan.Apply(r.Context(), p.Store, choices)
	if err != nil {
		fe, _, gen := fieldErrors(err)
		if len(fe) == 0 && gen == "" {
			p.serverError(w, r, sid, err)
			return
		}
		msg := gen
		for k, v := range fe {
			msg = k + ": " + v
		}
		redirectErr(w, r, "/admin/data/import/"+token, "Import se nepovedl, nic se nezměnilo. "+msg)
		return
	}
	p.imports.drop(token)
	if !p.reloadOrFail(w, r, sid) {
		return
	}
	msg := fmt.Sprintf("Importováno: nových titulů %d, upravených %d, přeskočených %d, přidaných dílů %d.", res.Created, res.Updated, res.Skipped, res.Episodes)
	if r.PostFormValue("refresh") == "1" && p.importer() != nil && len(res.TitleIDs) > 0 {
		n, err := p.importer().EnqueueTasks(r.Context(), []string{importer.TaskUpdate}, res.TitleIDs)
		if err != nil {
			p.Log.Error("admin: queueing the update after an import", "error", err)
			msg += " Aktualizaci se nepodařilo zařadit, spusť ji ručně v Titulech."
		} else {
			msg += " Aktualizace zařazena do Fronty: " + strconv.Itoa(n) + "."
		}
	}
	redirectOK(w, r, "/admin/titles", msg)
}

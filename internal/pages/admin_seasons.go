package pages

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"videosat/internal/db"
	"videosat/internal/model"
)

func redirectErr(w http.ResponseWriter, r *http.Request, to, msg string) {
	frag := ""
	if i := strings.Index(to, "#"); i >= 0 {
		to, frag = to[:i], to[i:]
	}
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	http.Redirect(w, r, to+sep+"err="+url.QueryEscape(msg)+frag, http.StatusSeeOther)
}

func titleURL(titleID, seasonID int64) string {
	u := "/admin/titles/" + itoa(titleID)
	if seasonID != 0 {
		u += "#season-" + itoa(seasonID)
	}
	return u
}

// writeResult unifies finishing a write: an error → back with a message, otherwise reload and confirmation.
func (p *Pages) writeResult(w http.ResponseWriter, r *http.Request, sid string, err error, back, okMsg string) {
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			p.notFound(w, r, sid)
			return
		}
		fe, _, gen := fieldErrors(err)
		if len(fe) == 0 && gen == "" {
			p.serverError(w, r, sid, err)
			return
		}
		msg := gen
		for k, v := range fe {
			msg = k + ": " + v
		}
		redirectErr(w, r, back, msg)
		return
	}
	if p.reloadOrFail(w, r, sid) {
		redirectOK(w, r, back, okMsg)
	}
}

func (p *Pages) seasonAdd(w http.ResponseWriter, r *http.Request, sid string) {
	titleID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	fields := map[string]string{}
	in := model.SeasonInput{Number: parseInt(r.PostFormValue("number"), "number", fields), Name: opt(r.PostFormValue("name"))}
	if len(fields) > 0 {
		redirectErr(w, r, titleURL(titleID, 0), "řada: číslo musí být celé číslo")
		return
	}
	seasonID, err := p.Store.AddSeason(r.Context(), titleID, in)
	p.writeResult(w, r, sid, err, titleURL(titleID, seasonID), "Řada přidána")
}

func (p *Pages) seasonUpdate(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	cur, titleID, err := p.Store.GetSeason(r.Context(), id)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	in := cur.Input()
	fields := map[string]string{}
	if n := parseInt(r.PostFormValue("number"), "number", fields); n != nil {
		in.Number = n
	}
	in.Name = opt(r.PostFormValue("name"))
	if len(fields) > 0 {
		redirectErr(w, r, titleURL(titleID, id), "řada: číslo musí být celé číslo")
		return
	}
	p.writeResult(w, r, sid, p.Store.UpdateSeason(r.Context(), id, in), titleURL(titleID, id), "Uloženo")
}

func (p *Pages) seasonDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	se, titleID, err := p.Store.GetSeason(r.Context(), id)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	p.confirm(w, r, sid, "Opravdu smazat "+strconv.Itoa(se.Number)+". řadu včetně všech epizod?", "/admin/seasons/"+itoa(id)+"/delete", titleURL(titleID, id))
}

func (p *Pages) seasonDelete(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_, titleID, err := p.Store.GetSeason(r.Context(), id)
	if err == nil {
		err = p.Store.DeleteSeason(r.Context(), id)
	}
	p.writeResult(w, r, sid, err, titleURL(titleID, 0), "Smazáno")
}

func (p *Pages) episodeUpdate(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	titleID, seasonID, err := p.Store.EpisodeOwner(r.Context(), id)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	cur, err := p.Store.GetEpisode(r.Context(), id)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	in := cur.Input()
	fields := map[string]string{}
	in.Name = opt(r.PostFormValue("name"))
	in.URL = r.PostFormValue("url")
	in.RuntimeMin = parseInt(r.PostFormValue("runtime_min"), "runtime_min", fields)
	in.PosterFile = opt(r.PostFormValue("poster_file"))
	in.PreviewFile = opt(r.PostFormValue("preview_file"))
	if len(fields) > 0 {
		redirectErr(w, r, titleURL(titleID, seasonID), "délka epizody musí být celé číslo")
		return
	}
	n := cur.Number
	switch r.PostFormValue("action") {
	case "up":
		n--
	case "down":
		n++
	}
	in.Number = &n
	p.writeResult(w, r, sid, p.Store.UpdateEpisode(r.Context(), id, in), titleURL(titleID, seasonID), "Uloženo")
}

func (p *Pages) episodeDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	titleID, seasonID, err := p.Store.EpisodeOwner(r.Context(), id)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	ep, err := p.Store.GetEpisode(r.Context(), id)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	p.confirm(w, r, sid, "Opravdu smazat epizodu "+strconv.Itoa(ep.Number)+"?", "/admin/episodes/"+itoa(id)+"/delete", titleURL(titleID, seasonID))
}

func (p *Pages) episodeDelete(w http.ResponseWriter, r *http.Request, sid string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	titleID, seasonID, err := p.Store.EpisodeOwner(r.Context(), id)
	if err == nil {
		err = p.Store.DeleteEpisode(r.Context(), id)
	}
	p.writeResult(w, r, sid, err, titleURL(titleID, seasonID), "Smazáno")
}

// ---- bulk episode insert ----

type bulkLine struct {
	Line    int
	Raw     string
	Episode model.EpisodeInput
	Status  string // ok | dup-db | dup-input | error
	Message string
	Href    string // link to the existing title on a duplicate in the database
	sendIdx int
}

// parseBulk reads lines of the form `url` or `url ; name ; duration` (empty lines are skipped).
func parseBulk(text string) []*bulkLine {
	var out []*bulkLine
	seen := map[string]bool{}
	for i, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		l := &bulkLine{Line: i + 1, Raw: raw, Status: "ok", sendIdx: -1}
		parts := strings.Split(raw, ";")
		l.Episode.URL = strings.TrimSpace(parts[0])
		if len(parts) > 1 {
			l.Episode.Name = opt(strings.TrimSpace(parts[1]))
		}
		if len(parts) > 2 {
			v := strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(parts[2])), "min"))
			n, err := strconv.Atoi(v)
			if err != nil {
				l.Status, l.Message = "error", "délka musí být číslo minut"
			} else {
				l.Episode.RuntimeMin = &n
			}
		}
		if len(parts) > 3 {
			l.Status, l.Message = "error", "řádek má víc než 3 části oddělené středníkem"
		}
		if l.Status == "ok" {
			if seen[l.Episode.URL] {
				l.Status, l.Message = "dup-input", "duplicita v zadání"
			}
			seen[l.Episode.URL] = true
		}
		out = append(out, l)
	}
	return out
}

type bulkPageData struct {
	adminBase
	SeasonID int64
	TitleID  int64
	Lines    string
	Rows     []*bulkLine
	CanSave  bool
	Issues   bool
}

// bulkPreview goes through the lines as a trial (dry run) and marks each of them.
func (p *Pages) bulkPreview(r *http.Request, seasonID int64, rows []*bulkLine) error {
	var send []model.EpisodeInput
	for _, l := range rows {
		if l.Status == "ok" {
			l.sendIdx = len(send)
			send = append(send, l.Episode)
		}
	}
	if len(send) == 0 {
		return nil
	}
	res, err := p.Store.AddEpisodes(r.Context(), seasonID, send, false, true)
	if err != nil {
		return err
	}
	byIdx := map[int]*bulkLine{}
	for _, l := range rows {
		if l.sendIdx >= 0 {
			byIdx[l.sendIdx] = l
		}
	}
	for _, c := range res.Conflicts {
		if l := byIdx[c.Index]; l != nil {
			l.Status, l.Message, l.Href = "dup-db", "duplicita v databázi: "+c.Existing.Name, "/admin/titles/"+itoa(c.Existing.TitleID)
		}
	}
	for _, e := range res.Errors {
		if l := byIdx[e.Index]; l != nil {
			l.Status, l.Message = "error", e.Field+": "+e.Message
		}
	}
	return nil
}

func (p *Pages) episodesBulk(w http.ResponseWriter, r *http.Request, sid string) {
	seasonID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_, titleID, err := p.Store.GetSeason(r.Context(), seasonID)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	text := r.PostFormValue("lines")
	rows := parseBulk(text)
	if len(rows) == 0 {
		redirectErr(w, r, titleURL(titleID, seasonID), "hromadné vložení: nezadal jsi žádné řádky")
		return
	}
	step := r.PostFormValue("step")
	if step == "save" || step == "skip" {
		var send []model.EpisodeInput
		for _, l := range rows {
			if l.Status == "ok" {
				send = append(send, l.Episode)
			}
		}
		// a duplicate in the input and invalid lines block "Save all"; "Skip duplicates" skips only the duplicates
		blocked := false
		for _, l := range rows {
			if l.Status == "error" || (l.Status == "dup-input" && step == "save") {
				blocked = true
			}
		}
		if !blocked {
			res, err := p.Store.AddEpisodes(r.Context(), seasonID, send, step == "skip", false)
			var bulk *db.BulkError
			if err == nil {
				if p.reloadOrFail(w, r, sid) {
					redirectOK(w, r, titleURL(titleID, seasonID), "Přidáno epizod: "+strconv.Itoa(len(res.Created)))
				}
				return
			}
			if !errors.As(err, &bulk) {
				p.writeResult(w, r, sid, err, titleURL(titleID, seasonID), "")
				return
			}
		}
	}
	if err := p.bulkPreview(r, seasonID, rows); err != nil {
		p.serverError(w, r, sid, err)
		return
	}
	d := bulkPageData{adminBase: p.base(r, sid, "Hromadné vložení epizod", "titles"), SeasonID: seasonID, TitleID: titleID, Lines: text, Rows: rows, CanSave: true}
	for _, l := range rows {
		if l.Status != "ok" {
			d.Issues = true
		}
	}
	if step == "save" || step == "skip" {
		d.Error = "Nic nebylo uloženo, oprav označené řádky nebo přeskoč duplicity."
	}
	p.render(w, http.StatusOK, "admin_bulk.html", d)
}

// episodesSave saves all the episodes of a season from one form (fields name_<id>, runtime_<id>, url_<id>, poster_<id>,
// preview_<id> for every id in "ep"). action is "save", or "up:<id>" / "down:<id>", which saves and then moves that episode.
// The episodes are written one by one; on the first error the earlier ones stay saved and the message says which one failed.
func (p *Pages) episodesSave(w http.ResponseWriter, r *http.Request, sid string) {
	seasonID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_, titleID, err := p.Store.GetSeason(r.Context(), seasonID)
	if err != nil {
		p.writeResult(w, r, sid, err, "/admin/titles", "")
		return
	}
	back := titleURL(titleID, seasonID)
	move, moveID := 0, int64(0)
	if verb, idStr, ok := strings.Cut(r.PostFormValue("action"), ":"); ok {
		moveID, _ = strconv.ParseInt(idStr, 10, 64)
		switch verb {
		case "up":
			move = -1
		case "down":
			move = 1
		}
	}
	for _, idStr := range r.PostForm["ep"] {
		id, _ := strconv.ParseInt(idStr, 10, 64)
		_, owner, err := p.Store.EpisodeOwner(r.Context(), id)
		if err != nil || owner != seasonID {
			p.writeResult(w, r, sid, db.ErrNotFound, back, "")
			return
		}
		cur, err := p.Store.GetEpisode(r.Context(), id)
		if err != nil {
			p.writeResult(w, r, sid, err, back, "")
			return
		}
		in := cur.Input()
		fields := map[string]string{}
		in.Name = opt(r.PostFormValue("name_" + idStr))
		in.URL = r.PostFormValue("url_" + idStr)
		in.RuntimeMin = parseInt(r.PostFormValue("runtime_"+idStr), "runtime_min", fields)
		in.PosterFile = opt(r.PostFormValue("poster_" + idStr))
		in.PreviewFile = opt(r.PostFormValue("preview_" + idStr))
		if len(fields) > 0 {
			redirectErr(w, r, back, strconv.Itoa(cur.Number)+". epizoda: délka musí být celé číslo")
			return
		}
		in.Number = &cur.Number
		if err := p.Store.UpdateEpisode(r.Context(), id, in); err != nil {
			fe, _, gen := fieldErrors(err)
			if len(fe) == 0 && gen == "" {
				p.serverError(w, r, sid, err)
				return
			}
			msg := gen
			for k, v := range fe {
				msg = k + ": " + v
			}
			redirectErr(w, r, back, strconv.Itoa(cur.Number)+". epizoda: "+msg+" (dřívější epizody jsou uložené)")
			return
		}
	}
	if move != 0 {
		// the move comes last, so that the renumbering does not meet a half-saved season
		if _, owner, err := p.Store.EpisodeOwner(r.Context(), moveID); err != nil || owner != seasonID {
			p.writeResult(w, r, sid, db.ErrNotFound, back, "")
			return
		}
		// swap with the neighbour in the displayed order (the numbers may have gaps after a deletion)
		ids := r.PostForm["ep"]
		at := -1
		for i, v := range ids {
			if v == strconv.FormatInt(moveID, 10) {
				at = i
			}
		}
		if at < 0 || at+move < 0 || at+move >= len(ids) {
			redirectOK(w, r, back, "Uloženo")
			return
		}
		neighbour, _ := strconv.ParseInt(ids[at+move], 10, 64)
		other, err := p.Store.GetEpisode(r.Context(), neighbour)
		var cur *model.Episode
		if err == nil {
			cur, err = p.Store.GetEpisode(r.Context(), moveID)
		}
		if err == nil {
			in := cur.Input()
			n := other.Number
			in.Number = &n
			err = p.Store.UpdateEpisode(r.Context(), moveID, in)
		}
		p.writeResult(w, r, sid, err, back, "Uloženo")
		return
	}
	p.writeResult(w, r, sid, nil, back, "Uloženo")
}

package pages

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"videosat/internal/db"
	"videosat/internal/videodl"
)

// downloadsOff reports (and answers) that the local videos are switched off.
func (p *Pages) downloadsOff(w http.ResponseWriter, r *http.Request, back string) bool {
	if p.videosOn() {
		return false
	}
	redirectErr(w, r, back, "Stahování videí je vypnuté. Zapne se v Nastavení (složka na disku a Ukládat videa).")
	return true
}

// storageOff reports (and answers) that there is no directory with stored videos.
func (p *Pages) storageOff(w http.ResponseWriter, r *http.Request, back string) bool {
	if p.videosStored() {
		return false
	}
	redirectErr(w, r, back, "Složka pro uložená videa není nastavená nebo neexistuje (Nastavení).")
	return true
}

// adminBack returns a safe address inside the administration to come back to.
func adminBack(r *http.Request, def string) string {
	if b := r.PostFormValue("back"); strings.HasPrefix(b, "/admin/") {
		return b
	}
	if b := r.URL.Query().Get("back"); strings.HasPrefix(b, "/admin/") {
		return b
	}
	return def
}

func formTitleIDs(r *http.Request) []int64 {
	var ids []int64
	for _, v := range r.PostForm["title"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

type downloadRow struct {
	TitleID   int64
	Name      string // title, with the episode for a series
	Status    string
	StatusCz  string
	Percent   int
	Size      string
	Eta       string // the time this video needs (what is left of it), empty when not known
	Error     string
	CanRetry  bool
	CanCancel bool
}

type downloadsPageData struct {
	adminBase
	CanDownload bool
	Rows        []downloadRow
	Used, Cap   string
	Free        string
	Running     bool   // something is being downloaded (the page refreshes itself)
	Speed       string // current download speed, empty when not known yet
	Left        string // what is left to download in the whole queue
	LeftCount   int    // videos in the queue (running and waiting)
	LeftEta     string // estimate for the whole queue
	Unsized     int    // queued videos whose size is not known yet (not in the estimate)
}

// eta is the time the bytes need at the speed ("" when the speed is not known).
func eta(bytes, speed int64) string {
	if speed <= 0 || bytes <= 0 {
		return ""
	}
	secs := bytes / speed
	switch {
	case secs < 60:
		return "méně než minuta"
	case secs < 3600:
		return fmt.Sprintf("~%d min", (secs+30)/60)
	case secs < 48*3600:
		m := (secs + 30) / 60
		return fmt.Sprintf("~%d h %d min", m/60, m%60)
	}
	h := (secs + 1800) / 3600
	return fmt.Sprintf("~%d d %d h", h/24, h%24)
}

var statusCz = map[string]string{db.LocalQueued: "čeká", db.LocalDownloading: "stahuje se", db.LocalDone: "hotovo", db.LocalFailed: "chyba"}

func (p *Pages) downloadsPage(w http.ResponseWriter, r *http.Request, sid string) {
	d := downloadsPageData{adminBase: p.base(r, sid, "Fronta", "importer"), CanDownload: p.videosOn()}
	if p.videosOn() {
		rows, err := p.Store.ListAllLocal(r.Context())
		if err != nil {
			p.serverError(w, r, sid, err)
			return
		}
		speed := p.Videos.Speed()
		if speed > 0 {
			d.Speed = kb(speed) + "/s"
		}
		var left int64
		for _, lv := range rows {
			row := downloadRow{TitleID: lv.TitleID, Name: lv.TitleName, Status: lv.Status, StatusCz: statusCz[lv.Status], Error: lv.Error,
				CanRetry: lv.Status == db.LocalFailed, CanCancel: lv.Status == db.LocalQueued || lv.Status == db.LocalFailed || lv.Status == db.LocalDownloading}
			if lv.Label != "" {
				row.Name += " – " + lv.Label
			}
			switch {
			case lv.Status == db.LocalDone:
				row.Size = kb(lv.Bytes)
			case lv.Status == db.LocalDownloading && lv.Total > 0:
				row.Percent = int(100 * lv.Bytes / lv.Total)
				row.Size = kb(lv.Bytes) + " z " + kb(lv.Total)
			case lv.Total > 0:
				row.Size = kb(lv.Total)
			}
			if lv.Status == db.LocalQueued || lv.Status == db.LocalDownloading {
				d.LeftCount++
				if lv.Total > 0 {
					left += lv.Total - lv.Bytes
					row.Eta = eta(lv.Total-lv.Bytes, speed)
				} else {
					d.Unsized++
				}
			}
			d.Running = d.Running || lv.Status == db.LocalDownloading
			d.Rows = append(d.Rows, row)
		}
		if d.LeftCount > 0 {
			d.Left = kb(left)
			d.LeftEta = eta(left, speed)
		}
		used, err := p.Store.LocalBytes(r.Context())
		if err != nil {
			p.serverError(w, r, sid, err)
			return
		}
		d.Used = kb(used)
		if max := p.Videos.Settings().MaxBytes; max > 0 {
			d.Cap = kb(max)
		}
		if free, err := videodl.FreeBytes(p.Videos.Dir()); err == nil {
			d.Free = kb(free)
		}
	}
	p.render(w, http.StatusOK, "admin_downloads.html", d)
}

// downloadsStart queues the videos of the selected titles (it also queues the failed ones again).
func (p *Pages) downloadsStart(w http.ResponseWriter, r *http.Request, sid string) {
	back := adminBack(r, "/admin/downloads")
	if p.downloadsOff(w, r, back) {
		return
	}
	n := 0
	for _, id := range formTitleIDs(r) {
		if err := p.Store.SetDownload(r.Context(), id, true); err != nil && err != db.ErrNotFound {
			p.serverError(w, r, sid, err)
			return
		} else if err == nil {
			n++
		}
	}
	p.Videos.Wake()
	redirectOK(w, r, back, "Zařazeno ke stažení: "+strconv.Itoa(n))
}

// downloadsStop drops the waiting and failed videos of the selected titles; the stored ones stay.
func (p *Pages) downloadsStop(w http.ResponseWriter, r *http.Request, sid string) {
	back := adminBack(r, "/admin/downloads")
	if p.downloadsOff(w, r, back) {
		return
	}
	for _, id := range formTitleIDs(r) {
		if err := p.Store.SetDownload(r.Context(), id, false); err != nil && err != db.ErrNotFound {
			p.serverError(w, r, sid, err)
			return
		}
	}
	redirectOK(w, r, back, "Stahování zrušeno (uložená videa zůstala)")
}

// downloadsDeleteConfirm asks before the stored files of one title (?title=) or of all titles are deleted.
func (p *Pages) downloadsDeleteConfirm(w http.ResponseWriter, r *http.Request, sid string) {
	back := adminBack(r, "/admin/downloads")
	if p.storageOff(w, r, back) {
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("title"), 10, 64)
	msg := "Opravdu smazat všechna uložená videa? Odkazy na originály zůstanou, videa půjdou stáhnout znovu."
	var hidden [][2]string
	if id != 0 {
		it := p.Catalog.Snapshot().Get(id)
		if it == nil {
			p.notFound(w, r, sid)
			return
		}
		msg = "Opravdu smazat uložená videa titulu „" + it.Name + "“? Odkazy na originály zůstanou."
		hidden = append(hidden, [2]string{"title", strconv.FormatInt(id, 10)})
	}
	hidden = append(hidden, [2]string{"back", back})
	p.confirm(w, r, sid, msg, "/admin/downloads/delete", back, hidden...)
}

func (p *Pages) downloadsDelete(w http.ResponseWriter, r *http.Request, sid string) {
	back := adminBack(r, "/admin/downloads")
	if p.storageOff(w, r, back) {
		return
	}
	var files []string
	if ids := formTitleIDs(r); len(ids) > 0 {
		for _, id := range ids {
			if err := p.Store.SetDownload(r.Context(), id, false); err != nil && err != db.ErrNotFound {
				p.serverError(w, r, sid, err)
				return
			}
			f, err := p.Store.DeleteLocal(r.Context(), id)
			if err != nil {
				p.serverError(w, r, sid, err)
				return
			}
			files = append(files, f...)
		}
	} else {
		f, err := p.Store.DeleteAllLocal(r.Context())
		if err != nil {
			p.serverError(w, r, sid, err)
			return
		}
		files = f
	}
	if err := p.Videos.Remove(files); err != nil {
		p.Log.Warn("removing the video files", "error", err)
	}
	redirectOK(w, r, back, "Uložená videa smazána")
}

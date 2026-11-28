package pages

import (
	"net/http"
	"strconv"
	"strings"

	"videosat/internal/catalog"
	"videosat/internal/model"
)

// titlesBack is where a bulk action on the list of titles returns to (the query of the list is kept).
func titlesBack(r *http.Request) string {
	back := "/admin/titles"
	if q := r.PostFormValue("back"); strings.HasPrefix(q, "?") {
		back += q
	}
	return back
}

// collectionAdd puts the titles ticked in the list of titles into a collection.
func (p *Pages) collectionAdd(w http.ResponseWriter, r *http.Request, sid string) {
	var ids []int64
	for _, v := range r.PostForm["title"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	name := strings.TrimSpace(r.PostFormValue("collection"))
	back := titlesBack(r)
	switch {
	case len(ids) == 0:
		redirectErr(w, r, back, "Zaškrtni aspoň jeden titul.")
	case name == "":
		redirectErr(w, r, back, "Napiš název kolekce.")
	default:
		p.writeResult(w, r, sid, p.Store.AddToCollection(r.Context(), ids, name), back, "Přidáno do kolekce „"+name+"“: "+strconv.Itoa(len(ids)))
	}
}

// collectionRemove takes one title out of a collection (the × on its badge).
func (p *Pages) collectionRemove(w http.ResponseWriter, r *http.Request, sid string) {
	idText, name, _ := strings.Cut(r.PostFormValue("remove"), "|")
	id, _ := strconv.ParseInt(idText, 10, 64)
	p.writeResult(w, r, sid, p.Store.RemoveFromCollection(r.Context(), id, name), titlesBack(r), "Vyřazeno z kolekce „"+name+"“")
}

// tagAdd puts a tag (new or existing) on the titles ticked in the list of titles.
func (p *Pages) tagAdd(w http.ResponseWriter, r *http.Request, sid string) {
	var ids []int64
	for _, v := range r.PostForm["title"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	name := strings.TrimSpace(r.PostFormValue("tag"))
	back := titlesBack(r)
	switch {
	case len(ids) == 0:
		redirectErr(w, r, back, "Zaškrtni aspoň jeden titul.")
	case name == "":
		redirectErr(w, r, back, "Napiš název štítku.")
	default:
		p.writeResult(w, r, sid, p.Store.AddTagToTitles(r.Context(), ids, name), back, "Štítek „"+model.NormalizeTag(name)+"“ přidán: "+strconv.Itoa(len(ids)))
	}
}

// tagRemove takes one tag off one title (the × on its badge).
func (p *Pages) tagRemove(w http.ResponseWriter, r *http.Request, sid string) {
	idText, name, _ := strings.Cut(r.PostFormValue("remove"), "|")
	id, _ := strconv.ParseInt(idText, 10, 64)
	p.writeResult(w, r, sid, p.Store.RemoveTagFromTitle(r.Context(), id, name), titlesBack(r), "Štítek „"+name+"“ odebrán")
}

type renameData struct {
	adminBase
	Kind, Name, Label string
	Count             int
}

// renamePage asks for the new name of a tag or a collection (the pencil on its badge); it is renamed for all titles.
func (p *Pages) renamePage(w http.ResponseWriter, r *http.Request, sid string) {
	kind, name := r.URL.Query().Get("kind"), r.URL.Query().Get("name")
	d := renameData{adminBase: p.base(r, sid, "Přejmenovat", "titles"), Kind: kind, Name: name}
	snap := p.Catalog.Snapshot()
	switch kind {
	case "tag":
		d.Label = "štítek"
		for _, f := range snap.Facets(catalog.Query{}).Tags {
			if f.Value == name {
				d.Count = f.Count
			}
		}
	case "collection":
		d.Label = "kolekci"
		d.Count = len(snap.List(catalog.Query{Collection: name}))
	default:
		p.notFound(w, r, sid)
		return
	}
	p.render(w, http.StatusOK, "admin_rename.html", d)
}

func (p *Pages) renameDo(w http.ResponseWriter, r *http.Request, sid string) {
	kind, from, to := r.PostFormValue("kind"), r.PostFormValue("from"), r.PostFormValue("name")
	var err error
	switch kind {
	case "tag":
		err = p.Store.RenameTagByName(r.Context(), from, to)
	case "collection":
		err = p.Store.RenameCollection(r.Context(), from, to)
	default:
		p.notFound(w, r, sid)
		return
	}
	p.writeResult(w, r, sid, err, "/admin/titles", "Přejmenováno na „"+strings.TrimSpace(to)+"“")
}

type bulkData struct {
	adminBase
	Do, Back string
	IDs      []int64
	Names    []string
}

// bulkPage asks for the name of the tag or the collection to put the ticked titles into.
func (p *Pages) bulkPage(w http.ResponseWriter, r *http.Request, sid string) {
	do := r.PostFormValue("do")
	d := bulkData{adminBase: p.base(r, sid, "Akce", "titles"), Do: do, Back: r.PostFormValue("back")}
	for _, v := range r.PostForm["title"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			d.IDs = append(d.IDs, id)
		}
	}
	if len(d.IDs) == 0 {
		redirectErr(w, r, titlesBack(r), "Zaškrtni aspoň jeden titul.")
		return
	}
	snap := p.Catalog.Snapshot()
	switch do {
	case "delete":
		hidden := make([][2]string, 0, len(d.IDs)+1)
		for _, id := range d.IDs {
			hidden = append(hidden, [2]string{"title", itoa(id)})
		}
		p.confirm(w, r, sid, "Opravdu smazat "+itoa(int64(len(d.IDs)))+" vybraných titulů včetně řad a epizod? Nejde to vrátit.", "/admin/titles/delete", titlesBack(r), hidden...)
		return
	case "progress":
		hidden := make([][2]string, 0, len(d.IDs))
		for _, id := range d.IDs {
			hidden = append(hidden, [2]string{"title", itoa(id)})
		}
		p.confirm(w, r, sid, "Vynulovat rozkoukanost "+itoa(int64(len(d.IDs)))+" vybraných titulů? Zapomene se, kde jsi skončil a které díly jsi viděl (počet přehrání zůstane).", "/admin/titles/reset-progress", titlesBack(r), hidden...)
		return
	case "tag":
		for _, f := range snap.Facets(catalog.Query{}).Tags {
			d.Names = append(d.Names, f.Value)
		}
	case "collection":
		d.Names = snap.Collections()
	default:
		p.notFound(w, r, sid)
		return
	}
	p.render(w, http.StatusOK, "admin_bulk_pick.html", d)
}

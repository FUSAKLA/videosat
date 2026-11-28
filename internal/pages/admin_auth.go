package pages

import (
	"errors"
	"net/http"
	"strconv"

	"videosat/internal/auth"
)

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

type loginPageData struct {
	adminBase
	Message string
}

func (p *Pages) loginPage(w http.ResponseWriter, r *http.Request) {
	if p.Auth.Open() {
		http.Redirect(w, r, "/admin/titles", http.StatusSeeOther)
		return
	}
	if p.Auth.SetupNeeded() {
		http.Redirect(w, r, "/admin/setup", http.StatusSeeOther)
		return
	}
	if p.Auth.Check(r) == auth.Session {
		http.Redirect(w, r, "/admin/titles", http.StatusSeeOther)
		return
	}
	p.render(w, http.StatusOK, "admin_login.html", loginPageData{adminBase: adminBase{Title: "Přihlášení", Theme: p.Catalog.Settings().Theme}})
}

func (p *Pages) loginSubmit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Neplatný požadavek.", http.StatusBadRequest)
		return
	}
	id, err := p.Auth.Login(auth.ClientIP(r), r.PostFormValue("pin"))
	switch {
	case err == nil:
		http.SetCookie(w, auth.Secure(p.Auth.Cookie(id), r))
		http.Redirect(w, r, "/admin/titles", http.StatusSeeOther)
	case errors.Is(err, auth.ErrRateLimited):
		p.render(w, http.StatusTooManyRequests, "admin_login.html", loginPageData{adminBase: adminBase{Title: "Přihlášení", Theme: p.Catalog.Settings().Theme}, Message: "Příliš mnoho pokusů, zkus to později"})
	case errors.Is(err, auth.ErrBadPIN):
		p.render(w, http.StatusUnauthorized, "admin_login.html", loginPageData{adminBase: adminBase{Title: "Přihlášení", Theme: p.Catalog.Settings().Theme}, Message: "Nesprávný PIN"})
	default:
		p.Log.Error("login", "error", err)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
	}
}

func (p *Pages) logout(w http.ResponseWriter, r *http.Request, sid string) {
	p.Auth.Logout(sid)
	http.SetCookie(w, auth.Secure(auth.ClearCookie(), r))
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

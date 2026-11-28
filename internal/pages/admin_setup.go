package pages

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"videosat/internal/auth"
	"videosat/internal/db"
)

type setupPageData struct {
	adminBase
	Message string
	PINMin  int
}

func (p *Pages) setupData(msg string) setupPageData {
	return setupPageData{adminBase: adminBase{Title: "První spuštění", Theme: p.Catalog.Settings().Theme}, Message: msg, PINMin: auth.MinPINLen}
}

// setupPage is the first visit of a new installation: it asks for the PIN of the administration. It exists only while no PIN is set.
func (p *Pages) setupPage(w http.ResponseWriter, r *http.Request) {
	if !p.Auth.SetupNeeded() {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	p.render(w, http.StatusOK, "admin_setup.html", p.setupData(""))
}

// sameOrigin tells whether a request that changes something comes from a page of this server. The setup needs no cookie, so
// SameSite cannot protect it: without this check a page of another site could post the form to a fresh installation and choose its
// PIN. A browser sends Origin with a cross-site POST (it is "null" from a sandboxed page, which is refused too); a tool such as
// curl sends neither header and is let through.
func sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
	}
	return r.Header.Get("Sec-Fetch-Site") != "cross-site"
}

// claimSetup saves the first PIN and only then makes it the PIN of the administration, one caller at a time: a failed save leaves
// the setup open for another try, and the PIN that was saved is the one that is used.
func (p *Pages) claimSetup(ctx context.Context, hash string) error {
	p.setupMu.Lock()
	defer p.setupMu.Unlock()
	if !p.Auth.SetupNeeded() {
		return auth.ErrAlreadySetup
	}
	if err := p.Store.SetSetting(ctx, db.SettingPINHash, hash); err != nil {
		return err
	}
	return p.Auth.Setup(hash)
}

// setupSubmit sets the first PIN (the first caller wins), logs in and, when there is no API token, generates one and shows it once.
func (p *Pages) setupSubmit(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "Požadavek nepřišel z této stránky.", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Neplatný požadavek.", http.StatusBadRequest)
		return
	}
	if !p.Auth.SetupNeeded() {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	pin := r.PostFormValue("pin")
	if pin != r.PostFormValue("again") {
		p.render(w, http.StatusBadRequest, "admin_setup.html", p.setupData("PIN a jeho zopakování se liší."))
		return
	}
	h, err := auth.HashPIN(pin)
	if errors.Is(err, auth.ErrWeakPIN) {
		p.render(w, http.StatusBadRequest, "admin_setup.html", p.setupData(err.Error()+"."))
		return
	} else if err != nil {
		p.Log.Error("setup", "error", err)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
		return
	}
	if err := p.claimSetup(r.Context(), h); errors.Is(err, auth.ErrAlreadySetup) {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther) // someone was faster
		return
	} else if err != nil {
		p.Log.Error("setup: saving the PIN", "error", err)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
		return
	}
	id, err := p.Auth.Login(auth.ClientIP(r), pin)
	if err != nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, auth.Secure(p.Auth.Cookie(id), r))
	if p.Auth.HasToken() {
		http.Redirect(w, r, "/admin/titles", http.StatusSeeOther)
		return
	}
	tok, err := auth.NewToken()
	if err == nil {
		err = p.Store.SetSetting(r.Context(), db.SettingTokenHash, auth.HashToken(tok))
	}
	if err != nil {
		p.Log.Error("setup: the token", "error", err)
		http.Redirect(w, r, "/admin/settings/pristup", http.StatusSeeOther)
		return
	}
	p.Auth.SetTokenHash(auth.HashToken(tok))
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, http.StatusOK, "admin_token.html", tokenPageData{adminBase: p.base(r, id, "Nový API token", "settings"), Token: tok})
}

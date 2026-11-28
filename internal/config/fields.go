package config

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Field is one setting that the administration edits. The value of the environment (or the default) is the default;
// what is saved in the database wins. Hot settings can be applied while the server runs, the others after a restart.
type Field struct {
	Key   string // the key in the settings table
	Group string
	Label string
	Hint  string
	Kind  string // text | bool | int | mb (megabytes, may be fractional) | gb | sec | min | day
	Sub   string // a heading inside the group (several fields about one thing)
	Unit  string // shown inside the field: s, min, dny, MB, GB, px
	Hot   bool
	Get   func(*Config) string
	Set   func(*Config, string) error
}

func intIn(s string, lo, hi int64) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("musí být celé číslo od %d do %d", lo, hi)
	}
	return n, nil
}

func floatIn(s string, lo, hi float64) (float64, error) {
	f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", "."), 64)
	if err != nil || f < lo || f > hi {
		return 0, fmt.Errorf("musí být číslo od %g do %g", lo, hi)
	}
	return f, nil
}

func fmtFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func boolField(key, group, label, hint string, hot bool, get func(*Config) *bool) Field {
	return Field{Key: key, Group: group, Label: label, Hint: hint, Kind: "bool", Hot: hot,
		Get: func(c *Config) string { return strconv.FormatBool(*get(c)) },
		Set: func(c *Config, v string) error {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return errors.New("musí být ano nebo ne")
			}
			*get(c) = b
			return nil
		}}
}

func intField(key, group, label, hint string, hot bool, lo, hi int64, get func(*Config) *int) Field {
	return Field{Key: key, Group: group, Label: label, Hint: hint, Kind: "int", Hot: hot,
		Get: func(c *Config) string { return strconv.Itoa(*get(c)) },
		Set: func(c *Config, v string) error {
			n, err := intIn(v, lo, hi)
			if err != nil {
				return err
			}
			*get(c) = int(n)
			return nil
		}}
}

// sizeField is a size stored in bytes and edited in megabytes (kind mb) or gigabytes (kind gb).
func sizeField(key, group, label, hint, kind string, hot bool, lo, hi float64, get func(*Config) *int64) Field {
	unit := float64(1 << 20)
	if kind == "gb" {
		unit = float64(1 << 30)
	}
	return Field{Key: key, Group: group, Label: label, Hint: hint, Kind: kind, Hot: hot,
		Get: func(c *Config) string { return fmtFloat(float64(*get(c)) / unit) },
		Set: func(c *Config, v string) error {
			f, err := floatIn(v, lo, hi)
			if err != nil {
				return err
			}
			*get(c) = int64(f * unit)
			return nil
		}}
}

// durField is a duration edited in seconds (kind sec), minutes (min) or days (day).
func durField(key, group, label, hint, kind string, hot bool, lo, hi float64, get func(*Config) *time.Duration) Field {
	unit := map[string]time.Duration{"sec": time.Second, "min": time.Minute, "day": 24 * time.Hour}[kind]
	return Field{Key: key, Group: group, Label: label, Hint: hint, Kind: kind, Hot: hot,
		Get: func(c *Config) string { return fmtFloat(float64(*get(c)) / float64(unit)) },
		Set: func(c *Config, v string) error {
			f, err := floatIn(v, lo, hi)
			if err != nil {
				return err
			}
			*get(c) = time.Duration(f * float64(unit))
			return nil
		}}
}

// subs puts some fields under a heading of their own inside the group, with a shorter label.
var subs = map[string][2]string{
	"import_prehraj_delay_s":      {"Pauzy mezi dotazy", "Přehraj.to"},
	"import_dafilms_delay_s":      {"Pauzy mezi dotazy", "DAFilms"},
	"import_workers":              {"Souběžné úlohy", "Stahování obrázků a zápis"},
	"tasks_import_workers":        {"Souběžné úlohy", "Import titulů"},
	"tasks_images_workers":        {"Souběžné úlohy", "Aktualizace obrázků"},
	"tasks_metadata_workers":      {"Souběžné úlohy", "Aktualizace metadat (TMDB)"},
	"tasks_links_workers":         {"Souběžné úlohy", "Kontrola odkazů"},
	"tasks_prehraj_workers":       {"Souběžné úlohy", "Hledání na přehraj.to"},
	"link_check_days":             {"Kontrola odkazů", "Jak často se spustí sama"},
	"max_poster_bytes":            {"Plakát", "Největší soubor"},
	"max_poster_px":               {"Plakát", "Delší strana"},
	"max_preview_bytes":           {"GIF náhled", "Největší soubor"},
	"max_preview_px":              {"GIF náhled", "Delší strana"},
	"max_background_bytes":        {"Pozadí", "Největší soubor po zmenšení"},
	"max_background_px":           {"Pozadí", "Delší strana"},
	"max_background_upload_bytes": {"Pozadí", "Největší nahraný soubor"},
}

var unitByKind = map[string]string{"sec": "s", "min": "min", "day": "dny", "mb": "MB", "gb": "GB"}

var reUnitSuffix = regexp.MustCompile(`\s*\((s|min|dny|MB|GB|px)\)$`)

// Fields lists the settings of the administration in the order they are shown.
func Fields() []Field {
	fs := fieldList()
	for i := range fs {
		f := &fs[i]
		f.Hint = strings.TrimSpace(strings.ReplaceAll(f.Hint, "Změna po restartu.", "")) // the administration asks before such a change
		f.Label = reUnitSuffix.ReplaceAllString(f.Label, "")
		f.Unit = unitByKind[f.Kind]
		if strings.HasSuffix(f.Key, "_px") {
			f.Unit = "px"
		}
		if s, ok := subs[f.Key]; ok {
			f.Sub, f.Label = s[0], s[1]
		}
	}
	return groupBySub(fs)
}

// groupBySub keeps the order of the groups and, inside a group, puts the fields without a heading first and then every
// heading with all its fields together (in the order the headings first appear).
func groupBySub(fs []Field) []Field {
	var out []Field
	for i := 0; i < len(fs); {
		j := i
		for j < len(fs) && fs[j].Group == fs[i].Group {
			j++
		}
		group := fs[i:j]
		var order []string
		for _, f := range group {
			if f.Sub != "" && !containsStr(order, f.Sub) {
				order = append(order, f.Sub)
			}
		}
		for _, f := range group {
			if f.Sub == "" {
				out = append(out, f)
			}
		}
		for _, s := range order {
			for _, f := range group {
				if f.Sub == s {
					out = append(out, f)
				}
			}
		}
		i = j
	}
	return out
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func fieldList() []Field {
	const (
		gServer = "Server"
		gImport = "Importér"
		gImages = "Obrázky"
		gVideo  = "Videa"
		gLogin  = "Přihlášení"
	)
	return []Field{
		{Key: "addr", Group: gServer, Label: "Adresa a port serveru", Hint: "Například :8080 nebo 127.0.0.1:8080.", Kind: "text",
			Get: func(c *Config) string { return c.Addr },
			Set: func(c *Config, v string) error {
				v = strings.TrimSpace(v)
				if _, port, err := net.SplitHostPort(v); err != nil {
					return errors.New("tvar host:port, například :8080")
				} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
					return errors.New("port musí být 1 až 65535")
				}
				c.Addr = v
				return nil
			}},
		{Key: "tls_addr", Group: gServer, Label: "Adresa a port pro https", Hint: "Například :443. Poslouchá se jen tehdy, když je https zapnuté (certifikát); adresa výše zůstává pro obyčejný http. Porty 80 a 443 potřebují právo (u služby CAP_NET_BIND_SERVICE). Změna po restartu.", Kind: "text",
			Get: func(c *Config) string { return c.TLSAddr },
			Set: func(c *Config, v string) error {
				v = strings.TrimSpace(v)
				if _, port, err := net.SplitHostPort(v); err != nil {
					return errors.New("tvar host:port, například :443")
				} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
					return errors.New("port musí být 1 až 65535")
				}
				c.TLSAddr = v
				return nil
			}},
		{Key: "tls_cert", Group: gServer, Label: "Certifikát pro https (soubor)", Hint: "Cesta k souboru s certifikátem (PEM). S certifikátem i klíčem server mluví https a prohlížeč jde nainstalovat jako aplikaci bez adresního řádku. Změna po restartu.", Kind: "text",
			Get: func(c *Config) string { return c.TLSCert },
			Set: func(c *Config, v string) error { c.TLSCert = strings.TrimSpace(v); return nil }},
		{Key: "tls_key", Group: gServer, Label: "Klíč k certifikátu (soubor)", Hint: "Cesta k souboru se soukromým klíčem (PEM). Změna po restartu.", Kind: "text",
			Get: func(c *Config) string { return c.TLSKey },
			Set: func(c *Config, v string) error { c.TLSKey = strings.TrimSpace(v); return nil }},
		boolField("tls_self_signed", gServer, "Vlastní certifikát pro https (vytvoří se sám)", "Server si v datové složce vytvoří samopodepsaný certifikát a mluví https. Prohlížeč mu sám nevěří: na každém zařízení ho jednou potvrď nebo nainstaluj (stáhneš ho z /admin/certificate.crt). Nepoužije se, když je zadaný certifikát výše. Změna po restartu.", false, func(c *Config) *bool { return &c.TLSSelfSigned }),
		{Key: "tls_hosts", Group: gServer, Label: "Jména a adresy ve vlastním certifikátu", Hint: "Čárkou oddělená jména a IP adresy, na kterých server otevíráš (např. videosat.example.lan, 192.168.1.50). Prázdné = jméno stroje a jeho adresy. Změna po restartu.", Kind: "text",
			Get: func(c *Config) string { return c.TLSHosts },
			Set: func(c *Config, v string) error { c.TLSHosts = strings.TrimSpace(v); return nil }},
		durField("http_header_timeout_s", gServer, "Čas na hlavičky požadavku (s)", "", "sec", false, 1, 600, func(c *Config) *time.Duration { return &c.HTTPHeaderTimeout }),
		durField("http_read_timeout_s", gServer, "Čas na přečtení požadavku (s)", "Nahrávání velkých souborů z pomalé sítě potřebuje víc.", "sec", false, 1, 3600, func(c *Config) *time.Duration { return &c.HTTPReadTimeout }),
		durField("http_write_timeout_s", gServer, "Čas na odeslání odpovědi (s)", "Uložená videa se posílají bez tohoto limitu.", "sec", false, 1, 3600, func(c *Config) *time.Duration { return &c.HTTPWriteTimeout }),
		durField("http_idle_timeout_s", gServer, "Nečinné spojení (s)", "", "sec", false, 1, 3600, func(c *Config) *time.Duration { return &c.HTTPIdleTimeout }),

		boolField("import", gImport, "Importér a fronta úloh zapnuté", "Zapíná importér a Frontu: import a reimport titulů, aktualizace metadat a obrázků a kontrolu odkazů. Bez něj jde katalog jen prohlížet a upravovat ručně. Vypnutí platí hned; zapnout hned jde jen tehdy, když server naběhl se zapnutým importérem, jinak po restartu.", true, func(c *Config) *bool { return &c.ImportEnabled }),
		intField("tasks_import_workers", gImport, "Souběžné importy titulů", "Kolik titulů se zpracovává zároveň (hledání, obrázky, zápis do katalogu). Hledání na přehraj.to samo jde jedno po druhém kvůli limitu dotazů. Změna po restartu.", false, 1, 16, func(c *Config) *int { return &c.TaskWorkersImport }),
		durField("import_prehraj_delay_s", gImport, "Pauza mezi dotazy na přehraj.to (s)", "Limit služby (asi 5 dotazů za minutu) se hlídá navíc.", "sec", false, 0.1, 600, func(c *Config) *time.Duration { return &c.PrehrajDelay }),
		durField("import_dafilms_delay_s", gImport, "Pauza mezi dotazy na DAFilms (s)", "", "sec", false, 0.1, 600, func(c *Config) *time.Duration { return &c.DAFilmsDelay }),
		intField("import_workers", gImport, "Souběžné stahování obrázků při importu", "Kolik obrázků se při importu stahuje a zapisuje najednou; na Pi 3 stačí 2. Změna po restartu.", false, 1, 16, func(c *Config) *int { return &c.ImportWorkers }),
		durField("catalog_refresh_s", gImport, "Jak často importér znovu čte katalog (s)", "Importér si drží kopii katalogu, aby poznal, co v něm už je (a nezaložil titul podruhé) a k čemu patří položky ve Frontě. Změna po restartu.", "sec", false, 1, 3600, func(c *Config) *time.Duration { return &c.CatalogRefresh }),

		durField("link_check_days", gImport, "Jak často se samy kontrolují odkazy (dny)", "Jednou za tuhle dobu se zařadí kontrola odkazů všech titulů a dílů a nefunkční jdou do Fronty ke kontrole i s důvodem. 0 = nikdy sama. Když byl server delší dobu vypnutý, kontrola se zařadí brzy po spuštění. Změna po restartu.", "day", false, 0, 365, func(c *Config) *time.Duration { return &c.LinkCheckEvery }),
		intField("tasks_images_workers", gImport, "Souběžné úlohy: aktualizace titulů", "Kolik aktualizací (metadata z ČSFD a TMDB, obrázky) běží zároveň. Změna po restartu.", false, 1, 16, func(c *Config) *int { return &c.TaskWorkersImages }),
		intField("tasks_links_workers", gImport, "Souběžné úlohy: kontrola odkazů", "Přehraj.to a DAFilms mají limit dotazů, proto výchozí 1.", false, 1, 16, func(c *Config) *int { return &c.TaskWorkersLinks }),
		sizeField("max_poster_bytes", gImages, "Plakát: největší soubor (MB)", "", "mb", false, 0.1, 200, func(c *Config) *int64 { return &c.MaxPosterBytes }),
		intField("max_poster_px", gImages, "Plakát: delší strana (px)", "", false, 100, 10000, func(c *Config) *int { return &c.MaxPosterPx }),
		sizeField("max_preview_bytes", gImages, "GIF náhled: největší soubor (MB)", "", "mb", false, 0.1, 200, func(c *Config) *int64 { return &c.MaxPreviewBytes }),
		intField("max_preview_px", gImages, "GIF náhled: delší strana (px)", "", false, 50, 4000, func(c *Config) *int { return &c.MaxPreviewPx }),
		sizeField("max_background_bytes", gImages, "Pozadí: největší soubor po zmenšení (MB)", "", "mb", false, 0.1, 200, func(c *Config) *int64 { return &c.MaxBackgroundBytes }),
		intField("max_background_px", gImages, "Pozadí: delší strana (px)", "", false, 100, 10000, func(c *Config) *int { return &c.MaxBackgroundPx }),
		sizeField("max_background_upload_bytes", gImages, "Pozadí: největší nahraný soubor (MB)", "Server ho zmenší na limity výše.", "mb", false, 0.1, 500, func(c *Config) *int64 { return &c.MaxBackgroundUploadBytes }),

		boolField("pause_on_play", gVideo, "Při přehrávání pozastavit import a stahování", "Šetří slabý procesor a síť a nespotřebuje limit dotazů na přehraj.to, když se video rozjíždí.", true, func(c *Config) *bool { return &c.PauseOnPlay }),
		sizeField("video_max_gb", gVideo, "Strop místa pro uložená videa (GB)", "0 = omezuje jen volné místo na disku.", "gb", true, 0, 100000, func(c *Config) *int64 { return &c.VideoMaxBytes }),
		sizeField("video_reserve_gb", gVideo, "Rezerva volného místa na disku (GB)", "Stahování se zastaví, kdyby disk klesl pod ni.", "gb", true, 0, 100000, func(c *Config) *int64 { return &c.VideoReserveBytes }),
		durField("video_pause_s", gVideo, "Pauza mezi stahovanými videi (s)", "", "sec", true, 0, 3600, func(c *Config) *time.Duration { return &c.VideoPause }),

		intField("login_max_failures", gLogin, "Chybných pokusů o přihlášení", "Z jedné adresy za dobu níže, pak se přihlášení zablokuje.", true, 1, 1000, func(c *Config) *int { return &c.LoginMaxFailures }),
		durField("login_window_min", gLogin, "Doba počítání pokusů (min)", "", "min", true, 1, 10080, func(c *Config) *time.Duration { return &c.LoginWindow }),
		durField("session_days", gLogin, "Jak dlouho platí přihlášení (dny)", "", "day", true, 0.01, 3650, func(c *Config) *time.Duration { return &c.SessionTTL }),
	}
}

// Overlay applies the saved values onto the configuration; get returns a saved value and whether there is one.
// A wrong saved value is skipped and reported, the rest still applies.
func Overlay(c *Config, get func(key string) (string, bool, error)) error {
	var errs []error
	for _, f := range Fields() {
		v, ok, err := get(f.Key)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := f.Set(c, v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Key, err))
		}
	}
	return errors.Join(errs...)
}

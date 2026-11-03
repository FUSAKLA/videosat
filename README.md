# Katalog

Malá domácí aplikace: katalog filmů, seriálů a videí (název, metadata, obrázek, odkaz na originální web). Video vždy přehrává originální web (přehraj.to, DAFilms…) po kliknutí na odkaz.

**Co je:** jedna binárka v Go + SQLite + složka s médii. Stránky (katalog pro projektor, administrace) se renderují na serveru, klientský JS je jen hover náhled, našeptávač a posun dlouhých názvů. REST API pro agenta.
**Konfigurace:** téměř všechno se nastavuje v administraci (Nastavení) nebo přes API (`/api/v1/config`); proměnné prostředí jsou jen výchozí hodnoty a PIN s tokenem se nastaví při prvním spuštění. **Co není:** proxy a stahování videí ve výchozím stavu. Volitelně (`KATALOG_VIDEO_DIR`) jde u vybraných titulů uložit video z přehraj.to na disk Pi a přehrát ho vlastním přehrávačem, viz [docs/local-video.md](docs/local-video.md). Hledání a doplňování obsahu dělá importér a agent (viz [SKILLS.md](SKILLS.md)). Odchozí HTTP požadavky dělá jen importér titulů (viz Import titulů).

Návrh je v [DESIGN.md](DESIGN.md), důvody rozhodnutí v [DECISIONS.md](DECISIONS.md), jak katalog plnit agentem v [SKILLS.md](SKILLS.md).

## Spuštění lokálně (Linux amd64)

Potřeba: Go (viz `go.mod`), bez CGO.

```bash
make run       # server na http://localhost:8080, lokální videa se ukládají do dev-data/video (klíč k TMDB: řádek KATALOG_TMDB_KEY=... v souboru .env.local, ten je v .gitignore)
make test      # go vet, gofmt, go test
```

- Katalog: <http://localhost:8080/> (hledání s našeptávačem, filtry včetně štítků, přepínač Dlaždice / Seznam, ⚙ vpravo nahoře vede do administrace)
- Administrace: <http://localhost:8080/admin/> (vývojový PIN `123456`)
- Diagnostika prohlížeče projektoru: <http://localhost:8080/diag.html>
- OpenAPI: <http://localhost:8080/api/v1/openapi.yaml>
- Vývojový token pro API: viz `Makefile` (`KATALOG_API_TOKEN`)
- Kouřový test běžícího serveru: `deploy/smoke.sh`

## Konfigurace

| Proměnná | Výchozí | Význam |
|---|---|---|
| `KATALOG_ADDR` | `:8080` | adresa a port |
| `KATALOG_DATA_DIR` | `/var/lib/katalog` | `catalog.db`, `media/`, `incoming/` |
| `KATALOG_ADMIN_PIN` | (povinné) | PIN pro administraci, doporučeno 6 až 8 číslic |
| `KATALOG_API_TOKEN` | (povinné) | token pro agenta, min. 32 znaků |
| `KATALOG_MAX_POSTER_BYTES` / `_PX` | 1 MB / 1200 | hlavní obrázek (větší se při nahrání zmenší) |
| `KATALOG_MAX_PREVIEW_BYTES` / `_PX` | 1,5 MB / 480 | GIF náhled |
| `KATALOG_MAX_BACKGROUND_BYTES` / `_PX` | 2 MB / 1920 | pozadí katalogu (výsledná velikost) |
| `KATALOG_MAX_BACKGROUND_UPLOAD_BYTES` | 20 MB | největší nahrávaný soubor pozadí; server ho zmenší na limity výše |
| `KATALOG_IMPORT` | `true` | zapne import titulů (seznam „co chceme“, hledání na DAFilms a přehraj.to, doplnění katalogu); data v `<data>/import/` |
| `KATALOG_TMDB_KEY` | (prázdné) | klíč k themoviedb.org (API klíč nebo read access token); importér pak doplňuje režii a v administraci Tituly je v menu „…“ akce „Aktualizovat metadata“ |
| `KATALOG_STREAM` | `true` | ▶ u titulů z přehraj.to otevře vlastní přehrávač katalogu, který video pustí přímo z přehraj.to (server jen přečte stránku nahrávky); když to nevyjde, otevře se originál. U seriálu jsou v přehrávači tlačítka Předchozí a Další a další díl naváže sám; `false` ho vypne a ▶ pak vede na originál. Výchozí hodnota, v administraci (Nastavení → Videa) jde přepnout za běhu |
| `KATALOG_VIDEO_DIR` | (prázdné) | výchozí složka (externí disk) pro lokálně uložená videa; stahování se tím zapne. Jde změnit za běhu v administraci (Nastavení → Videa) a uložené nastavení má přednost (viz [docs/local-video.md](docs/local-video.md)) |
| `KATALOG_VIDEO_MAX_GB` | (bez stropu) | strop místa pro uložená videa v GB |

Bez PINu a tokenu se server nespustí. Příkazy: `katalog serve | backup <soubor> | version`.

## Build a nasazení na Raspberry Pi 3B (Raspberry Pi OS Lite, 64bitový)

```bash
make build-arm64                # dist/katalog-arm64 (CGO_ENABLED=0 GOARCH=arm64), to nasazuje make deploy
make build                      # volitelně pro 32bitový systém: dist/katalog-armv7 (GOARCH=arm GOARM=7)
make deploy HOST=pi@<IP>        # nahraje, restartuje, při selhání vrátí předchozí verzi
make test-on-pi HOST=pi@<IP>    # testy přeložené pro arm64 spustí na Pi
```

První instalace na Pi:

1. Ověř SQLite na zařízení: `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o spike ./cmd/spike`, zkopíruj na Pi a spusť `./spike` (čekej `SPIKE OK`).
2. Uživatel a složky: `sudo useradd -r -s /usr/sbin/nologin katalog && sudo mkdir -p /var/lib/katalog /var/backups/katalog && sudo chown katalog: /var/lib/katalog /var/backups/katalog`.
3. Konfigurace: `deploy/katalog.env.example` → `/etc/katalog.env` (`chmod 600`), nastav PIN a token (`openssl rand -hex 24`).
4. Binárka do `/usr/local/bin/katalog`, soubory z `deploy/` do `/etc/systemd/system/`, pak `sudo systemctl enable --now katalog katalog-backup.timer`.
5. V routeru rezervuj Pi pevnou IP. Na projektoru ulož záložku `http://<IP>:8080/` (`katalog.local` v prohlížeči projektoru nemusí fungovat).

Služba běží s `GOMEMLIMIT=200MiB`, jako uživatel `katalog` a s omezeným zápisem jen do `/var/lib/katalog`.

## Záloha a obnova

- Databáze: denní záloha časovačem `katalog-backup.timer` do `/var/backups/katalog` (14 dní). Ručně: `katalog backup <soubor>` (cílový soubor nesmí existovat) nebo v administraci Nastavení → Stáhnout zálohu.
- Média: `rsync -av katalog@<IP>:/var/lib/katalog/media/ ./media-backup/` z notebooku.
- Obnova: zastav službu, vrať `catalog.db` a `media/`, spusť službu. Před migrací schématu vzniká kopie `catalog.db.bak-<verze>`.

## Příklady API

```bash
export KATALOG_URL=http://localhost:8080 KATALOG_API_TOKEN=dev-token-dev-token-dev-token-dev-token
kat() { curl -sS -H "Authorization: Bearer $KATALOG_API_TOKEN" "$@"; }

curl -s "$KATALOG_URL/api/v1/titles?type=film&dur=short&sort=-csfd"        # čtení je bez přihlášení
kat -X POST -H 'Content-Type: application/json' "$KATALOG_URL/api/v1/titles" \
  -d '{"type":"film","name":"Film","url":"https://example.org/f","runtime_min":84,"tags":["pohádky"]}'
kat -X POST -H 'Content-Type: application/json' "$KATALOG_URL/api/v1/seasons/1/episodes?skip_duplicates=true" \
  -d '{"episodes":[{"name":"Díl 1","url":"https://example.org/e1","runtime_min":11}]}'
kat -F kind=poster -F file=@poster.jpg "$KATALOG_URL/api/v1/media"          # nahrání obrázku
kat -X POST "$KATALOG_URL/api/v1/media/import"                               # import ze složky incoming/
```

Podrobný postup pro agenta včetně hledání na DAFilms a přehraj.to je v [SKILLS.md](SKILLS.md).

## Bezpečnost

Aplikace patří **jen do domácí sítě**. Žádné TLS: PIN, token i cookie putují po LAN nešifrovaně, nevystavuj ji na internet. Čtení (katalog, `GET` API) je bez přihlášení. Zápis vyžaduje PIN (cookie + CSRF token ve formulářích) nebo Bearer token. Přihlášení je omezeno na 5 neúspěšných pokusů za 15 minut z jedné IP. Stránky nemají inline skripty ani styly (CSP `default-src 'self'`).

## Diagnostika projektoru

Otevři `http://<IP>:8080/diag.html` v prohlížeči projektoru (není nikde linkovaná). Ukáže stisky kláves, pohyb a rychlost kurzoru, podporu funkcí prohlížeče, úložiště, rolování, GIF a test velikosti cílů. Výsledky vyfoť, podle nich se ladí hodnoty v `internal/pages/pages.go`.

## Struktura

```
cmd/katalog/        serve | backup | version
cmd/spike/          ověření SQLite na cílové platformě
internal/config     konfigurace z prostředí
internal/db         SQLite, migrace, repozitář
internal/model      typy, validace, pásma délky
internal/catalog    paměťový snímek: filtry, facety, řazení, hledání
internal/api        REST API, route table, openapi.yaml
internal/pages      HTML stránky a šablony (katalog, administrace)
internal/media      nahrávání a import obrázků
internal/auth       PIN, session, token, CSRF, rate limit
internal/importer   import titulů z DAFilms a přehraj.to
web/                statické soubory (CSS, preview.js, diagnostika), součást binárky
deploy/            systemd, nasazení (deploy.sh), kouřový test (smoke.sh)
```

## Import titulů

Administrace má stránku **Fronta** (`/admin/importer`): seznam toho, co chceme mít v katalogu (film nebo seriál, další názvy, rok, štítky, dabing, …). Server každou položku najde na DAFilms (sekce Junior) a pak na přehraj.to, stáhne obrázky, ze snímků záznamu složí GIF náhled a doplní katalog. Kolekce se spravují v seznamu **Tituly**: zaškrtni tituly a „Přidat vybrané do kolekce“; kolekce je v řádku fialový odznak s ×, kterým titul z kolekce vyřadíš. Titul může být ve více kolekcích. Přidávání a úprava položek je na samostatné záložce **Přidat** (`/admin/importer/add`): jedno textové pole, do kterého vložíš **odkazy na filmy a seriály na csfd.cz nebo themoviedb.org** (jeden na řádek; TMDB potřebuje `KATALOG_TMDB_KEY`): z odkazu se vezme druh, název, rok a další názvy a odkaz se u položky uchová jako zdroj. ČSFD navíc dá anotaci, hodnocení, u seriálu počty dílů v řadách a názvy dílů, a titul propojí s ČSFD. ČSFD nemá API: server čte HTML stránky filmu (a stránky řad), vždy jen tu, na kterou odkazuješ, s pauzou a pod vlastním názvem; vyhledávání na ČSFD se nepoužívá (zakazuje ho `robots.txt`). Obyčejný název (seriál označ na konci „(seriál)“) jde taky, ale hledá hůř. Záložka „Podrobně“ má podrobné nastavení a YAML. Stránka Import ukazuje frontu a u každé položky, co v katalogu už je a co chybí (plakát, preview, délka, díly). U seriálu z odkazu na ČSFD nebo TMDB zná i očekávaný počet dílů, takže ukáže „34 z 69“ a co přesně chybí (např. „díly 2 z 13 (chybí 1x3-13)“); když má přehraj.to jen část dílů, zůstane položka v „Chybí něco“ a opakované zpracování doplní jen to, co přibylo, a umí vybrané položky zpracovat znovu. Seznam se dá plnit i přes API:

```bash
kat -X POST -H 'Content-Type: application/json' "$KATALOG_URL/api/v1/wanted" \
    -d '{"link": "https://www.themoviedb.org/movie/8392-tonari-no-totoro", "dub": true}'   # nebo ručně: {"name": "Můj soused Totoro", "kind": "film", "year": 1988}
kat "$KATALOG_URL/api/v1/tmdb/search?q=totoro"         # návrhy z TMDB s adresou, kterou vložit jako link
kat "$KATALOG_URL/api/v1/wanted"                       # co je ve frontě (čeká, běží, selhalo); hotové zmizí
kat -X POST "$KATALOG_URL/api/v1/wanted/process"      # zařadí znovu to, co selhalo nebo chce kontrolu
```

**Aktualizace vybraných titulů:** v seznamu **Tituly** zaškrtni tituly a v menu „…“ vyber akci (i ve formuláři jednoho titulu): „Zkontrolovat odkazy“ (nefunkční jen vypíše, nic nemaže), „Aktualizovat obrázky“ (znovu stáhne malé obrázky a náhledy z větších snímků a s `KATALOG_TMDB_KEY` nahradí malý plakát titulu ostrým z TMDB) „Aktualizovat metadata“ (doplní chybějící režii z TMDB a u seriálů názvy dílů, které mají jen „Díl N“, zbytek z názvu souboru nebo stejný název jako desítky jiných: nejdřív z ČSFD, je-li titul na ni odkázaný, pak z TMDB, a z TMDB jen když sedí délka dílu; skutečné názvy se nikdy nepřepisují) nebo „Najít na přehraj.to“ (titul z DAFilms vyhledá na přehraj.to a přepne jeho odkaz tam, aby šel přehrát přímo v katalogu; přepne se jen jistá shoda, nejisté a nenalezené zůstanou ve Frontě ke kontrole s kandidátem). Akce se zařadí jako úlohy do **Fronty** (sekce Úlohy): úspěšná po dokončení sama zmizí, zůstanou jen ty, které selhaly (s důvodem) nebo chtějí kontrolu, a jdou zopakovat nebo odebrat. Běží, jen když se nepřehrává video, a každý druh úlohy má vlastní počet souběžných úloh (Nastavení → Server a limity). Nic se neděje automaticky. API: `POST /api/v1/rescan` (`links`, `images`, `metadata`) úlohy zařadí, `GET /api/v1/rescan` je vypíše.

Přehraj.to pustí jen asi 5 dotazů za minutu, import to dodržuje, takže dlouhé seznamy trvají hodiny. Průběh se ukládá (`<data>/import/state.json`), po restartu serveru se pokračuje a už stažené stránky se berou z cache.

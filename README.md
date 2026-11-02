# Katalog

Malá domácí aplikace: katalog filmů, seriálů a videí (název, metadata, obrázek, odkaz na originální web). Video vždy přehrává originální web (přehraj.to, DAFilms…) po kliknutí na odkaz.

**Co je:** jedna binárka v Go + SQLite + složka s médii. Stránky (katalog pro projektor, administrace) se renderují na serveru, klientský JS je jen hover náhled, našeptávač a posun dlouhých názvů. REST API pro agenta.
**Co není:** přehrávač, proxy, stahování videí. Hledání a doplňování obsahu dělá importér a agent (viz [SKILLS.md](SKILLS.md)). Odchozí HTTP požadavky dělá jen importér titulů (viz Import titulů).

Návrh je v [DESIGN.md](DESIGN.md), důvody rozhodnutí v [DECISIONS.md](DECISIONS.md), jak katalog plnit agentem v [SKILLS.md](SKILLS.md).

## Spuštění lokálně (Linux amd64)

Potřeba: Go (viz `go.mod`), bez CGO.

```bash
make run       # server na http://localhost:8080 (klíč k TMDB: řádek KATALOG_TMDB_KEY=... v souboru .env.local, ten je v .gitignore)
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
| `KATALOG_IMPORT_AUTOSTART` | `false` | po startu serveru rovnou zpracuje nehotové položky seznamu (jinak jen na požádání z administrace nebo API) |

Bez PINu a tokenu se server nespustí. Příkazy: `katalog serve | backup <soubor> | version`.

## Build a nasazení na Raspberry Pi 3 (ARMv7)

```bash
make build                      # dist/katalog-armv7 (CGO_ENABLED=0 GOARCH=arm GOARM=7)
make build-arm64                # volitelně pro 64bitový systém
make deploy HOST=pi@<IP>        # nahraje, restartuje, při selhání vrátí předchozí verzi
make test-on-pi HOST=pi@<IP>    # testy přeložené pro ARMv7 spustí na Pi
```

První instalace na Pi:

1. Ověř SQLite na zařízení: `CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -o spike ./cmd/spike`, zkopíruj na Pi a spusť `./spike` (čekej `SPIKE OK`).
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

Administrace má stránku **Fronta** (`/admin/importer`): seznam toho, co chceme mít v katalogu (film nebo seriál, další názvy, rok, štítky, dabing, …). Server každou položku najde na DAFilms (sekce Junior) a pak na přehraj.to, stáhne obrázky, ze snímků záznamu složí GIF náhled a doplní katalog. Kolekce se spravují v seznamu **Tituly**: zaškrtni tituly a „Přidat vybrané do kolekce“; kolekce je v řádku fialový odznak s ×, kterým titul z kolekce vyřadíš. Titul může být ve více kolekcích. Přidávání a úprava položek je na samostatné záložce **Přidat** (`/admin/importer/add`): jedno textové pole (seriál označ na konci „(seriál)“) a rozbalovací „Rozšířené“ s podrobným nastavením a YAML. Stránka Import ukazuje frontu a u každé položky, co v katalogu už je a co chybí (plakát, preview, délka, díly), a umí vybrané položky zpracovat znovu. Seznam se dá plnit i přes API:

```bash
kat -X POST -H 'Content-Type: application/json' "$KATALOG_URL/api/v1/wanted" \
    -d '{"name": "Můj soused Totoro", "kind": "film", "year": 1988, "dub": true, "min_min": 60}'
kat -X POST "$KATALOG_URL/api/v1/wanted/process"      # zařadí všechno nehotové; hledá se na pozadí
kat "$KATALOG_URL/api/v1/wanted"                       # stav a to, co chybí
```

**Aktualizace vybraných titulů:** v seznamu **Tituly** zaškrtni tituly a v menu „…“ vyber akci (i ve formuláři jednoho titulu): „Zkontrolovat odkazy“ (nefunkční jen vypíše, nic nemaže), „Aktualizovat obrázky“ (znovu stáhne malé obrázky a náhledy z větších snímků a s `KATALOG_TMDB_KEY` nahradí malý plakát titulu ostrým z TMDB) nebo „Aktualizovat metadata“ (doplní chybějící režii z TMDB). Akce jsou oddělené a nic se neděje automaticky. API: `POST /api/v1/rescan` (`links`, `images`, `metadata`), `GET /api/v1/rescan`.

Přehraj.to pustí jen asi 5 dotazů za minutu, import to dodržuje, takže dlouhé seznamy trvají hodiny. Průběh se ukládá (`<data>/import/state.json`), po restartu serveru se pokračuje a už stažené stránky se berou z cache.

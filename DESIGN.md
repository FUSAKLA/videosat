# Katalog – návrh

Aktuální stav, ne historie. Důvody nejdůležitějších rozhodnutí jsou v [DECISIONS.md](DECISIONS.md), provoz a konfigurace v [README.md](README.md), práce agenta v [SKILLS.md](SKILLS.md).

## Cíl

Domácí katalog filmů, seriálů a videí (název, metadata, obrázek, odkaz na originální web) na **Raspberry Pi 3 (ARMv7, 1 GB RAM)**. Video přehrává vždy originální web (přehraj.to, DAFilms…) po kliknutí na odkaz; aplikace nic nestahuje, neproxuje ani neřeší DRM.

Uživatelé: **dítě** vybírá v prohlížeči projektoru (kurzor šipkami dálkového ovladače, nepíše), **rodič** spravuje obsah v administraci z mobilu nebo notebooku, **agent** plní katalog přes REST API.

## Zásady

- Jedna binárka (Go, bez CGO), jeden SQLite soubor, složka s médii, žádný build frontendu, žádné CDN.
- **Server nikdy nedělá odchozí HTTP požadavky** na vlastní pěst. Výjimka je importér (`internal/importer`) a jen ten, viz DECISIONS.
- Stránky se renderují na serveru (`html/template`). Klientský JS je jen hover náhled (`preview.js`), posun dlouhých názvů při najetí (`marquee.js`), našeptávač (`suggest.js`) a diagnostika.
- REST API je rozhraní pro agenta; stránky čtou stejný paměťový snímek jako API.
- Texty v UI česky; kód, identifikátory a API anglicky. Chyby se hlásí česky, nic se nevyhazuje potichu.
- Minimum závislostí: `modernc.org/sqlite`, `golang.org/x/image`, `golang.org/x/text`, `yaml.v3`, pro testy `testify`.

## Architektura

```
internal/config    konfigurace z prostředí
internal/db        SQLite, migrace (0001–0005), repozitář
internal/model     typy, validace, pásma délky
internal/catalog   paměťový snímek: filtry, facety, řazení, hledání bez diakritiky
internal/api       REST API, route table, openapi.yaml
internal/pages     HTML stránky a šablony (katalog, administrace)
internal/media     upload a import obrázků
internal/auth      PIN, session, token, CSRF, rate limit
internal/importer  import titulů z DAFilms a přehraj.to (běží uvnitř serveru)
web/               statika (CSS, JS, diagnostika), go:embed
```

- **Paměťový snímek.** Celý katalog (stovky až tisíce titulů) je v paměti: filtry, počty, české řazení (`collate`) a hledání. Po každém zápisu se postaví znovu a atomicky vymění; čtení nečeká na SQL. SQLite zajišťuje trvalost.
- **SQLite:** WAL, `foreign_keys=ON`, jedno připojení (`SetMaxOpenConns(1)`), čas jako UTC ISO 8601. Migrace jsou očíslované `.sql` v embedded FS, verze v `PRAGMA user_version`, před migrací vznikne kopie `catalog.db.bak-<verze>`.
- **32bitový ARM:** velikosti a čítače, které mohou přesáhnout 2 GB, jsou `int64`; 64bitové atomiky jen přes `atomic.Int64`; žádné `unsafe`; služba běží s `GOMEMLIMIT=200MiB`.

## Datový model

`titles` (typ `film|series|video`, název, původní název, popis, rok, věk, jazyk zvuku, dabing, titulky, `url`, odvozený `source`, délka, ČSFD % a odkaz, `poster_file`, `preview_file`, `collection`, `director`, `pinned`, `last_episode_id`) → `seasons` → `episodes` (číslo, název, `url`, délka, vlastní `poster_file` a `preview_file`). Dále `tags` + `title_tags`, `media` (druh `poster|preview|background`), `settings` (motiv, pozadí, stránkování), `search_history`, `wanted` (seznam přání pro importér).

Pravidla:
- `pinned` titly jsou v katalogu první (v pořadí řazení). `last_episode_id` si pamatuje naposledy přehraný díl seriálu: díly na stránkách vedou přes `GET /play?e=<id>` (zapíše a přesměruje na původní web), stejně tak `random-episode`. Stránka seriálu díl označí „Naposledy“ a otevře se na jeho stránce.
- `url` je povinná u filmu a videa, zakázaná u seriálu (tam mají URL epizody). Unikátní napříč `titles.url` a `episodes.url`; duplicita vrací 409 s `existing`.
- `source` se odvodí z hostitele URL (`prehrajto`, `dafilms`, jinak `other`), klient ho neposílá.
- Štítky: malá písmena, sloučené mezery, 1–40 znaků, max. 20 na titul.
- Smazání titulu smaže řady, epizody a vazby štítků, **soubory médií ne** (zůstanou nepoužité a smaže je rodič).
- **Pásma délky** (jediná definice v `model/bands.go`): `short` ≤ 30 min, `long` ≥ 31. Seriál odpovídá pásmu, pokud do něj spadá aspoň jedna epizoda.

## REST API (`/api/v1`)

Úplný seznam je v `internal/api/openapi.yaml` (servíruje se na `/api/v1/openapi.yaml`, test hlídá shodu s route table).

- **Čtení bez přihlášení** (domácí síť): `titles`, `titles/{id}`, `filters`, `tags`, `suggest`, `search-history`, `settings`, `/media/{file}`, `/healthz`.
- **Zápis a správa** (cookie po zadání PINu, nebo `Authorization: Bearer <token>`): tituly, řady, epizody (včetně hromadného přidání), štítky, média, nastavení, `wanted`, `admin/stats`, `admin/backup`.
- `PATCH` je JSON merge (vynechané pole se nemění, `null` maže). Těla max. 1 MB mimo upload.
- Hromadné epizody jsou atomické; `?skip_duplicates=true` duplicity přeskočí, `?dry_run=true` nic nezapíše a vrátí `conflicts[]` a `errors[]`.
- Chyby: `{"error": {"code", "message", "fields"}}`; kódy `validation_failed` 400, `unauthorized` 401, `not_found` 404, `duplicate` a `in_use` 409, `too_large` 413, `unsupported_media` 415, `rate_limited` 429.

## Média

Soubory v `<data>/media/`, název generuje server (16 hex znaků + přípona), klientův název se nepoužije.

| Druh | Formáty | Limit | Delší strana |
|---|---|---|---|
| `poster` | JPEG, PNG, WebP | 1 MB | 1200 px |
| `preview` | GIF | 1,5 MB | 480 px |
| `background` | JPEG, PNG, WebP | 2 MB (nahrát lze 20 MB, server zmenší) | 1920 px |

Upload se streamuje do `media/.tmp/` s tvrdým limitem, typ a rozměry se zjistí bez dekódování celého obrázku (`DecodeConfig`), soubor a záznam v DB vznikají spolu. Zpracovává se jeden soubor najednou. `incoming/` + `POST /media/import` slouží k hromadnému nahrání přes rsync (jen běžné soubory, žádné symlinky ani podsložky). `/media/` se servíruje bez výpisu, `Cache-Control: immutable`.

## Zabezpečení

- Čtení je otevřené, zápis vyžaduje PIN (cookie `katalog_session`, `HttpOnly`, `SameSite=Lax`, 30 dní, session v paměti) nebo Bearer token. Porovnání v konstantním čase. Přihlášení: 5 neúspěšných pokusů za 15 min z jedné IP, pak 429.
- CSRF: formuláře mají skrytý token `_csrf`, API s cookie vyžaduje hlavičku `X-Katalog: 1`; s Bearer tokenem ne.
- Hlavičky: `nosniff`, `Referrer-Policy: no-referrer`, CSP `default-src 'self'; img-src 'self' data:`. Proto žádné inline skripty ani styly.
- SQL jen s parametry, žádné cesty od klienta. Bez PINu a tokenu server nenastartuje.
- Aplikace patří **jen do domácí sítě**, bez TLS.

## Dětské UI (projektor)

Vestavěný prohlížeč projektoru (Chrome engine, neznámá verze), kurzor se posouvá šipkami dálkového ovladače konstantní rychlostí, OK je klik, Zpět na ovladači je Zpět v prohlížeči. Z toho plyne:

1. Prvky používané za sebou jsou blízko sebe; protichůdná tlačítka (Předchozí / Další, Vymazat / Hotovo) těsně vedle sebe.
2. Kurzor po kliknutí zůstává na místě, proto je v detailu obrovské ▶ Přehrát a i obrázek je odkaz na přehrání.
3. Žádné mrtvé zóny: klikací plocha zahrnuje mezery. Cíle jsou aspoň 40 px (hlavní akce 48 px; 32 px smí mít jen sekundární filtrační čipy a přepínač pohledu), ovládání zřetelný obrys fokusu. Obrys se nesmí ořezávat rodičem s `overflow: hidden` (nechat kolem místo).
4. Stav (filtry, stránka, hledání, pohled dlaždice/seznam) je vždy v URL; Zpět vrací na stejný stav. Odkaz Zpět v detailu vede na katalog s dotazem z parametru `from`, ne `history.back()`.
5. Rozložení se nesmí pod rukama posouvat (čipy štítků mají stabilní sadu a pořadí, vyhrazená místa).
6. Hover náhled je jen bonus: hraje nejvýš jedna dlaždice, prodleva 600 ms, vše funguje i kliknutím.
7. Kompatibilita: JS na úrovni ES2017 (bez `?.`, `??`), žádné knihovny; CSS bez `:is()`, `:where()`, `:has()`, `inset`; `:focus-visible` vždy spolu s `:focus`.

Hodnoty (počty dlaždic, stránkování, `DetailImagePlays`) jsou konstanty v `internal/pages/pages.go` a musí odpovídat třídám `cols-N`/`rows-N` v `web/css/catalog.css`.

Obrazovky: katalog `/` (tituly se stejnou kolekcí jsou jedna dlaždice, `/?collection=` je otevře; hledání s našeptávačem, čipy délky a štítků, přepínač Dlaždice / Seznam, ▶ přímo na dlaždici, ⚙ do administrace), výběr všech štítků a jazyka `/pick.html`, detail filmu a seriálu `/title.html?id=` (řady, filtr délky, díly jako dlaždice s náhledem), diagnostika `/diag.html` (není nikde linkovaná; klávesy, kurzor, podpora funkcí, rolování, GIF, velikost cílů).

## Administrace (`/admin/`)

Formuláře renderované serverem, POST s přesměrováním, funguje od šířky 360 px na mobilu. Sekce: Tituly (výběr; hromadné přidání štítku a kolekce, × na odznaku je odebere; kontrola odkazů, formulář titulu, řady a epizody, hromadné vložení epizod s náhledem), Fronta (stav zpracování, jen nehotové položky), Přidat (rychlé přidání titulů, podrobná položka a YAML), Nastavení (motiv, pozadí katalogu jako dlaždice s nahráním, stránky/posun, statistiky, záloha DB). Mazání vždy přes potvrzovací stránku.

## Import titulů

Importy jsou úlohy ve frontě (`internal/tasks`, soubor `tasks.json`), ne trvalý seznam: hotový titul je v katalogu a z fronty zmizí, zůstane jen to, co čeká, běží, je pozastavené, selhalo nebo chce kontrolu. Importér najde položku na přehraj.to, záložně na DAFilms (sekce Junior), stáhne obrázky, ze snímků složí GIF náhled a doplní katalog; doplňuje jen to, co chybí, nic nepřepisuje. Režii (a rok) dohledává na TMDB, je-li nastaven `KATALOG_TMDB_KEY`. **Rescan** (`POST /api/v1/rescan`, seznam Tituly s výběrem, formulář titulu) ověří, že odkazy ještě vedou na video (přehraj.to nejdřív přes server miniatur bez limitu, jen podezřelé přes stránku; DAFilms přes stránku), nefunkční jen vypíše; samostatně `images` znovu stáhne malé obrázky z větších snímků a s `metadata` doplní režii. Přehraj.to pustí asi 5 dotazů za minutu (importér má rozpočet 5 dotazů za 62 s), stav je v `<data>/import/state.json`, přerušený běh pokračuje. Další podrobnosti v README.

## Nasazení

`/var/lib/katalog/{catalog.db, media/, incoming/, import/}`, konfigurace `/etc/katalog.env` (`600`), systemd jednotka `deploy/katalog.service` (uživatel `katalog`, `NoNewPrivileges`, `ProtectSystem=strict`), denní záloha DB časovačem (14 dní), `deploy/deploy.sh` nahraje binárku a při neúspěšném startu vrátí předchozí verzi. Migrace jsou jen dopředné. Postup v README.

## Testy

`make test` = `go vet`, `gofmt`, `go test ./...`; testy pokrývají validaci, atomicitu hromadných operací, duplicity, filtry a pásma, autentizaci, média (limity, útoky přes název, symlinky), shodu route table s OpenAPI a stránky. Na Pi: `make test-on-pi` a `deploy/smoke.sh`.

**Neověřeno na skutečném zařízení:** běh na ARMv7 (`cmd/spike` ověří SQLite), výkon na Pi 3 (cíl: 500 titulů do 200 ms, stránka do 2 s, paměť do 100 MB), chování prohlížeče projektoru (diagnostika) a 30 minut procházení bez pádu.


## Sdílené tokeny a UI konvence

- Barvy (obě témata), `--u`, `--radius*` jsou v `web/css/tokens.css`; `catalog.css` i `admin.css` je jen používají. Motiv z nastavení (`data-theme`) platí i v administraci. Stavové barvy (`--ok`, `--warn`, `--info`, `--neutral`, `--paused`, `--danger`) jsou čitelné jako text i jako pozadí pod `--pill-on-text` v obou motivech; v CSS žádné doslovné barvy stavů.
- Písmo v katalogu jen z `--fs-xs/s/m/l/xl`; mezery násobky `--u` (půl kroku výjimečně).
- Administrace: tlačítka ve formuláři `Primární, Zrušit`, destruktivní akce vpravo (`.push`). Slovesa: *Smazat* = nevratně zrušit záznam, *Odebrat* = zrušit vazbu (štítek, kolekce, položka seznamu). Pojmy: *Obrázek* (hlavní obrázek titulu), *GIF náhled*, *Zkontrolovat* (suchý běh před uložením).
- Přepínače stránek jsou `<nav>` s `aria-current="page"`, ne `role=tab`.
- Mobil (`max-width: 800px`): katalog se přepne na rolující rozložení (pevné písmo 16 px, 2–3 dlaždice v řadě, hlavička a stránkování přilepené, ovladače 44 px); projektorové rozložení se nemění. Počty dlaždic na stránku zůstávají konstanty z `pages.go`.
- PWA: `web/manifest.webmanifest`, ikony v `web/icons/` a `web/sw.js` (cache jen statických souborů, HTML se nikdy nekešuje). Service worker a instalace jako aplikace fungují jen na `https://` nebo `localhost`; na `http://<IP v LAN>` prohlížeč službu nezaregistruje a „Přidat na plochu“ otevře jen záložku. Chceš-li instalovatelnou aplikaci, dej před aplikaci TLS (např. reverzní proxy nebo Tailscale `serve`).

# Videosat – návrh

Aktuální stav, ne historie. Důvody nejdůležitějších rozhodnutí jsou v [DECISIONS.md](DECISIONS.md), provoz a konfigurace v [docs/guide.md](docs/guide.md).

## Cíl

Domácí **index filmů a seriálů na přehraj.to** (název, metadata, obrázek, odkaz) na **Raspberry Pi 3 (ARMv7, 1 GB RAM)**. Aplikace:

1. **Indexuje automaticky.** Titul se do katalogu dostane z odkazu na ČSFD (nebo TMDB). Importér z něj vezme název, rok, popis, hodnocení a u seriálu řady a názvy dílů, najde nahrávky na přehraj.to (DAFilms je záložní zdroj), stáhne obrázky, složí GIF náhled a titul založí.
2. **Streamuje z CDN přehraj.to, bez lokálního úložiště.** ▶ otevře vlastní přehrávač; server jen přečte stránku nahrávky a předá přehrávači podepsaný odkaz, video teče z CDN přímo do prohlížeče. Aplikace neproxuje a neřeší DRM (DAFilms zůstává na originále).
3. **Umí vlastní video**, které na přehraj.to není: připojí se ručně a přehraje se stejným přehrávačem z disku. Volitelně se dají na disk ukládat i vybrané tituly z přehraj.to. Výchozí je nestahovat nic ([docs/video.md](docs/video.md)).

Uživatelé: **dítě** vybírá v prohlížeči projektoru (kurzor šipkami dálkového ovladače, nepíše), **rodič** spravuje obsah v administraci z mobilu nebo notebooku, **agent** plní katalog přes REST API.

## Zásady

- Jedna binárka (Go, bez CGO), jeden SQLite soubor, složka s médii, žádný build frontendu, žádné CDN pro statiku.
- **Odchozí HTTP dělá jen to, co majitel spustil nebo co je přehrání:** importér titulů (`internal/importer`: ČSFD, TMDB, přehraj.to, DAFilms), čtení stránky nahrávky při přehrání (`Streamer`), volitelný stahovač videí (`internal/videodl`) a denní kontrola odkazů. Žádné další stahování na pozadí, viz DECISIONS.
- Stránky se renderují na serveru (`html/template`). Klientský JS je jen hover náhled (`preview.js`), posun dlouhých názvů při najetí (`marquee.js`), našeptávač (`suggest.js`), přehrávač (`player.js`) a diagnostika.
- REST API je rozhraní pro agenta; stránky čtou stejný paměťový snímek jako API.
- Kód, komentáře, logy, chyby a API jsou anglicky, česky je jen text, který čte majitel v UI. Chyba z nižší vrstvy je anglická hodnota nebo typ a přeloží se až ve vrstvě stránek (viz AGENTS.md).
- Minimum závislostí: `modernc.org/sqlite`, `golang.org/x/image`, `golang.org/x/text`, `yaml.v3`, pro testy `testify`.

## Architektura

```
cmd/videosat       program a podpříkazy (serve, backup, export, import, attach-video, …)
internal/config    konfigurace z prostředí a seznam nastavení (fields.go)
internal/settings  nastavení z administrace: čtení, ukládání, použití za běhu
internal/db        SQLite, migrace, repozitář (veškeré SQL)
internal/model     typy, validace, pásma délky
internal/catalog   paměťový snímek: filtry, facety, řazení, hledání bez diakritiky
internal/api       REST API, route table, openapi.yaml
internal/pages     HTML stránky a šablony (katalog, přehrávač, administrace)
internal/media     upload a import obrázků
internal/auth      PIN, session, token, CSRF, rate limit
internal/tlsutil   vlastní certifikát a jeho obnova
internal/importer  import titulů (ČSFD, TMDB, přehraj.to, DAFilms; Firecrawl jako webové hledání), běží uvnitř serveru
internal/tasks     fronta úloh (jedna úloha = jedna akce na jednom titulu)
internal/videodl   stahovač a ruční připojení videí, snímky pro posuvník
internal/playback  hlášení přehrávání (import a stahování se pozastaví)
internal/exchange  export a import katalogu (JSONL, volitelné zašifrování odkazů)
web/               statika (CSS, JS, diagnostika), go:embed
```

- **Paměťový snímek.** Celý katalog (stovky až tisíce titulů) je v paměti: filtry, počty, české řazení (`collate`) a hledání. Po každém zápisu se postaví znovu a atomicky vymění; čtení nečeká na SQL. SQLite zajišťuje trvalost.
- **SQLite:** WAL, `foreign_keys=ON`, jedno připojení (`SetMaxOpenConns(1)`), čas jako UTC ISO 8601. Migrace jsou očíslované `.sql` v embedded FS (`internal/db/migrations`), verze v `PRAGMA user_version`, před migrací vznikne kopie `catalog.db.bak-<verze>`.
- **ARM:** `make deploy` nasazuje 64bitovou binárku (`make build-arm64`), pro 32bitový systém je `make build`. Na 32bitovém ARM platí: velikosti a čítače, které mohou přesáhnout 2 GB, jsou `int64`; 64bitové atomiky jen přes `atomic.Int64`; žádné `unsafe`; služba běží s `GOMEMLIMIT=200MiB`.

## Datový model

`titles` (typ `film|series|video`, název, původní název, popis, rok, věk, jazyk zvuku, dabing, titulky, `url`, odvozený `source`, délka, `resolution` (výška obrazu nahrávky v px; u filmu na titulu, u seriálu na epizodě; `NULL` = neznámé, po změně odkazu se zapomene), ČSFD % a odkaz, `tmdb_id` a `tmdb_percent`, `director`, `country`, `poster_file`, `preview_file`, `pinned`, `seen`, `locked`, `download`, `play_count`, `last_episode_id`, `import_spec`) → `seasons` → `episodes` (číslo, název, `url`, délka, `resolution`, vlastní `poster_file` a `preview_file`).

Dále `tags` + `title_tags`, `title_collections` (ručně pojmenované skupiny), `media` (druh `poster|preview|background`), `settings` (motiv, pozadí, stránkování, uložené nastavení a otisky PINu a tokenu), `search_history`, `local_videos` + `local_trash` (volitelně uložená videa), `play_position` a `watched_episodes` (pozice a zhlédnuté) a `wanted` (zůstala jen kvůli převodu ze starého seznamu přání, importy jsou úlohy).

Pravidla:
- `pinned` tituly jsou v katalogu první. `last_episode_id` si pamatuje naposledy přehraný díl seriálu a stránka seriálu ho označí „Naposledy“.
- `url` je povinná u filmu a videa, zakázaná u seriálu (tam mají URL epizody). Epizoda bez zdroje (známe jen její název) má v databázi zástupnou hodnotu `missing:…` a v modelu prázdnou URL. Unikátní je napříč `titles.url` a `episodes.url`; duplicita vrací 409 s `existing`.
- `source` se odvodí z hostitele URL (`prehrajto`, `dafilms`, jinak `other`), klient ho neposílá.
- `locked` je ruční pojistka proti importu: import a reimport na titul nesáhnou, díly se nepřejmenují a titul se nesmaže zahozením importu. Obrázky a popisné údaje se aktualizují dál.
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

- Čtení je otevřené, zápis vyžaduje PIN (cookie `videosat_session`, `HttpOnly`, `SameSite=Lax`, 30 dní, session v paměti) nebo Bearer token. Porovnání v konstantním čase. Přihlášení: 5 neúspěšných pokusů za 15 min z jedné IP, pak 429. PIN a token jsou volitelné při startu: první návštěva `/admin` nastaví PIN (do té doby je API zavřené) a vygeneruje token. Ukládají se jen jako otisky.
- CSRF: formuláře mají skrytý token `_csrf`, API s cookie vyžaduje hlavičku `X-Videosat: 1`; s Bearer tokenem ne.
- Hlavičky: `nosniff`, `Referrer-Policy: no-referrer`, CSP `default-src 'self'; img-src 'self' data: https://thumb.prehrajto.cz; media-src 'self' https://*.premiumcdn.net` (obrázky z miniatur přehraj.to a video z jeho CDN). Žádné inline skripty ani styly.
- SQL jen s parametry, žádné cesty od klienta.
- Aplikace patří **jen do domácí sítě**. HTTPS je volitelné (vlastní certifikát, soubory certifikátu nebo Tailscale) a potřebuje ho jen instalace jako aplikace (PWA), viz příručka.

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

Formuláře renderované serverem, POST s přesměrováním, funguje od šířky 360 px na mobilu. Záložky: **Tituly** (výběr; hromadné přidání štítku a kolekce, × na odznaku je odebere; akce Aktualizovat, Reimport a Dohledat zdroje; formulář titulu, řady a epizody, hromadné vložení epizod s náhledem), **Fronta** (úlohy importu, ke kontrole, stahování videí), **Přidat** (rychlé přidání z odkazů na ČSFD a TMDB, podrobná položka a YAML), **Export / import** (soubor katalogu, náhled rozdílů a rozhodnutí u konfliktů), **Nastavení** (vzhled, videa, server a limity, přístup, HTTPS, TMDB, záloha DB, statistiky). Mazání vždy přes potvrzovací stránku.

## Přehrávání

Tlačítko ▶ vede na `/play`, které zvolí uložené video, jinak stream z přehraj.to a jinak originál; přehrávač je `/watch` (`web/js/player.js`). Stream funguje tak, že server při přehrání přečte stránku nahrávky, vytáhne z ní čerstvý podepsaný odkaz na video v CDN přehraj.to a přehrávač ho pustí přímo (server video nepřenáší, odpověď je `no-store`, protože odkaz vyprší). Přehrávač si pamatuje pozici (`play_position`), u seriálu má Předchozí a Další a po konci dílu naváže dalším. Dokud se přehrává, importér a stahovač čekají. Podrobně a včetně volitelného ukládání videí na disk a ručního připojení vlastního videa: [docs/video.md](docs/video.md).

## Export a import katalogu

`internal/exchange` převádí katalog na přenosný soubor JSONL a zpět: první řádek je hlavička (formát, verze, případné údaje o šifrování), každý další řádek jeden titul s řadami a díly, štítky, kolekcemi, hodnocením, odkazy a zámkem (`locked`). Exportuje se **whitelist** polí, takže osobní věci (nastavení, PIN, pozice, zhlédnuté, připnutí, stažená videa) ani obrázky v souboru nikdy nejsou. Řazení je pevné, stejný katalog dá stejný soubor. Odkazy na zdroje jdou volitelně zašifrovat heslem (AES-256-GCM, klíč z hesla přes PBKDF2); každý odkaz má vedle `src_id`, hash své adresy, kterým se tituly párují i bez hesla.

Import nepoužívá síť a je jedna transakce. Titul se páruje podle odkazu filmu, pak podle odkazu některého dílu, pak podle ČSFD odkazu a nakonec podle názvu a roku. Rozdíl dostane jeden ze tří stavů: prázdné pole v katalogu se doplní bez ptaní, štítky a kolekce se jen přidávají, a kde mají obě strany jinou hodnotu, je to konflikt, o kterém rozhoduje majitel po titulech (moje, nebo ze souboru). Skóre, které se jen mění v čase, konflikt není. Zamčený titul se přeskočí, dokud majitel výslovně nezvolí soubor. Co v souboru není, se v katalogu nemaže. Po importu jde zařadit Aktualizovat u dotčených titulů, který doplní obrázky a chybějící údaje. Rozhraní je záložka Export / import v administraci a příkazy `videosat export` a `videosat import`.

## Import titulů

Importér je jediná část, která katalog **plní sama**. Vstupem je nejčastěji **odkaz na film nebo seriál na ČSFD** (nebo na TMDB, což potřebuje `VIDEOSAT_TMDB_KEY`); obyčejný název jde taky, ale hledá hůř. Z odkazu se vezme druh, název, rok, další názvy, anotace a hodnocení a u seriálu počty dílů v řadách a názvy dílů. ČSFD nemá API: čte se HTML jen té stránky, na kterou odkazuje majitel, s pauzou a pod vlastním názvem; vyhledávání na ČSFD se nepoužívá, protože ho zakazuje `robots.txt`. Podle toho importér najde nahrávky na přehraj.to, záložně na DAFilms (sekce Junior), stáhne obrázky, ze snímků složí GIF náhled a doplní katalog.

Importy jsou úlohy ve frontě (`internal/tasks`, soubor `tasks.json`), ne trvalý seznam: hotový titul je v katalogu a z fronty zmizí, zůstane jen to, co čeká, běží, je pozastavené, selhalo nebo chce kontrolu. Importér doplňuje jen to, co chybí, nic nepřepisuje (zápisy do titulu rozhoduje nad uloženým stavem v jedné transakci, `Store.ModifyTitle`/`ModifyEpisode`, ne nad starou kopií). Do existujícího seriálu přidá díly jen do řady, kterou hledání zná celou; kontrola má akce Zkusit znovu / Je to OK / Zahodit (zahození smaže titul, který import založil) a výběr nahrávky z kandidátů, zámek titulu je jen ruční pojistka. Zadání importu se ukládá k titulu (`titles.import_spec`, i s vybranými a zamítnutými nahrávkami); **reimport** je úloha importu s příznakem `replace`, která podle něj titul znovu vyhledá a nahradí odkazy a obrázky ze snímků. Před reimportem se titul uloží jako snímek (`<data>/import/snapshots/<id>.json`, jeden na titul, 30 dní) i s obrázky, které reimport nahradil; ty se smažou, až snímek zanikne. **Vrátit reimport** (tlačítko u titulu, `POST /api/v1/titles/{id}/undo-reimport`) titul ze snímku obnoví (díly si nechají svá ID, tedy i rozkoukanost a stažená videa). Reimport sám smaže jisté kopie: díl, který znovu nenašel a jehož jméno našel pod jiným číslem, a šedý díl se jménem, které titul už má; ostatní nenalezené díly jen nahlásí a v kontrole je smaže tlačítko „Smazat nenalezené“ (`POST /api/v1/wanted/drop-kept`). Aktualizace titulu (metadata, pak obrázky) je jedna úloha `update`. Změna odkazu zahodí uložené video starého záznamu (`local_trash`) a zařadí nové.

Samo od sebe se dělá jen to, že se jednou denně zkontrolují odkazy (`link_check_days`, 0 = nikdy); nefunkční skončí ve Frontě ke kontrole. Rescan (`POST /api/v1/rescan`) ověří, že odkazy ještě vedou na video (přehraj.to nejdřív přes server miniatur bez limitu, jen podezřelé přes stránku; DAFilms přes stránku), nefunkční jen vypíše.

Podrobnosti hledání, které se opírají o limity přehraj.to:

- Hledání na přehraj.to (`/hledej/`) pustí asi 5 dotazů za minutu (importér má rozpočet 5 dotazů za 62 s, po vlastní 429 ho zúží a po půl hodině bez ní zase vrátí). Ostatní stránky (nahrávky, kontrola odkazů) limit nemají a jdou jen s pauzou 0,5 s. Cache stránek platí 3 dny pro hledání a 30 dní pro stránky nahrávek. Časy posledních hledání se ukládají vedle cache, takže restart nezpůsobí 429.
- Webové hledání Firecrawl je omezené na přehraj.to (`includeDomains`). U seriálu ho importér použije jednou na začátku a pak pro každý díl, u kterého by jinak čekal na limit hledání (stránky nalezené přes web jdou mimo limit). Dotazy rozkládá na nejvýš 9 za minutu, po jeho 429 počká podle `Retry-After`, jinak 30 s až 10 min, a po HTTP 402 (dojdou kredity) ho 6 hodin nevolá. Web se nevolá, když je odpověď přehraj.to v cache.
- Seriál se hledá i pod názvem z katalogu (jako prvním), jména v nelatinkovém písmu se nehledají a díly se dohledávají pod jménem, které má nejvíc nalezených nahrávek. Hledá se vždy jméno s rokem i bez něj. Je-li v nahrávkách značka S01E05, nejdřív se zkusí celá řada jedním dotazem („pingu s02“ vypíše řadu), po dílech až to, co chybí; když hlavní vydání čísluje jen „N. díl“, ptá se po dílech tímto tvarem.
- Před hledáním seriálu doplní importér počty dílů a obvyklou délku z ČSFD, pak TMDB (`fillYardstick`); u titulu, který v katalogu už je, má přednost jeho tvar: délka dílu je medián jeho dílů a počty z databáze platí jen při stejném počtu řad.
- Nahrávky se dělí na vydání podle vzoru názvu (jméno před značkou dílu, druh značky, jazyk, rozlišení, podpis uploadera). Jméno dílu z ČSFD v názvu nahrávky rozhoduje o díle víc než číslo, vydání posunuté o stálý počet dílů se posune celé a vydání, jehož pojmenované díly neodpovídají žádnému jménu z databáze, se vynechá jako jiný seriál (poznámka v kontrole) jen tehdy, když je i jeho název seriálu jiný: delší než hledané jméno („Jak vycvičit draky: Závod na hřeben“), nebo začátek názvu vydání, které s databází sedí; vydání se jménem titulu nebo jeho jiným jménem zůstává (anglická jména dílů, jiný překlad). Nízké rozlišení vybraných nahrávek není důvod ke kontrole, rozlišení ukazuje katalog. Řady, které ČSFD jen pojmenovává („Závodníci z ostrova Berk“), se číslují podle pořadí v seznamu. Před hledáním seriálu si importér složí jeho tvar: počty řad a dílů, délku dílu a jména dílů z ČSFD, pak TMDB, pak SerialZone (stránka `/serial/<název>/epizody/` odvozená z názvu, rok ověří, že jde o ten seriál; nic se nevyhledává). Nahrávka se jménem svého dílu v názvu má přednost před nahrávkou jen s číslem; když na webu pojmenované nahrávky jsou (aspoň u 3 dílů), díly bez nich se dohledají podle jména (nejvýš 40 dotazů), jinak se jede podle čísel. Každá řada má hlavní vydání (nejvíc dílů, pak jazyk a obraz), díly se berou z něj a ostatní vydání doplňují jeho mezery; kopie výrazně kratší nebo delší než díl podle databáze (useknutá) jde při výběru na konec. Dotaz s lomítkem (jméno dvojdílu „A / B“) se posílá s mezerou, lomítko by stránka hledání vzala za konec adresy. Jako díl se bere nahrávka o délce 0,6–1,6× obvyklého dílu, ostatní (kompilace, dvojdíly, díly jiného seriálu téhož jména) se nabídnou v kontrole jako „jiná délka“.
- Řada s méně než 80 % nalezených dílů se nahradí videem celé řady, je-li na webu (délka 0,6–1,5× součet dílů; epizoda se značkou `compilation`); existující řadu s vlastními díly nahradí jen reimport.
- Díl seriálu se hledá zvlášť, jen když chybí nebo má jedinou kopii, a za posledním dílem, který web má, se po pěti chybějících přestane. Před hledáním dílu se importér zeptá našeptávače vyhledávání (`/api/v1/public/suggest/`, bez limitu): když zná název nahrávky dílu, hledá se přesně ten, a náhradní tvary dotazu se zkoušejí jen pro díly, které našeptávač zná. Stav je v `<data>/import/state.json`, přerušený běh pokračuje. Režii (a rok) dohledává na TMDB, je-li nastaven klíč.
- Měření nad uloženou cache: `TestSearchBench` v `internal/importer/prehraj/bench_test.go`.

Další podrobnosti jsou v [docs/guide.md](docs/guide.md).

## Nasazení

`/var/lib/videosat/{catalog.db, media/, incoming/, import/}` (a volitelně složka videí), konfigurace `/etc/videosat.env` (`600`), systemd jednotka `deploy/videosat.service` (uživatel `videosat`, `NoNewPrivileges`, `ProtectSystem=strict`), denní záloha DB časovačem (14 dní). `deploy/deploy.sh` nahraje binárku, výměnu udělá s uložením předchozí verze a při neúspěšném startu ji vrátí. Migrace jsou jen dopředné. Postup je v [README](README.md#nasazení-na-raspberry-pi).

## Testy

`make test` = `go vet`, `gofmt`, `go test ./...`; testy pokrývají validaci, atomicitu hromadných operací, duplicity, filtry a pásma, autentizaci, média (limity, útoky přes název, symlinky), shodu route table s OpenAPI a stránky. Na Pi: `make test-on-pi` a `deploy/smoke.sh`.

**Neověřeno na skutečném zařízení:** běh na ARMv7 (`cmd/spike` ověří SQLite), výkon na Pi 3 (cíl: 500 titulů do 200 ms, stránka do 2 s, paměť do 100 MB), chování prohlížeče projektoru (diagnostika) a 30 minut procházení bez pádu.


## Sdílené tokeny a UI konvence

- Barvy (obě témata), `--u`, `--radius*` jsou v `web/css/tokens.css`; `catalog.css` i `admin.css` je jen používají. Motiv z nastavení (`data-theme`) platí i v administraci. Stavové barvy (`--ok`, `--warn`, `--info`, `--neutral`, `--paused`, `--danger`) jsou čitelné jako text i jako pozadí pod `--pill-on-text` v obou motivech; v CSS žádné doslovné barvy stavů.
- Písmo v katalogu jen z `--fs-xs/s/m/l/xl`; mezery násobky `--u` (půl kroku výjimečně).
- Administrace: tlačítka ve formuláři `Primární, Zrušit`, destruktivní akce vpravo (`.push`). Slovesa: *Smazat* = nevratně zrušit záznam, *Odebrat* = zrušit vazbu (štítek, kolekce, položka seznamu). Pojmy: *Obrázek* (hlavní obrázek titulu), *GIF náhled*, *Zkontrolovat* (suchý běh před uložením).
- Přepínače stránek jsou `<nav>` s `aria-current="page"`, ne `role=tab`.
- Mobil (`max-width: 800px`): katalog se přepne na rolující rozložení (pevné písmo 16 px, 2–3 dlaždice v řadě, hlavička a stránkování přilepené, ovladače 44 px); projektorové rozložení se nemění. Počty dlaždic na stránku zůstávají konstanty z `pages.go`.
- PWA: `web/manifest.webmanifest`, ikony v `web/icons/` a `web/sw.js` (cache jen statických souborů, HTML se nikdy nekešuje). Service worker a instalace jako aplikace fungují jen na `https://` nebo `localhost`; na `http://<IP v LAN>` prohlížeč službu nezaregistruje a „Přidat na plochu“ otevře jen záložku. Chceš-li instalovatelnou aplikaci, zapni HTTPS přímo v aplikaci (vlastní certifikát v Nastavení → HTTPS, nebo `VIDEOSAT_TLS_CERT` a `VIDEOSAT_TLS_KEY`, třeba z Tailscale), viz [docs/guide.md](docs/guide.md).

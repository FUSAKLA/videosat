# Videosat: provozní příručka

Podrobný popis provozu, konfigurace a importu. Přehled projektu je v [README](../README.md).

Videosat je **index na přehraj.to**: katalog drží odkazy, metadata a obrázky a video přehrávač streamuje přímo z CDN přehraj.to, bez lokálního úložiště. Titul se do katalogu dostane z odkazu na ČSFD (nebo TMDB), importér k němu sám najde nahrávky. Co na přehraj.to není, jde připojit ručně jako vlastní video ([video.md](video.md)).

**Co je:** jedna binárka v Go + SQLite + složka s obrázky. Stránky (katalog pro projektor, administrace) se renderují na serveru, klientský JS je jen hover náhled, našeptávač a posun dlouhých názvů. REST API pro agenta.
**Konfigurace:** téměř všechno se nastavuje v administraci (Nastavení) nebo přes API (`/api/v1/config`); proměnné prostředí jsou jen výchozí hodnoty a PIN s tokenem se nastaví při prvním spuštění.
**Odchozí požadavky:** dělá je jen importér titulů (ČSFD, TMDB, přehraj.to, DAFilms), přehrávač při přehrání (přečte stránku nahrávky) a volitelné stahování videí.

Návrh je v [DESIGN.md](../DESIGN.md), důvody rozhodnutí v [DECISIONS.md](../DECISIONS.md), přehrávání a volitelné úložiště v [video.md](video.md).

## Spuštění lokálně

`make run` a `make test` jsou v [README](../README.md#rychlý-start). Dál se hodí:

- Diagnostika prohlížeče projektoru: <http://localhost:8080/diag.html>
- OpenAPI: <http://localhost:8080/api/v1/openapi.yaml>
- Vývojový token pro API: viz `Makefile` (`VIDEOSAT_API_TOKEN`)
- Kouřový test běžícího serveru: `deploy/smoke.sh`

## Konfigurace

| Proměnná | Výchozí | Význam |
|---|---|---|
| `VIDEOSAT_ADDR` | `:8080` | adresa a port obyčejného http (na Pi `:80`) |
| `VIDEOSAT_TLS_ADDR` | `:443` | adresa a port https; poslouchá se jen s certifikátem, `VIDEOSAT_ADDR` zůstává pro http |
| `VIDEOSAT_TLS_SELF_SIGNED`, `VIDEOSAT_TLS_HOSTS` | `false` | vlastní certifikát vytvořený serverem (viz níže) |
| `VIDEOSAT_TLS_CERT`, `VIDEOSAT_TLS_KEY` | | soubory certifikátu a klíče (PEM): server pak mluví https (viz „Aplikace v samostatném okně“) |
| `VIDEOSAT_DATA_DIR` | `/var/lib/videosat` | `catalog.db`, `media/`, `incoming/` |
| `VIDEOSAT_ADMIN_PIN` | (volitelné) | PIN pro administraci, doporučeno 6 až 8 číslic; bez něj ho nastaví první návštěva `/admin` |
| `VIDEOSAT_API_TOKEN` | (volitelné) | token pro agenta, min. 32 znaků; bez něj se vygeneruje při prvním nastavení |
| `VIDEOSAT_MAX_POSTER_BYTES` / `_PX` | 1 MB / 1200 | hlavní obrázek (větší se při nahrání zmenší) |
| `VIDEOSAT_MAX_PREVIEW_BYTES` / `_PX` | 1,5 MB / 480 | GIF náhled |
| `VIDEOSAT_MAX_BACKGROUND_BYTES` / `_PX` | 2 MB / 1920 | pozadí katalogu (výsledná velikost) |
| `VIDEOSAT_MAX_BACKGROUND_UPLOAD_BYTES` | 20 MB | největší nahrávaný soubor pozadí; server ho zmenší na limity výše |
| `VIDEOSAT_IMPORT` | `true` | zapne import titulů (seznam „co chceme“, hledání na DAFilms a přehraj.to, doplnění katalogu); data v `<data>/import/` |
| `VIDEOSAT_TMDB_KEY` | (prázdné) | klíč k themoviedb.org (API klíč nebo read access token); importér pak doplňuje režii a v administraci Tituly je v menu „…“ akce „Aktualizovat metadata“ |
| `VIDEOSAT_STREAM` | `true` | ▶ u titulů z přehraj.to otevře vlastní přehrávač katalogu, který video pustí přímo z přehraj.to (server jen přečte stránku nahrávky); když to nevyjde, otevře se originál. U seriálu jsou v přehrávači tlačítka Předchozí a Další a další díl naváže sám; `false` ho vypne a ▶ pak vede na originál. Výchozí hodnota, v administraci (Nastavení → Videa) jde přepnout za běhu |
| `VIDEOSAT_VIDEO_DIR` | (prázdné) | výchozí složka (externí disk) pro lokálně uložená videa; stahování se tím zapne. Jde změnit za běhu v administraci (Nastavení → Videa) a uložené nastavení má přednost (viz [video.md](video.md)) |
| `VIDEOSAT_VIDEO_MAX_GB` | (bez stropu) | strop místa pro uložená videa v GB |

Příkazy: `videosat serve | backup <soubor> | export | import <soubor> | hash-pin <PIN> | reset-auth | attach-video | video-thumbs | version`.

## Nasazení na Raspberry Pi

Postup (příprava Pi a `make deploy`) je v [README](../README.md#nasazení-na-raspberry-pi). Doplňky:

- `make build-arm64` dělá binárku pro 64bitový systém, kterou nasazuje `make deploy`. Pro 32bitový systém je `make build` (`dist/videosat-armv7`, `GOARM=7`); tu je nutné na Pi nahrát ručně.
- Před první instalací jde ověřit SQLite na zařízení: `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o spike ./cmd/spike`, zkopírovat na Pi a spustit `./spike` (čekej `SPIKE OK`).
- Služba běží s `GOMEMLIMIT=200MiB`, jako uživatel `videosat` a s omezeným zápisem jen do `/var/lib/videosat` (a složky videí, je-li nastavená).
- Na projektoru ulož záložku `http://<IP>/` (port podle `VIDEOSAT_ADDR`; `videosat.local` v prohlížeči projektoru nemusí fungovat). V routeru rezervuj Pi pevnou IP.
- `make test-on-pi` přeloží testy pro arm64 a spustí je na Pi.
- **Hotové binárky:** vydání na GitHubu (tag `vX.Y.Z`) obsahuje `videosat-linux-arm64`, `videosat-linux-armv7`, `videosat-linux-amd64` a `SHA256SUMS`. Ověř součet (`sha256sum -c SHA256SUMS`) a nasaď `deploy/deploy.sh user@pi videosat-linux-arm64`. Stejné soubory vyrobí lokálně `make release-binaries` do `dist/release/`.

## Záloha a obnova

- Databáze: denní záloha časovačem `videosat-backup.timer` do `/var/backups/videosat` (14 dní). Ručně: `videosat backup <soubor>` (cílový soubor nesmí existovat) nebo v administraci Nastavení → Stáhnout zálohu.
- Média: `rsync -av videosat@<IP>:/var/lib/videosat/media/ ./media-backup/` z notebooku.
- Obnova: zastav službu, vrať `catalog.db` a `media/`, spusť službu. Před migrací schématu vzniká kopie `catalog.db.bak-<verze>`.

## Export a import katalogu

Přenosný soubor s katalogem (JSON Lines): první řádek je hlavička s verzí formátu, každý další řádek jeden titul s řadami a díly, štítky, kolekcemi, hodnocením a odkazy na zdroje. Přenáší i zámek titulu (ručně opravený titul, který import nemá přepsat). Neobsahuje obrázky (doplní je Aktualizovat), nastavení, PIN ani nic osobního (rozkoukané, zhlédnuté, připnutí, stažená videa). Import nepoužívá síť a zapisuje v jedné transakci.

- V administraci: záložka Export / import. Import napřed ukáže, co se přidá, doplní a v čem se tvoje data liší od souboru; u každého rozdílného titulu zvolíš, jestli platí tvoje hodnoty, nebo ze souboru. Po importu jde rovnou zařadit Aktualizovat.
- Z příkazové řádky: `videosat export -o katalog.jsonl`, `videosat import katalog.jsonl [--dry-run] [--prefer mine|theirs]`.
- Odkazy na zdroje lze zašifrovat heslem (AES-256-GCM, klíč z hesla přes PBKDF2); ostatní pole zůstanou čitelná. V administraci políčko Heslo, v CLI `--passphrase-file <soubor>`. Zapomenuté heslo se nedá obnovit.
- Tituly se párují podle odkazu (hash zdroje filmu nebo dílu), potom podle odkazu na ČSFD a nakonec podle názvu a roku. Co je v katalogu prázdné a v souboru vyplněné, se doplní bez ptaní; štítky a kolekce se jen přidávají; nic se nemaže. Zamčené tituly se bez výslovné volby přeskočí.

## Příklady API

```bash
export VIDEOSAT_URL=http://localhost:8080 VIDEOSAT_API_TOKEN=dev-token-dev-token-dev-token-dev-token
kat() { curl -sS -H "Authorization: Bearer $VIDEOSAT_API_TOKEN" "$@"; }

curl -s "$VIDEOSAT_URL/api/v1/titles?type=film&dur=short&sort=-csfd"        # čtení je bez přihlášení
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/titles" \
  -d '{"type":"film","name":"Film","url":"https://example.org/f","runtime_min":84,"tags":["pohádky"]}'
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/seasons/1/episodes?skip_duplicates=true" \
  -d '{"episodes":[{"name":"Díl 1","url":"https://example.org/e1","runtime_min":11}]}'
kat -F kind=poster -F file=@poster.jpg "$VIDEOSAT_URL/api/v1/media"          # nahrání obrázku
kat -X POST "$VIDEOSAT_URL/api/v1/media/import"                               # import ze složky incoming/
```

Specifikace všech polí a chyb je v `/api/v1/openapi.yaml` na běžícím serveru.

## Bezpečnost

Aplikace patří **jen do domácí sítě**. Bez certifikátu (viz níže) žádné TLS: PIN, token i cookie putují po LAN nešifrovaně. Nevystavuj ji na internet. Čtení (katalog, `GET` API) je bez přihlášení. Zápis vyžaduje PIN (cookie + CSRF token ve formulářích) nebo Bearer token. Přihlášení je omezeno na 5 neúspěšných pokusů za 15 minut z jedné IP. Stránky nemají inline skripty ani styly (CSP `default-src 'self'`).

### Aplikace v samostatném okně (PWA)

Prohlížeč nabídne instalaci jako aplikaci (okno bez adresního řádku) jen z **https** nebo z `localhost`. Přes `http://<IP>:8080` se na LAN otevře stránka jen v záložce a na iPhonu se dá přidat na plochu jen jako záložka. Obyčejný (nedůvěryhodný) certifikát nestačí, prohlížeč musí certifikátu věřit. Možnosti:

- **Vlastní (samopodepsaný) certifikát:** v Nastavení → **HTTPS** napiš jména a adresy a klikni na „Vygenerovat certifikát" (https se poprvé zapne po restartu, nový certifikát už se použije hned). Nebo `VIDEOSAT_TLS_SELF_SIGNED=true` a `VIDEOSAT_TLS_HOSTS=videosat.example.lan,192.168.1.50` (jména a adresy, na kterých server otevíráš). Server si certifikát vytvoří sám v datové složce (`tls/`) a obnoví ho před koncem platnosti. Prohlížeč mu ale sám nevěří: z `/admin/certificate.crt` si ho stáhni a na každém zařízení nainstaluj jako důvěryhodný (Android: Nastavení → Zabezpečení → Šifrování a údaje → Instalovat certifikát → Certifikát CA), případně při prvním otevření potvrď výjimku. Firefox pro Android si výjimku může po restartu zapomenout.
- **Tailscale:** `tailscale cert <název-stroje>.<tailnet>.ts.net` vytvoří důvěryhodný certifikát; soubory pak do `VIDEOSAT_TLS_CERT` a `VIDEOSAT_TLS_KEY` (a port třeba `:443`, služba potřebuje právo na něj, nebo `AmbientCapabilities=CAP_NET_BIND_SERVICE`).
- **Vlastní doména** s certifikátem z Let’s Encrypt (DNS výzva), která v domácí síti míří na IP Pi.
- **mkcert:** vlastní certifikační autorita, kterou si nainstaluješ do telefonu a počítače.

Přes https se cookie přihlášení posílá jen šifrovaně (`Secure`).

## Diagnostika projektoru

Otevři `http://<IP>:8080/diag.html` v prohlížeči projektoru (není nikde linkovaná). Ukáže stisky kláves, pohyb a rychlost kurzoru, podporu funkcí prohlížeče, úložiště, rolování, GIF a test velikosti cílů. Výsledky vyfoť, podle nich se ladí hodnoty v `internal/pages/pages.go`.

## Struktura

Mapa balíčků a konvence jsou v [AGENTS.md](../AGENTS.md), návrh a datový model v [DESIGN.md](../DESIGN.md).

## Import titulů

Administrace má stránku **Fronta** (`/admin/importer`): seznam toho, co chceme mít v katalogu (film nebo seriál, další názvy, rok, štítky, dabing, …). Server každou položku najde na přehraj.to (DAFilms, sekce Junior, je záložní zdroj), stáhne obrázky, ze snímků záznamu složí GIF náhled a doplní katalog. Kolekce se spravují v seznamu **Tituly**: zaškrtni tituly a „Přidat vybrané do kolekce“; kolekce je v řádku fialový odznak s ×, kterým titul z kolekce vyřadíš. Titul může být ve více kolekcích. Přidávání a úprava položek je na samostatné záložce **Přidat** (`/admin/importer/add`): jedno textové pole, do kterého vložíš **odkazy na filmy a seriály na csfd.cz nebo themoviedb.org** (jeden na řádek; TMDB potřebuje `VIDEOSAT_TMDB_KEY`): z odkazu se vezme druh, název, rok a další názvy a odkaz se u položky uchová jako zdroj. ČSFD navíc dá anotaci, hodnocení, u seriálu počty dílů v řadách a názvy dílů, a titul propojí s ČSFD. ČSFD nemá API: server čte HTML stránky filmu (a stránky řad), vždy jen tu, na kterou odkazuješ, s pauzou a pod vlastním názvem; vyhledávání na ČSFD se nepoužívá (zakazuje ho `robots.txt`). Obyčejný název (seriál označ na konci „(seriál)“) jde taky, ale hledá hůř. Záložka „Podrobně“ má podrobné nastavení a YAML. Stránka Import ukazuje frontu a u každé položky, co v katalogu už je a co chybí (plakát, preview, délka, díly). U seriálu z odkazu na ČSFD nebo TMDB zná i očekávaný počet dílů, takže ukáže „34 z 69“ a co přesně chybí (např. „díly 2 z 13 (chybí 1x3-13)“); když má přehraj.to jen část dílů, zůstane položka v „Chybí něco“ a opakované zpracování doplní jen to, co přibylo, a umí vybrané položky zpracovat znovu. Seznam se dá plnit i přes API:

```bash
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted" \
    -d '{"link": "https://www.themoviedb.org/movie/8392-tonari-no-totoro", "dub": true}'   # nebo ručně: {"name": "Můj soused Totoro", "kind": "film", "year": 1988}
kat "$VIDEOSAT_URL/api/v1/tmdb/search?q=totoro"         # návrhy z TMDB s adresou, kterou vložit jako link
kat "$VIDEOSAT_URL/api/v1/wanted"                       # co je ve frontě (čeká, běží, selhalo); hotové zmizí
kat -X POST "$VIDEOSAT_URL/api/v1/wanted/process"      # zařadí znovu to, co selhalo nebo chce kontrolu
```

**Akce s vybranými tituly:** v seznamu **Tituly** zaškrtni tituly a v menu vyber akci (i ve formuláři jednoho titulu): **Aktualizovat** doplní, co chybí (rozlišení nahrávek přehraj.to, které se čte z jejich stránek a ukazuje se v seznamu epizod, u filmu v detailu a v API jako `resolution`; nejdřív metadata z ČSFD, je-li titul na ni odkázaný, pak z TMDB: režie, popis, rok, původní název, hodnocení a u seriálů názvy dílů, které mají jen „Díl N“ nebo zbytek názvu souboru; pak obrázky: ostrý plakát z TMDB nebo ČSFD místo malého snímku a nové snímky a GIF náhledy z nahrávek přehraj.to) a zkontroluje odkazy; nic nenahrazuje, skutečné názvy ani ručně nahrané obrázky nepřepisuje. **Reimport** (s potvrzením) titul znovu vyhledá podle zadání, se kterým byl naimportován, a nahradí jeho odkazy, délky a obrázky ze snímků nalezenými nahrávkami; širší plakát, název, štítky a popis zůstanou, díly, které nové hledání nenajde, zůstanou a vypíšou se. Hodí se po opravě hledání nebo když je naimportovaný špatný film; u titulu z DAFilms tak najde nahrávku na přehraj.to. Zamčené tituly přeskočí. **Dohledat zdroje** u seriálu s šedými díly (známe jen jejich název, nahrávka zatím chybí) vyhledá nahrávky k těm dílům a nic jiného nemění. Šedý díl je v katalogu vidět, ale nejde přehrát a přehrávač ho přeskakuje. Akce se zařadí jako úlohy do **Fronty**: úspěšná sama zmizí, zůstane jen to, co selhalo nebo chce kontrolu. Čekající úlohu jde posunout **Na začátek**. U dlouhého importu seriálu ukazuje řádek, který díl se právě hledá, kolik jich je nalezeno a průběh stahování obrázků. Úlohy běží, jen když se nepřehrává video. API: `POST /api/v1/rescan` (`links`, `update`, `reimport`), `GET /api/v1/rescan`.

**Kontrola** (záložka „Ke kontrole“ ve Frontě) nabízí u importu i nahrávky k výběru: u filmu vybranou nahrávku a další možnosti (i ty s nesedící délkou), u seriálu nahrávky jiné délky než díl, třeba kompilace. Film jde přepnout na jinou nahrávku („Použít“), vybranou zamítnout (už se nikdy nevybere) a nahrávku seriálu přiřadit k dílu (například 1x01). Import pak proběhne znovu; když jen doplnil titul, který už v katalogu byl, proběhne jako reimport. Volba se uloží k titulu, takže ji pozdější reimport zopakuje. Nálezy importu jsou v řádku jednou krátkou větou („nalezeno 12 z 156 · chybí 87 dílů · 21 nahrávek jiné délky“) a podrobnosti (které díly, po řadách a po sobě jdoucí díly sloučené do rozsahu) jsou v rozbalovací části „Podrobnosti“. Dále má kontrola tři akce: **Zkusit znovu** (po opravě položky nebo kódu; import, který minule titul založil a ještě nebyl odsouhlasen, ho smaže a naimportuje znovu), **Je to OK** (úloha zmizí a to, co hlásila, třeba chybějící díl, díly, které se nepřidaly, nebo nahrávky jiné délky, se u titulu příště nehlásí) a **Zahodit** (vzdát import: úloha zmizí a titul, který import založil, se smaže). Nic z toho titul nezamyká. **Zámek** („Zamknout před importem“ ve formuláři titulu) je ruční pojistka pro ručně poskládané seriály: import ani reimport na titul nesáhnou, díly se nepřejmenují a titul se nesmaže ani zahozením importu; obrázky a popisné údaje se aktualizují dál.

**Celé řady.** Když seriál zná počet dílů řady (z ČSFD nebo TMDB) a jednotlivých dílů se našlo méně než 80 %, a přitom je na přehraj.to video celé řady (délka 0,6–1,5× součet dílů, třeba „Pingu_S02E01-26“), nastoupí to video jako jediná epizoda řady s názvem „2. řada (celá, 26 dílů)“ a díly řady se nehlásí jako chybějící. Řady, které titul nemá a databáze je zná, se při importu přidají (dřív zůstaly jen v poznámce). Existující řadu s vlastními díly import nikdy nenahrazuje, jen oznámí, že video celé řady našel. Nahradí ji jen reimport titulu, a to když má méně než 80 % dílů s nahrávkou. Řada, která má jen jména dílů, se videem nahradí hned. Nahrávky s rokem v názvu dlouho po začátku seriálu (remake) se nabízejí až na konci kandidátů jako „jiná verze“ a v souhrnu poznámky nejsou.

Import do seriálu, který už v katalogu je, nehádá podle čísel dílů ani podle délky: nové díly přidá jen do řady, jejíž díly v katalogu všechny pocházejí z nahrávek, které hledání našlo; řadu s ručně vloženým dílem (kompilace, jiná verze) a řadu, kterou katalog nemá, nechá být a nalezené díly jen vypíše ke kontrole. Obrázky doplní jen dílům se stejným odkazem. Nahrávky seriálu, jejichž délka neodpovídá dílu (často kompilace), se nezahodí: nepřiřadí se k žádnému číslu, ale objeví se v kontrole s odkazy. U filmu délka rozhoduje dál. Běží, jen když se nepřehrává video, a každý druh úlohy má vlastní počet souběžných úloh (Nastavení → Server a limity). Samo se dělá jen to, že se jednou denně zkontrolují odkazy (Nastavení → Import, `link_check_days`, 0 = nikdy); nefunkční skončí ve Frontě ke kontrole. API: `POST /api/v1/rescan` (`links`, `images`, `metadata`) úlohy zařadí, `GET /api/v1/rescan` je vypíše.

Přehraj.to pustí jen asi 5 dotazů za minutu, import to dodržuje, takže dlouhé seznamy trvají hodiny. Průběh se ukládá (`<data>/import/state.json`), po restartu serveru se pokračuje a už stažené stránky se berou z cache.

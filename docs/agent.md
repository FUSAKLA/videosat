# Plnění katalogu přes API (pro agenta)

Tento dokument říká agentovi (třeba Claude Code), jak do katalogu přidávat filmy, seriály a videa. Katalog ukládá **metadata, obrázek a odkaz** na přehraj.to; video přehrávač streamuje přímo z CDN přehraj.to a nic se neukládá. Soukromé údaje (adresa serveru, token) a preference majitele sem nepatří: jsou v místním souboru `SKILLS.md`, který se necommituje (viz AGENTS.md).

**Nejjednodušší cesta:** vlož odkaz na film nebo seriál na ČSFD (nebo TMDB) do fronty importu (`POST /api/v1/wanted`, viz „Fronta importů“) a server sám najde nahrávky na přehraj.to, stáhne obrázky a titul založí. Ruční zakládání přes `POST /titles` je záloha, když importér titul nenajde, nebo když je odkaz znám.

## Připojení

| Co | Hodnota |
|---|---|
| Adresa | `$VIDEOSAT_URL`, například `http://localhost:8080` při `make run`. Adresu produkce a kde je uložená, zjisti v místním `SKILLS.md` |
| Přihlášení | hlavička `Authorization: Bearer <token>` (`$VIDEOSAT_API_TOKEN`). Token nikdy nepiš do souborů v repozitáři, do commitů ani do výpisů |
| Specifikace | `GET $VIDEOSAT_URL/api/v1/openapi.yaml` (zdroj pravdy o polích a chybách) |

```bash
alias kat='curl -sS -H "Authorization: Bearer $VIDEOSAT_API_TOKEN"'
curl -s $VIDEOSAT_URL/healthz        # odpověď: ok
```

Server může mluvit i https se samopodepsaným certifikátem; pak volej `curl -k` (v Pythonu `ssl._create_unverified_context()`). Obyčejné `http` na https portu vrací `400 Bad Request`, takže při `400` nebo chybě TLS zkus druhý tvar adresy.

## Pravidla, která platí vždy

1. **Nejdřív zkontroluj, co už v katalogu je.** `kat "$VIDEOSAT_URL/api/v1/titles?q=<název>"` (hledá bez diakritiky a bez ohledu na velikost písmen v názvu, původním názvu a popisu). Duplicitu nevytvářej.
2. **Odkaz musí být unikátní** napříč tituly i epizodami. Při duplicitě API vrátí `409` s `error.existing` (`id`, `name`, `title_id`). Neobcházej to, řekni uživateli, že titul už v katalogu je.
3. **Odkaz musí vést na stránku s přehráním toho správného videa.** Ověř ho (viz „Ověření odkazu"). Neodhaduj URL, vezmi ji z výsledků hledání.
4. **Nevymýšlej metadata.** Rok, délku, věkovou hranici a popis vezmi ze stránky titulu. Co nenajdeš, nech prázdné (vynech pole). Hodnocení ČSFD je procento: zapiš ho jen, když ho opravdu vidíš na stránce ČSFD, a přidej `csfd_url`.
5. **Texty piš česky**, názvy polí a API anglicky. Popis stručně (1–3 věty, max. 2000 znaků), vlastními slovy, nekopíruj dlouhé anotace.
6. **Štítky** malými písmeny, krátké, max. 20 na titul. Zjisti existující sadu z `GET /api/v1/tags` a znovu používej stejné štítky; nové přidávej střídmě. Franšízy a série patří do kolekcí, ne do štítků.
7. **Jazyk:** `audio_lang` dvoupísmenný kód (`cs`, `sk`, `en`, `de`…), `is_dubbed: true` jen u dabingu, `subtitle_langs` seznam kódů titulků. Jakou verzi preferovat (dabing, originál s titulky), rozhoduje majitel; nevíš-li, zeptej se, a pokud existuje jen jiná než žádaná verze, vezmi ji jen jako náhradu a v soupisu to uveď.
8. **Před hromadným přidáním (víc než 5 titulů) ukaž uživateli seznam a nech ho potvrdit.**
9. Po zápisu **ověř výsledek** `GET /api/v1/titles/{id}` a v odpovědi uživateli uveď název, typ, odkaz a případná upozornění.
10. Slušně k webům: žádné paralelní stahování, mezi dotazy pauza, respektuj `robots.txt`. Nepřihlašuj se pod cizími účty a nic neobcházej (platby, DRM).

Autorská práva: katalog jen odkazuje na originální weby (přehraj.to obsahuje uživatelské nahrávky, DAFilms je placený katalog). Odkazy vybírá a odpovídá za ně majitel katalogu; u pochybného zdroje (např. zjevně nelegální nahrávka čerstvého filmu) to uživateli řekni a nepřidávej bez jeho souhlasu.

## Zdroje a jak v nich hledat

**Priorita zdrojů: 1. přehraj.to, 2. DAFilms jen když titul na přehraj.to není.** Titul z přehraj.to umí katalog přehrát ve vlastním přehrávači (stream z CDN, s pamatováním pozice a dalším dílem), kdežto DAFilms jen odkazuje na web (stream je chráněný DRM). Dokumentární a autorské filmy, které na přehraj.to nejsou, patří na DAFilms. Postup pro každý titul:

1. Je to běžný film nebo seriál? Zapiš ho do fronty importů (níže). Server ho najde na přehraj.to sám a když tam není, zkusí DAFilms Junior.
2. Není ani tam? Zkus DAFilms mimo Junior: `site:dafilms.cz <název>` a otevři stránku titulu.
3. U každého titulu v závěrečné zprávě uveď, ze kterého zdroje je, a které se nenašly na přehraj.to.

Web DAFilms je pro vyhledávání nepohodlný, proto **hledej přes webový vyhledávač s omezením na doménu** a stránku titulu pak otevři přímo.

- **DAFilms** (`dafilms.cz`, `dafilms.com`): dokumentární a autorské filmy. Na stránce filmu je název, původní název, režisér, rok, délka, země, anotace a obrázek. Dostupnost (zdarma / předplatné / půjčení) zapiš do popisu nebo štítku jen tehdy, když ji na stránce ověříš.
- **přehraj.to** (`prehraj.to`): sdílené nahrávky, pro jeden film jich bývá víc. Hledání: `https://prehraj.to/hledej/<dotaz>` (serverově renderované HTML bez JS) nebo `site:prehraj.to <název> <rok>`. Vyber kandidáta podle shody názvu a roku, **délky odpovídající filmu** (bez trailerů a ukázek), kvality a požadovaného jazyka. **Český dabing poznáš** podle názvu nahrávky (`CZ dabing`, `cz dab`, `dabing`, `CZ`) nebo popisu na stránce; „titulky“/„CZ tit“ není dabing. Nahrávku bez označení jazyka nebraj jako dabovanou, dokud to neověříš. Při nejistotě předlož uživateli 2–3 kandidáty (název, délka, kvalita, odkaz).
- **Metadata navíc** (rok, původní název, věk, popis) bere agent ze stránky titulu nebo jiného ověřitelného zdroje. **ČSFD agent nečte ani na něm nehledá:** `robots.txt` ČSFD zakazuje vyhledávání a pro `ClaudeBot` celý web. Použij odkaz na ČSFD jen tehdy, když ho dal uživatel; stránku si přečte server sám, jednu za dotaz, s pauzou. Procenta z ČSFD nezapisuj z paměti.

**Jak číst výsledky přehraj.to:** každý výsledek je blok `video__picture--container` s odkazem `href="/<slug>/<16 hex znaků>"` (celá adresa je `https://prehraj.to` + href), `title="<název nahrávky>"`, délkou ve tvaru `00:06:58` a velikostí. Na jeden dotaz přijde jen několik výsledků, proto u seriálů **hledej každý díl zvlášť** (`Pavouk Lukáš 12. díl`). Název nahrávky obvykle nese číslo dílu i jeho jméno: do `number` dej číslo, do `name` jen jméno dílu.

Ke každé nahrávce jsou na `thumb.prehrajto.cz` snímky (`.../<16hex>/1.jpg` až `N.jpg`; adresu vezmi z `<img>` v bloku, nekonstruuj ji). Hodí se jako **obrázek epizody** (`poster_file` u dílu) a z několika snímků jde složit krátký **GIF náhled** (`preview_file`). Použij je jen pro epizody přehraj.to.

Pole `source` (`prehrajto`, `dafilms`, `other`) se odvodí na serveru z URL, neposílej ho.

## Ověření odkazu

```bash
curl -sSIL -o /dev/null -w '%{http_code} %{url_effective}\n' --max-time 20 "<url>"
```

`200` (po přesměrováních) znamená, že stránka existuje. **Přehrání ověřit nelze** (přehrávač je v prohlížeči) a některé weby HEAD blokují (pak zkus `GET` s `-r 0-0`). Pokud odkaz vypadá rozbitě, nepřidávej ho a řekni to.

## Ověření obsahu dílu podle úvodního titulku

Když majitel hlásí, že jména dílů nesedí s obsahem (vydání na přehraj.to čísluje jinak, míchá řady, má useknuté díly; tak tomu bylo u Ferdy Mravence), dá se obsah nahrávky ověřit bez přehrávání: mnoho seriálů ukazuje název dílu v obraze krátce po úvodu. Postup dělej jen na žádost majitele, u jednoho titulu, s pauzou mezi nahrávkami (stránky nahrávek nejsou v limitu hledání, ale nejde o automatické procházení):

1. **Adresa videa.** Stránka nahrávky má v přehrávači zdroje `{ file: "https://….mp4", … label: '480p' }` (viz `videodl.ExtractSource`). Vezmi tu s nejnižším rozlišením, na snímek stačí.
2. **Jeden snímek.** `ffmpeg` (je v devcontaineru) skočí na čas přes HTTP range a celé video nestahuje:
   ```bash
   ffmpeg -loglevel error -ss 55 -i "<mp4>" -frames:v 1 -vf scale=480:-1 -y f01.jpg
   ```
   Čas titulku se mezi verzemi liší (u Ferdy 0:48 až 1:05, verze se značkou „Ferdy Cartoons“ mají delší úvod): když na snímku název není, vezmi několik časů (30, 40, 48, 55, 62, 70 s) a hledej dál kolem titulků „Podle knihy…“.
3. **Přečti snímky.** Slož je do přehledu (`ffmpeg … -filter_complex "…xstack=inputs=6:layout=0_0|w0_0|w0+w1_0|0_h0|w0_h0|w0+w1_h0"`), ať jich je v jednom obrázku víc, a název každé nahrávky porovnej se seznamem dílů (ČSFD, TMDB, SerialZone). Zapiš si i délku nahrávky: o hodně kratší než díl znamená useknutou.
4. **Délka není důkaz.** Díly mívají skoro stejnou délku; u Ferdy měly různé díly délku shodnou na vteřinu. O díle rozhoduje jen přečtený název.
5. **Oprava v katalogu** (po souhlasu majitele, se zálohou `GET /titles/{id}` do `dev-data/backups/`): odkaz je unikátní, takže nejdřív díly, které nahrávku mění, vyprázdni (`PATCH /episodes/{id}` s `{"url":"","runtime_min":null,"resolution":null,"poster_file":null,"preview_file":null}`), pak nahrávky přiřaď správným dílům (`url`, `runtime_min`). Díly bez správné nahrávky zůstanou šedé (jen jméno), useknutou nahrávku použij jen tam, kde celá není.
6. **Zamkni titul** (`PATCH /titles/{id}` s `{"locked":true}`), aby ho další import nepřeskládal, a pusť aktualizaci (`POST /rescan` s `{"title_ids":[id],"update":true}`), která k přesunutým dílům doplní obrázky a rozlišení.

Po reimportu, který dopadl špatně, jde titul vrátit do stavu před ním: `POST /api/v1/titles/{id}/undo-reimport` (snímek se drží 30 dní, jen poslední reimport).

## Obrázky

API obrázek **nekonvertuje**, jen kontroluje limity. Zmenši a ořízni ho předem.

| Druh (`kind`) | Formát | Limit | Poznámka |
|---|---|---|---|
| `poster` hlavní obrázek | JPEG, PNG, WebP | max. 1 MB, delší strana max. 1200 px | ideálně 16:9 (screenshot, backdrop); jiný poměr se na střed ořízne |
| `preview` GIF náhled | GIF | max. 1,5 MB, delší strana max. 480 px | volitelný, krátká smyčka (~3–5 s) |
| `background` pozadí | JPEG, PNG, WebP | nahrát lze až 20 MB; server ho sám zmenší na ≤ 1920 px a ≤ 2 MB | jen pro pozadí katalogu |

Aktuální limity: `kat $VIDEOSAT_URL/api/v1/admin/stats` (pole `limits`).

Příprava obrázku v Pythonu s Pillow (zmenšení a ořez na 16:9, JPEG ≤ 1 MB):

```bash
python3 - in.jpg poster.jpg <<'PY'
import os, sys
from PIL import Image
src, dst = sys.argv[1:3]
im = Image.open(src).convert("RGB")
w, h = im.size
tw, th = (w, int(w * 9 / 16)) if w / h < 16 / 9 else (int(h * 16 / 9), h)   # největší výřez 16:9 ze středu
l, t = (w - tw) // 2, (h - th) // 2
im = im.crop((l, t, l + tw, t + th))
im.thumbnail((1200, 1200))
q = 85
while True:
    im.save(dst, "JPEG", quality=q, optimize=True)
    if os.path.getsize(dst) <= 900_000 or q <= 40: break
    q -= 8
PY
```

GIF náhled ze snímků (Pillow, ≤ 480 px a ≤ 1,5 MB): načti snímky `1.jpg`…`N.jpg`, `thumbnail((480, 480))`, `frames[0].save("preview.gif", save_all=True, append_images=frames[1:], duration=400, loop=0, optimize=True)`; když je GIF větší než limit, zmenši rozměr nebo ubyň snímků. Jde to i přes ffmpeg nebo ImageMagick, jsou-li k dispozici.

Obrázek stáhni z oficiální stránky titulu (plakát, snímek), ne z náhodných zdrojů. Zdroj obrázku nikde neukládej, API ho nezná.

Nahrání jednoho souboru (pole `kind` musí být **před** `file`):

```bash
kat -F kind=poster -F file=@poster.jpg "$VIDEOSAT_URL/api/v1/media"
# → {"file":"3f9c1a….jpg","kind":"poster","bytes":…,"width":…,"height":…,"url":"/media/3f9c1a….jpg"}
```

Hromadně přes rsync do složky `incoming/` v datovém adresáři serveru:

```bash
rsync -av ./out/ <cíl>/incoming/
kat -X POST "$VIDEOSAT_URL/api/v1/media/import"          # všechny soubory; .gif = preview, ostatní = poster
# odpověď: {"imported":[{name,file,kind,…}],"rejected":[{name,reason}]}
```

Odmítnuté soubory zůstanou v `incoming/` s důvodem. Do titulu se obrázek přiřadí názvem souboru z odpovědi (`poster_file`, `preview_file`).

## Ruční přidání titulu

Vstup od uživatele: název, nebo režisér („přidej filmy od Jana Švankmajera“), případně konkrétní odkaz.

1. **Upřesni zadání**, když je nejednoznačné: stejný název mají víc děl (seriál i film, starší a novější zpracování), podobný název je jiný seriál (**Mlsné medvědí příběhy** ≠ **Mlsné medvědí recepty**), „filmy od režiséra“ (vezmi celovečerní filmy z ověřené filmografie, krátké a dokumentární uveď zvlášť). **Předlož soupis s rokem a zdrojem k odsouhlasení dřív, než cokoli zapíšeš.** Nejistotu neřeš odhadem.
2. **Zkontroluj katalog** (`GET /titles?q=`). Co tam je, přeskoč.
3. **Najdi tituly** a u režiséra sestav filmografii a předlož tabulku (název, rok, délka, kde je dostupný), je-li titulů víc než 5.
4. **Pro každý titul najdi odkaz** na přehraj.to a/nebo DAFilms a ověř ho.
5. **Sesbírej metadata a obrázek**, obrázek zmenši a nahraj.
6. **Vytvoř titul** (film/video níže, seriál v další sekci).
7. **Ověř a ohlas:** pro každý titul `GET /titles/{id}`, shrň, co bylo přidáno, co přeskočeno (duplicita) a co se nepovedlo najít.

### Film nebo video

```bash
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/titles" -d '{
  "type": "film",
  "name": "Něco z Alenky",
  "original_name": "Něco z Alenky",
  "description": "Surrealistická adaptace Alenky v říši divů.",
  "year": 1988, "age_min": 12,
  "audio_lang": "cs", "is_dubbed": false, "subtitle_langs": ["en"],
  "url": "https://prehraj.to/…", "runtime_min": 86,
  "csfd_percent": 80, "csfd_url": "https://www.csfd.cz/film/…",
  "poster_file": "3f9c1a….jpg", "preview_file": "8a77b0….gif",
  "tags": ["animovaný", "klasika"]
}'
```

Povinné: `type` (`film` | `video`), `name`, `url`. `runtime_min` 1–600. Odpověď `201` obsahuje detail s `id`.

### Seriál s řadami a epizodami (jedno volání, atomicky)

```bash
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/titles" -d '{
  "type": "series", "name": "Pohádky z mechu a kapradí", "audio_lang": "cs", "age_min": 3,
  "tags": ["animovaný", "klasika"], "poster_file": "…jpg",
  "seasons": [
    {"number": 1, "episodes": [
      {"name": "Díl 1", "url": "https://prehraj.to/…", "runtime_min": 11, "poster_file": "…jpg", "preview_file": "…gif"},
      {"name": "Díl 2", "url": "https://prehraj.to/…", "runtime_min": 12}
    ]}
  ]
}'
```

U seriálu **nesmí** být `url` ani `runtime_min` na úrovni titulu, ty patří epizodám. Každá epizoda může mít vlastní `poster_file` a `preview_file` (soubory z `POST /media`); bez nich se použije obrázek seriálu. Selže-li jedna epizoda (duplicita, špatná URL), nezapíše se nic a odpověď říká, která.

Díl, který znáš jen podle názvu (nemá zdroj), založ bez `url` (nebo s prázdným): v katalogu je šedý, nejde přehrát a další díl i automatické přehrávání ho přeskočí.

### Doplnění epizod do existující řady

```bash
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/seasons/5/episodes?dry_run=true" -d '{"episodes":[…]}'   # zkouška, nic nezapíše
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/seasons/5/episodes" -d '{"episodes":[…]}'
```

Chybějící `number` se dopočítá. `?dry_run=true` vrátí `200` s `conflicts[]` a `errors[]` (index položky). Při duplicitě bez `?skip_duplicates=true` se nezapíše nic (`409`); s ním se duplicity přeskočí a odpověď `201` má `created[]` a `skipped[]`. Novou řadu přidáš `POST /titles/{id}/seasons` (`{"number": 2}`).

### Oprava a mazání

`PATCH /titles/{id}` je JSON merge: vynechané pole se nemění, `null` pole vymaže, `tags` nahradí celý seznam, `type` se nemění. Mazání (`DELETE`) dělej jen na výslovnou žádost uživatele.

### Chyby

Tělo `{"error":{"code","message","fields"}}`: `400 validation_failed` (`fields` říká, které pole), `401 unauthorized`, `404 not_found`, `409 duplicate` (`existing`), `413 too_large`, `415 unsupported_media`. Chyby polí oprav a zkus znovu, neobcházej je.

## Fronta importů (`/api/v1/wanted`)

Pro **hromadné** naplnění katalogu nehledej po jednom titulu ručně. Zapiš, co uživatel chce, do fronty a nech server, ať to najde. Každá položka je úloha: server ji hledá nejdřív na přehraj.to, pak na DAFilms (sekce Junior), stáhne obrázky, ze snímků záznamu složí GIF náhled a doplní katalog. Přehraj.to pustí jen asi 5 dotazů za minutu, import to dodržuje a běží na pozadí (u dlouhých seznamů hodiny). Průběh se ukládá a po restartu serveru se pokračuje.

**Nejlepší způsob přidání je odkaz na stránku titulu na csfd.cz nebo themoviedb.org.** Server z něj přečte druh (film/seriál), jméno, rok a další názvy, hledá pod nimi na přehraj.to a odkaz uchová u položky (`link`). Odkaz na **ČSFD** (`https://www.csfd.cz/film/<id>-<název>/`) navíc dá anotaci, hodnocení, u seriálu počty dílů v řadách a názvy dílů a titul se propojí s ČSFD (`csfd_url`); funguje bez klíče k TMDB. Odkaz na **TMDB** vyžaduje `VIDEOSAT_TMDB_KEY` na serveru, a podle `tmdb` id se pak berou režie, popis a rok. Odkaz najdeš vyhledáváním v katalogu (`GET /api/v1/tmdb/search?q=<název>` vrací návrhy s adresou v poli `url`) nebo na webu. **Když je shoda nejednoznačná (víc titulů stejného jména, různé roky), ukaž uživateli kandidáty a nech ho vybrat.** Odkaz na ČSFD použij jen tehdy, když ho dal uživatel (viz výše).

```bash
kat "$VIDEOSAT_URL/api/v1/tmdb/search?q=Pan+Tau"                              # návrhy: id, druh, název, rok, popis, url
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted" \
    -d '{"link": "https://www.themoviedb.org/tv/66222-mikulasovy-patalie"}'     # přidá položku podle stránky na TMDB
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted" \
    -d '{"link": "https://www.themoviedb.org/movie/12477", "dub": true, "tags": ["animovaný", "japonský"]}'   # co zadáš navíc, se zachová
```

Bez odkazu (titul na TMDB není) zadej položku ručně:

```bash
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted" \
    -d '{"name": "Můj soused Totoro", "kind": "film", "aka": ["Totoro"], "year": 1988, "dub": true, "min_min": 60, "tags": ["animovaný", "japonský"]}'
kat -X POST "$VIDEOSAT_URL/api/v1/wanted/process"                 # zařadí znovu všechno, co selhalo, chce kontrolu nebo je pozastavené
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted/process" -d '{"keys": ["film:muj-soused-totoro"]}'   # jen tuto položku
kat "$VIDEOSAT_URL/api/v1/wanted"                                  # co ve frontě zrovna je: čeká, běží, pozastaveno, chyba, ke kontrole
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted/accept" -d '{"keys": ["film:muj-soused-totoro"]}'    # „Je to OK“: zmizí, nahlášené se příště nehlásí
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted/discard" -d '{"keys": ["film:muj-soused-totoro"]}'   # „Zahodit“: zmizí i titul, který import založil
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted/film:muj-soused-totoro/pick" -d '{"url": "https://prehraj.to/…"}'               # tuhle nahrávku (film)
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted/series:krtek/pick" -d '{"url": "https://prehraj.to/…", "episode": "1x01"}'   # nahrávku (i kompilaci) k dílu
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/wanted/film:muj-soused-totoro/pick" -d '{"url": "https://prehraj.to/…", "reject": true}'  # tuhle nikdy
kat -X POST -H 'Content-Type: application/json' "$VIDEOSAT_URL/api/v1/rescan" -d '{"title_ids": [12], "reimport": true}'   # reimport titulu (zamčený se přeskočí)
```

Pole položky (povinné jsou `name` a `kind`, nebo místo nich `link`): `title` (název v katalogu), `kind` (`film` | `series`), `source` (`auto` = přehraj.to a pak DAFilms, `dafilms`, `prehraj`), `aka` (další názvy), `exclude` (slova, která nahrávka nesmí obsahovat), `tags`, `lang` (`-` = bez jazyka), `desc`, `year`, `age`, `dub` (upřednostnit dabing), `eps` (počty dílů řad, např. `"26,26"`, nebo `auto`), `min_min` (film: nejmenší délka záznamu v minutách), `link` (adresa stránky titulu na TMDB nebo ČSFD) a `tmdb` (id na TMDB; podle něj se bere režie, popis a rok bez hádání). Klíč položky je `<druh>:<název bez diakritiky se spojovníky>`, např. `film:muj-soused-totoro`; `PUT /wanted/{klíč}` položku nahradí, `DELETE` ji ze seznamu odebere (co už je v katalogu, zůstane).

Stav položky (`status`): `queued` (čeká), `running` (běží, `detail` říká, co se děje), `paused`, `failed` (nenalezeno nebo chyba, důvod je v `detail`) a `review` (naimportováno, ale něco chce kontrolu, například nejistá shoda). **Úspěšně naimportovaná položka z fronty zmizí, je v katalogu**, takže prázdná fronta znamená hotovo; co v titulu chybí (obrázky, délka), ukazuje seznam Tituly. Zpracování znovu (`/wanted/process`) hledá bez cache stránek a doplní jen to, co v katalogu chybí, nic nepřepisuje; import, který titul sám založil a ještě nebyl odsouhlasen (`accept`), ho přitom smaže a založí znovu. Ke kontrole a k chybám nese položka v administraci nahrávky k výběru (u filmu vybraná a další možnosti, u seriálu nahrávky jiné délky, třeba kompilace); vybrat nebo zamítnout je jde přes `/pick`. Volba se uloží k položce i k titulu, takže ji pozdější reimport zopakuje.

`POST /api/v1/rescan` umí i `{"sources": true}` (volitelně `title_ids`): zařadí hledání nahrávek k šedým dílům u seriálů, které je mají; nic nenahrazuje a zamčené přeskočí. **Reimport** (`reimport`) titul znovu vyhledá podle uloženého zadání a nalezené nahrávky nahradí odkazy, délky a obrázky ze snímků (širší plakát, název, štítky a popis zůstanou; díly, které hledání nenajde, zůstanou a vypíšou se). Zamčený titul (`locked`) import ani reimport nezmění.

Pravidla:

1. **Do seznamu dávej jen to, co uživatel chce.** Nejednoznačné názvy (víc seriálů téhož jména, různé řady) dej uživateli k rozhodnutí. U filmů zadej `year` a `min_min`, jinak se může spárovat krátký film stejného jména z DAFilms.
2. Po běhu zkontroluj `GET /wanted` (zůstane tam jen to, co selhalo nebo chce kontrolu) a hotové tituly v katalogu: **ověř vybranou nahrávku a jazyk**, hlavně u položek s poznámkou o chybějícím dabingu a u seriálů s chybějícími díly (`detail`). Výběr z přehraj.to je heuristika (dabing, kvalita, velikost, délka).
3. Špatně vybranou nahrávku oprav přes `/pick` (vybrat jinou, nebo `reject`), chybějící díly přes `exclude`, `aka`, `eps` a zpracování znovu. Ručně poskládaný seriál oprav ručně přes API (`PATCH /episodes/{id}`) a pak ho zamkni (`PATCH /titles/{id}` s `"locked": true`), ať ho import nepřepíše.
4. Štítky z ČSFD sjednoť s existující sadou (`GET /tags`) přes `PATCH /titles/{id}`, ať jich není zbytečně mnoho.
5. Token ani soubory z importu nikam do repozitáře neukládej.

Uživatel seznam vidí a upravuje v administraci na stránce **Fronta** (`/admin/importer`).

## Pozadí a motiv katalogu (volitelně)

Fotka pod projektor: nahraj s `kind=background` (JPEG/PNG/WebP, až 20 MB, server zmenší sám) a nastav `PATCH /api/v1/settings` s `{"background_file": "<file>"}` (`null` pozadí odebere). Motiv `{"theme": "dark"|"light"}`, procházení seznamů `{"paging": "pages"|"scroll"}`. Totéž jde klikáním v administraci.

## Co agent nedělá

- Nemaže ani nepřepisuje existující tituly bez výslovné žádosti.
- Nepřidává odkazy, které neověřil.
- Neukládá PIN ani token do souborů v repozitáři.
- Nespouští server na internet ani nemění jeho konfiguraci.

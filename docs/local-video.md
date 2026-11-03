# Návrh: lokální videa (stažení z přehraj.to a vlastní přehrávač)

Stav: **spike hotový, fáze 1 až 3 a streamování implementované** (stahovač `internal/videodl`, migrace `0012`, `GET /video/{file}`, přehrávač `/watch`, administrace). Zbývá test na skutečném projektoru, dokumentace (fáze 4) a ověření kodeku nad rámec kontejneru. Změna rozsahu: dnes aplikace video nestahuje, neproxuje ani nehostí (README a DESIGN to uvádějí jako „co není“). Tato funkce to mění, ale jen pro tituly, které majitel výslovně označí.

## Cíl

U vybraných titulů mít video uložené lokálně na Raspberry Pi a pustit ho vlastním přehrávačem v prohlížeči projektoru. Originální odkaz na přehraj.to zůstává a jde na něj kliknout. Výchozí je **nestahovat nic**.

## Rozhodnutí

| Téma | Rozhodnutí |
|---|---|
| Výchozí stav | Nestahuje se. Stažení se zapíná ručně na titulu. |
| Kdy zapnout | Při přidání i zpětně u titulů, které už v katalogu jsou. Stačí URL epizody, kterou katalog už má. |
| Granularita | Titul (u seriálu všechny díly), případně jednotlivý díl. Hromadně z administrace. |
| Kvalita a komprese | **Bez překódování a bez komprese.** Stahuje se soubor tak, jak je. |
| Formát | Jen to, co projektor přehraje (mp4, H.264, AAC). Zatím se ověřuje jen kontejner (box `ftyp`), kodek ne; ověří se z hlavičky souboru, ne překódováním (Pi 3 na to nestačí). Nevyhovující soubor se nestáhne a titul zůstane na odkazu na originál. |
| Úložiště | Externí disk (SSD/HDD, cca 500 GB až 1 TB) připojený k Pi, souborový systém ext4. Složka `KATALOG_VIDEO_DIR`. |
| Strop místa | `KATALOG_VIDEO_MAX_GB` (výchozí: rezerva podle volného místa). Při dosažení stahování stojí. |
| Záloha | **Žádná.** Při ztrátě disku se videa stáhnou znovu. |
| Zdroj souboru | **Jen přehraj.to.** DAFilms (předplatné je streamování chráněné DRM, stažení je samostatný placený nákup) a YouTube jsou mimo rozsah; tituly z nich zůstávají na odkazu na originál. |
| Tituly z DAFilms | Lze ručně přiřadit nahrávku z přehraj.to jako zdroj souboru; výběr schvaluje majitel, automaticky se nepáruje. |
| Přihlášení k přehraj.to | **Žádné.** Stahuje se bez účtu, bez hesel a cookies. Platí omezení neplaceného přístupu (rychlost, limity), takže stažení může být pomalé a u některých nahrávek nemusí jít vůbec. |

## Kolik místa

Z reportů importu: všechny dnes vybrané nahrávky (523 ks) mají dohromady zhruba **190 GB** (největší: Ovečka Shaun 40, Mikulášovy patálie 36, Bořek stavitel 29 GB). Číslo je pro nahrávky vybrané kvůli nejvyšší kvalitě, ne velikosti. Disk 500 GB tedy stačí na celý katalog i s rezervou. Díl Mach a Šebestová má kolem 650 MB na 8 minut.

## Neznámé, které musí rozhodnout spike

1. **Přístup bez přihlášení.** Dá se bez účtu získat odkaz na stažení, nebo je před ním captcha, čekání či jiná překážka? Pokud ne, návrh nemá smysl.
2. **Přímý odkaz na soubor.** Je na stránce záznamu dostupný bez účtu a jak ho získat?
3. **Rychlost a omezení** bez účtu (limit dotazů, rychlost stahování, velikost, souběžná stahování). Díl 650 MB nebo film několik GB musí jít stáhnout v rozumném čase.
4. **Kodeky** typických nahrávek (mp4/H.264 nebo `.avi`, `.mkv`, H.265).
5. **Co umí projektor.** Do `/diag.html` přidat test `canPlayType` pro mp4/H.264, H.265, WebM, AAC.

Spike: jeden díl od stránky záznamu po soubor na disku a jeho přehrání na projektoru. Bez kladného výsledku se dál nepokračuje.

### Výsledek spiku (2026-11-03, bez přihlášení, jeden film)

- **Odkaz je na stránce záznamu bez účtu.** Přehrávač dostane v inline skriptu `sources = [{ file: "https://pf-storage…premiumcdn.net/…mp4?token=…&expires=…&signature=…", label: '720p' }]`. Odkaz je podepsaný a s `expires`, takže se bere čerstvý těsně před stažením, ne z DB.
- **Odkaz je přesměrování (302)** na jiný server úložiště; stahovač musí následovat `Location`.
- **Soubor:** `video/mp4`, `ftyp mp42` s `avc1` (H.264), `Accept-Ranges: bytes`, 1,17 GB u filmu s 86 minutami. Navazování přes `Range` funguje.
- **Rychlost bez účtu:** vzorek 30 MB šel rychlostí asi 11,8 MB/s, tedy film za zhruba 100 s. Limit se neprojevil.
- **Tlačítko „Stáhnout soubor“** na stránce vyžaduje registraci. Nepoužíváme ho, bere se přímý zdroj přehrávače, tedy to, co si stáhne každý přehrávající prohlížeč.
- **Kvalita:** nabízí se jen `720p`, i když název nahrávky uvádí 1080p. Bez účtu tedy asi 720p. Nutno brát v úvahu u výběru nahrávky.
- Zbývá: zvuk (AAC) a test přehrání na projektoru, dlouhodobá spolehlivost a limity při větším počtu stažení.

## Architektura

### Data
- Nová tabulka `local_videos` (jeden řádek na film nebo epizodu; `episode_id` je u filmu NULL) se `status` (`queued | downloading | done | failed`), `file`, `bytes`, `total` a `error`. Kdo řádek nemá, nestahuje se (`none`).
- Titul dostane příznak `download` (zapnuto ručně). Změna příznaku zařadí díly do fronty, vypnutí ho zruší a nabídne smazání souborů.
- Migrace `0012`. Původní `url` zůstává beze změny.

### Stahovač (`internal/importer` nebo samostatný balíček)
- Vlastní fronta stahování, **jedno stahování naráz**, oddělená od fronty importu titulů a nezávislá na limitu 5 dotazů za minutu na stránky. Dlouhé stahování tak import nezdržuje.
- Velikost čekajících videí si služba zjistí na pozadí (jeden dotaz na první bajt, s pauzou 2 s), takže fronta ukazuje odhad času u každého videa i pro celou frontu. Odhad vychází z naměřené rychlosti běžícího (nebo posledního) stahování; dokud žádné neběželo, ukáže se jen velikost.
- Stahuje do `<VIDEO_DIR>/.part/<id>`, umí navázat (`Range`), před startem kontroluje volné místo a strop, po dokončení ověří velikost a formát, soubor přejmenuje a zapíše do DB (soubor a záznam vznikají spolu).
- Název souboru generuje server (stejné pravidlo jako u médií), žádné cesty od klienta.
- Při startu serveru se zbytky v `.part` buď doplní, nebo smažou a rozpracované záznamy vrátí do fronty.
- Chyba nebo nevyhovující formát: `failed` s důvodem, titul dál funguje přes odkaz na originál.

### Servírování a přehrávání
- `GET /video/{file}` přes `http.ServeContent` (podpora `Range`, `Cache-Control`), bez výpisu adresáře, jen běžné soubory.
- Stránka `/play/{episode|title}` s `<video>` a vlastním `web/js/player.js` (CSP zakazuje inline). Ovládání podle pravidel pro kurzor projektoru: velké ▶/⏸, ±10 s, Zpět, čas. Bez textových polí.
- Pi soubor jen servíruje, přehrává ho prohlížeč projektoru.

### UI
- Dlaždice a řádky dílů: je-li soubor `done`, ▶ vede na `/play/…` a vedle je menší „Originál“ na přehraj.to. Jinak beze změny.
- Detail filmu a seriálu: totéž.
- Hromadné zapnutí a vypnutí stažení v seznamu titulů v administraci.
- Administrace, stránka **Fronta**: dvě záložky, Import titulů (`/admin/importer`) a Stahování videí (`/admin/downloads`, vidět jen při zapnutém `KATALOG_VIDEO_DIR`). U stahování: co běží a kolik je hotovo, co čeká, co selhalo a proč (Zkusit znovu), Pozastavit a Zrušit; obsazené místo.
- Nastavení: obsazené místo na disku, strop, tlačítko smazat stažené soubory.

### API
- Tituly a epizody vrací `local` (bool) a `local_url` (když je soubor hotový).
- Zápis: `PATCH /titles/{id}` s `download`, `POST /titles/{id}/download` (zařadit) a `DELETE /titles/{id}/download` (smazat soubory). Změny do `openapi.yaml` a testu shody.

### Konfigurace a provoz
- Nové proměnné: `KATALOG_VIDEO_DIR`, `KATALOG_VIDEO_MAX_GB`. Žádné přihlašovací údaje.
- Systemd: přidat `VIDEO_DIR` do `ReadWritePaths`; disk připojit přes `fstab` s `nofail`, aby se Pi bez disku vůbec zavedlo.
- Zálohování se videí netýká (`catalog.db` a `media/` zůstávají).
- Zapnutí funkce jen s nastavenými údaji a existující složkou, jinak je stahování vypnuté a UI volbu nenabízí.

## Nastavení v administraci

Nastavení → **Videa**: složka pro uložená videa, „Ukládat videa na disk“ a „Streamování“. Ukládá se do databáze (`settings`), platí hned bez restartu a má přednost před proměnnými `KATALOG_VIDEO_DIR` a `KATALOG_STREAM`, které jsou jen výchozí hodnoty (složka z prostředí zároveň zapne stahování). Složka se při uložení ověří (úplná cesta, existuje, jde zapisovat). Vypnutí stahování nemaže nic: uložená videa se dál přehrávají, dokud složka existuje.

Nastavení → **Přístup**: změna PINu administrace a vygenerování nového API tokenu. Uložené jsou jen otisky (PIN pbkdf2-sha256, token SHA-256) a mají přednost před `KATALOG_ADMIN_PIN` a `KATALOG_API_TOKEN`. Nový token se ukáže jednou. Po změně PINu se ostatní přihlášení odhlásí. `KATALOG_ADMIN_PIN` může obsahovat i hash místo PINu (`katalog hash-pin <PIN>`), takže PIN není v souboru čitelný. Klíč k TMDB je v Nastavení → TMDB (v databázi, nešifrovaně, je tedy i v záloze). Pokud se zapomene, `katalog reset-auth` smaže uložené otisky a platí zase hodnoty z prostředí.

## Ostatní nastavení, API a restart

Nastavení → **Server a limity** obsahuje i hodnoty, které byly dřív v kódu: časové limity serveru, pauzy a počet úloh importu, limity obrázků, rezervu disku a pauzu mezi stahováními, strop místa, limity přihlášení a volbu „Při přehrávání pozastavit import a stahování“. Vedle každého je výchozí hodnota (z prostředí) a štítek **hned** (platí po „Uložit a použít“) nebo se projeví až po restartu; čekající změny se vypisují nahoře. Tlačítka: **Uložit**, **Uložit a použít** (použije jen to, co jde hned) a **Uložit a restartovat** (program se spustí znovu, stejné PID, stránka počká a vrátí se).

Totéž umí API (token): `GET /api/v1/config` (hodnoty, výchozí, co běží, `pending`, `restart_needed`), `PATCH /api/v1/config[?apply=true]` s objektem `klíč: hodnota` (všechno nebo nic, neplatné vrací 400), `POST /api/v1/config/reload` a `POST /api/v1/restart`. Tajné věci (PIN, token, klíč k TMDB) tam nejsou.

**Administrace bez přihlášení:** Nastavení → Přístup → „Vypnout přihlášení do administrace“ (potvrdí se aktuálním PINem). Hodí se jen v důvěryhodné domácí síti, kdokoli se k serveru dostane, pak může katalog měnit i mazat. Je to jen v UI, ne v API, a API dál vyžaduje token. Zpět se vrátí tamtéž nebo příkazem `katalog reset-auth`.

**API bez tokenu:** Nastavení → Přístup → „Vypnout nutnost tokenu u API“ (opět s PINem, jen v UI). Čtení pak nepotřebuje nic, zápisy musí mít hlavičku `X-Katalog: 1`, kterou cizí webová stránka v prohlížeči neodešle bez povolení serveru, takže takové API nejde zneužít z libovolné stránky otevřené ve vaší síti. Token, pokud existuje, dál funguje. Zpět se vrátí tamtéž nebo `katalog reset-auth`.

**První spuštění:** `KATALOG_ADMIN_PIN` a `KATALOG_API_TOKEN` nejsou nutné. Dokud není PIN, administrace posílá na `/admin/setup`; kdo přijde první, PIN nastaví (do té doby je API zavřené) a dostane jednorázově nový token. Server to při startu napíše do logu, PIN je tedy dobré nastavit hned.

## Přehrávač: pozice, náhledy, pozastavení

- **Pozice:** přehrávač každých 15 s (a při pauze, konci a odchodu) hlásí `POST /position`; uloží se do `play_position` a příště se pokračuje od ní. Posledních 5 % a začátek se zapomínají. U dílu seriálu platí pozice zvlášť.
- **Náhled na posuvníku:** snímky `thumb.prehrajto.cz/<hash>/N.jpg` (asi 50, rovnoměrně po filmu; počet přehrávač zjistí při prvním najetí). Je to přibližné.
- **Pozastavení:** dokud se přehrává (a 45 s po posledním hlášení), importér nezačne další úlohu a stahování se zastaví; rozdělané se vrátí do fronty a naváže přes `Range`.

## Streamování bez ukládání (`KATALOG_STREAM`, výchozí zapnuto)

- Server při přehrání přečte stránku nahrávky na přehraj.to, vytáhne z ní podepsaný odkaz (stejně jako stahovač) a pošle ho do vlastního přehrávače `/watch`. Video teče z CDN přehraj.to přímo do prohlížeče projektoru, Pi ho nepřenáší. CSP povoluje `media-src https://*.premiumcdn.net`.
- Pořadí v `/play`: uložené video, jinak stream (jen přehraj.to), jinak originál. Když se zdroj nenajde, otevře se originál. `?orig=1` vynutí originál. DAFilms a ostatní weby zůstávají na originálu (DRM).
- Odkaz se bere čerstvý při každém otevření stránky (vyprší), proto `Cache-Control: no-store`. Do limitu přehraj.to se to nepočítá, je to jeden dotaz na přehrání.
- Přehrávač u seriálu má **Předchozí** a **Další** (pořadí podle řady a dílu) a po skončení dílu sám naváže dalším, pokud ten jde přehrát v přehrávači (je uložený nebo se dá streamovat). Jinak se jen nabízí tlačítko.
- Přehrávání už během stahování (server by čekal na zatím nestažené části) zatím není.

## Rizika

- Stahování může být proti podmínkám služby a týká se autorských práv; používá se jen v domácnosti na vlastní odpovědnost. Služba může přestat fungovat nebo omezit či zablokovat přístup z naší IP adresy.
- USB 2 u Pi 3 sdílí sběrnici s LAN; pro přehrávání a jedno stahování naráz stačí.
- Formát, který projektor nepřehraje, se nedá opravit překódováním na Pi. Řeší se výběrem jiné nahrávky nebo ponecháním odkazu.
- Změna rozsahu: po implementaci upravit „Co není“ v README a „Zásady“ v DESIGN.

## Fáze

0. **Spike:** přístup bez účtu, přímý odkaz, rychlost, kodeky, test na projektoru. Zápis výsledků sem.
1. **Základ:** migrace, konfigurace, stahovač, servírování, testy.
2. **Přehrávač a UI:** `/play`, tlačítka, odkaz na originál, diagnostika kodeků.
3. **Administrace:** zaškrtávátka, hromadné akce, stavy, místo na disku, mazání.
4. **Dokumentace:** README, DESIGN, DECISIONS, systemd a návod na připojení disku.

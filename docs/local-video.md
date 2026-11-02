# Návrh: lokální videa (stažení z přehraj.to a vlastní přehrávač)

Stav: **návrh, nic není implementováno.** Změna rozsahu: dnes aplikace video nestahuje, neproxuje ani nehostí (README a DESIGN to uvádějí jako „co není“). Tato funkce to mění, ale jen pro tituly, které majitel výslovně označí.

## Cíl

U vybraných titulů mít video uložené lokálně na Raspberry Pi a pustit ho vlastním přehrávačem v prohlížeči projektoru. Originální odkaz na přehraj.to zůstává a jde na něj kliknout. Výchozí je **nestahovat nic**.

## Rozhodnutí

| Téma | Rozhodnutí |
|---|---|
| Výchozí stav | Nestahuje se. Stažení se zapíná ručně na titulu. |
| Kdy zapnout | Při přidání i zpětně u titulů, které už v katalogu jsou. Stačí URL epizody, kterou katalog už má. |
| Granularita | Titul (u seriálu všechny díly), případně jednotlivý díl. Hromadně z administrace. |
| Kvalita a komprese | **Bez překódování a bez komprese.** Stahuje se soubor tak, jak je. |
| Formát | Jen to, co projektor přehraje (mp4, H.264, AAC). Ověří se z hlavičky souboru, ne překódováním (Pi 3 na to nestačí). Nevyhovující soubor se nestáhne a titul zůstane na odkazu na originál. |
| Úložiště | Externí disk (SSD/HDD, cca 500 GB až 1 TB) připojený k Pi, souborový systém ext4. Složka `KATALOG_VIDEO_DIR`. |
| Strop místa | `KATALOG_VIDEO_MAX_GB` (výchozí: rezerva podle volného místa). Při dosažení stahování stojí. |
| Záloha | **Žádná.** Při ztrátě disku se videa stáhnou znovu. |
| Přihlášení k přehraj.to | Premium účet. Údaje v `/etc/katalog.env` (práva `600`), nikdy v DB, repu ani logu. |

## Kolik místa

Z reportů importu: všechny dnes vybrané nahrávky (523 ks) mají dohromady zhruba **190 GB** (největší: Ovečka Shaun 40, Mikulášovy patálie 36, Bořek stavitel 29 GB). Číslo je pro nahrávky vybrané kvůli nejvyšší kvalitě, ne velikosti. Disk 500 GB tedy stačí na celý katalog i s rezervou. Díl Mach a Šebestová má kolem 650 MB na 8 minut.

## Neznámé, které musí rozhodnout spike

1. **Přihlášení.** Jde automaticky přihlásit (e-mail a heslo), nebo je tam captcha či jiná překážka? Záložní varianta: vložit cookie z prohlížeče (bez hesla, ale vyprší).
2. **Přímý odkaz na soubor.** Je na stránce záznamu dostupný, a jak ho získat s premium účtem?
3. **Rychlost a omezení** u premium (limit dotazů, rychlost stahování, souběžná stahování).
4. **Kodeky** typických nahrávek (mp4/H.264 nebo `.avi`, `.mkv`, H.265).
5. **Co umí projektor.** Do `/diag.html` přidat test `canPlayType` pro mp4/H.264, H.265, WebM, AAC.

Spike: jeden díl od přihlášení po soubor na disku a jeho přehrání na projektoru. Bez kladného výsledku se dál nepokračuje.

## Architektura

### Data
- Epizoda (u filmu titul) dostane `local_status` (`none | queued | downloading | done | failed`), `local_file`, `local_bytes` a `local_error`.
- Titul dostane příznak `download` (zapnuto ručně). Změna příznaku zařadí díly do fronty, vypnutí ho zruší a nabídne smazání souborů.
- Nová migrace `0006`. Původní `url` zůstává beze změny.

### Stahovač (`internal/importer` nebo samostatný balíček)
- Jedna fronta, **jedno stahování naráz**, nezávislá na limitu 5 dotazů za minutu na stránky.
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
- Stránka Import: stav a průběh stahování, obsazené místo.
- Nastavení: obsazené místo na disku, strop, tlačítko smazat stažené soubory.

### API
- Tituly a epizody vrací `local` (bool) a `local_url` (když je soubor hotový).
- Zápis: `PATCH /titles/{id}` s `download`, `POST /titles/{id}/download` (zařadit) a `DELETE /titles/{id}/download` (smazat soubory). Změny do `openapi.yaml` a testu shody.

### Konfigurace a provoz
- Nové proměnné: `KATALOG_VIDEO_DIR`, `KATALOG_VIDEO_MAX_GB`, `KATALOG_PREHRAJ_LOGIN`, `KATALOG_PREHRAJ_PASSWORD` (případně cookie).
- Systemd: přidat `VIDEO_DIR` do `ReadWritePaths`; disk připojit přes `fstab` s `nofail`, aby se Pi bez disku vůbec zavedlo.
- Zálohování se videí netýká (`catalog.db` a `media/` zůstávají).
- Zapnutí funkce jen s nastavenými údaji a existující složkou, jinak je stahování vypnuté a UI volbu nenabízí.

## Rizika

- Stahování může být proti podmínkám služby a týká se autorských práv; používá se jen v domácnosti na vlastní odpovědnost. Služba může přestat fungovat nebo účet omezit či zablokovat.
- USB 2 u Pi 3 sdílí sběrnici s LAN; pro přehrávání a jedno stahování naráz stačí.
- Formát, který projektor nepřehraje, se nedá opravit překódováním na Pi. Řeší se výběrem jiné nahrávky nebo ponecháním odkazu.
- Změna rozsahu: po implementaci upravit „Co není“ v README a „Zásady“ v DESIGN.

## Fáze

0. **Spike:** přihlášení, přímý odkaz, rychlost, kodeky, test na projektoru. Zápis výsledků sem.
1. **Základ:** migrace, konfigurace, stahovač, servírování, testy.
2. **Přehrávač a UI:** `/play`, tlačítka, odkaz na originál, diagnostika kodeků.
3. **Administrace:** zaškrtávátka, hromadné akce, stavy, místo na disku, mazání.
4. **Dokumentace:** README, DESIGN, DECISIONS, systemd a návod na připojení disku.

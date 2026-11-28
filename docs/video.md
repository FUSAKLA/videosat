# Přehrávání videa a volitelné lokální úložiště

Videosat je především **index** na přehraj.to. Video nehostuje: katalog drží odkazy a metadata a přehrávač pouští video přímo z CDN přehraj.to. Úložiště na disku není potřeba a ve výchozím stavu se nepoužívá. Dvě volitelné výjimky jsou na konci: ukládání vybraných titulů z přehraj.to a ruční připojení videa, které na přehraj.to není.

## Jak se video přehraje

Tlačítko ▶ vede na `/play`, který vybere první možnost, která jde:

1. **Uložené video** na disku (viz níže), pokud titul nebo díl nějaké má.
2. **Stream z přehraj.to** ve vlastním přehrávači `/watch`. Server při přehrání přečte stránku nahrávky, vytáhne z ní čerstvý podepsaný odkaz a pošle ho přehrávači. **Video teče z CDN přehraj.to přímo do prohlížeče**, server ho nepřenáší (není to proxy). Odkaz vyprší, takže se bere při každém přehrání a odpověď má `Cache-Control: no-store`. Je to jeden dotaz na přehrání a do limitu importéru se nepočítá.
3. **Originální stránka** (původní web), když zdroj nejde přečíst, nebo když to tak je nastavené (`?orig=1`, nebo `VIDEOSAT_STREAM=false`).

DAFilms a ostatní weby se vždy otevřou na originále (video je tam chráněné DRM). Streamování se zapíná a vypíná v Nastavení → Videa (`VIDEOSAT_STREAM`, výchozí zapnuto).

CSP stránek povoluje načítání videa jen z `https://*.premiumcdn.net` a obrázků jen z `https://thumb.prehrajto.cz`.

### Přehrávač

- Velké ovládání pro kurzor projektoru: ▶/⏸, ±10 s, Zpět, čas. Bez textových polí.
- U seriálu tlačítka **Předchozí** a **Další**; po konci dílu naváže další, pokud jde přehrát v přehrávači.
- **Pozice:** každých 15 s a při pauze, konci a odchodu se uloží (`play_position`), příště se pokračuje. Posledních 5 % a úplný začátek se zapomínají.
- **Náhled na posuvníku:** snímky z `thumb.prehrajto.cz` (asi 50 po celé délce). U uloženého videa je dělá `ffmpeg` (`videosat video-thumbs`).
- **Při přehrávání se importér a stahování pozastaví** (nastavení „Při přehrávání pozastavit import a stahování“). Slabé Pi a limit přehraj.to.

## Volitelně: ukládání z přehraj.to na disk

Výchozí je **nestahovat nic**. Pro vybrané tituly jde zapnout uložení souboru na externí disk Pi a přehrát ho vlastním přehrávačem bez závislosti na přehraj.to.

- **Zapnutí:** Nastavení → Videa: složka pro videa (`VIDEOSAT_VIDEO_DIR`, musí existovat a jít do ní zapisovat) a „Ukládat videa na disk“. Pak u titulu nebo hromadně v seznamu Tituly (Akce → Stáhnout lokálně). Strop místa je `VIDEOSAT_VIDEO_MAX_GB`.
- **Co se stahuje:** jen z přehraj.to, bez přihlášení, v původní kvalitě **bez překódování** (Pi 3 na to nestačí). Bez účtu nabízí zdroj asi 720p. Přijme se jen MP4 (kontrola kontejneru `ftyp`, kodek se neověřuje).
- **Fronta:** po jednom, oddělená od importu (dlouhé stahování import nezdrží). Průběh, odhad a chyby jsou ve Frontě → Stahování videí. Rozdělané stahování se po restartu nebo přehrávání vrátí do fronty a naváže přes `Range`.
- **Zdroj se bere čerstvý** ze stránky nahrávky, protože odkaz na soubor je podepsaný a vyprší.
- **Záloha videí není.** Při ztrátě disku se stáhnou znovu. Systemd jednotka potřebuje složku v `ReadWritePaths` a disk v `fstab` s `nofail`.
- Změna odkazu titulu zahodí uložené video starého záznamu.

## Volitelně: vlastní video, které na přehraj.to není

Co na přehraj.to není, jde připojit k filmu nebo dílu ručně z příkazové řádky:

```bash
videosat attach-video film <id titulu> <soubor.mp4>
videosat attach-video episode <id dílu> <soubor.mp4>
```

Soubor musí být MP4. Příkaz ho zkopíruje do `VIDEOSAT_VIDEO_DIR` pod jménem, které vymyslí server, zapíše do databáze, vyrobí snímky pro posuvník a titul se pak přehrává z disku stejným přehrávačem jako stažená videa. Nahrávání přes webové rozhraní zatím není.

## Poznámky a rizika

- Stahování z přehraj.to může být proti podmínkám služby a týká se autorských práv. Používej ho jen v domácnosti a na vlastní odpovědnost. Služba může přestat fungovat nebo omezit přístup z tvé IP adresy.
- USB 2 u Pi 3 sdílí sběrnici s LAN. Pro přehrávání a jedno stahování naráz to stačí.
- Formát, který projektor nepřehraje, se na Pi nedá opravit překódováním. Řeší se jinou nahrávkou nebo ponecháním odkazu na originál.
- Uložená videa se přehrávají přes `GET /video/{file}` s podporou `Range`, bez výpisu adresáře a jen běžné soubory.

# Rozhodnutí

Jen to, co z kódu nebo z [DESIGN.md](DESIGN.md) není zřejmé: rozhodnutí a důvod.

- **Stránky se renderují na serveru, ne klientským JS.** Slabý prohlížeč projektoru, Pi 3, spolehlivé tlačítko Zpět a stav v URL. Filtry a stránkování jsou odkazy, administrace POST formuláře. JS zůstal jen u hover náhledu (CSS to bez inline stylů neumí), našeptávače a diagnostiky. Bez JS funguje i hledání odesláním formuláře.
- **Importér běží uvnitř serveru** (`internal/importer`) a je jediná část, která dělá odchozí HTTP. Přehraj.to pustí asi 5 dotazů za minutu, takže čekání je nejdelší krok a po tu dobu má běžet stahování obrázků, skládání GIFů a zápis; nepotřebuje LLM; píše přímo do DB a médií. Seznam přání je v DB, stav v `<data>/import/state.json`, takže přerušený běh pokračuje. Dávkový import přes API zůstal pro agenta.
- **Jedno připojení k SQLite** pro čtení i zápis. Stránky a API čtou z paměťového snímku, takže to nevadí.
- **Pozadí katalogu se při nahrání zmenšuje na serveru** (jediná výjimka z „bez převodu obrázků“): fotka z telefonu má 4000+ px a několik MB. Respektuje EXIF otočení, nad 64 Mpx odmítne (paměť Pi). Plakáty a GIFy se jen kontrolují.
- **Vzhled:** výchozí tmavý motiv je ztlumený (projektor nemá zářit), je i světlý (měkká šedá); motiv se ukládá na serveru a platí pro všechna zařízení. Rozestupy jsou násobky 8 px, cíle 48 px (72 px bylo příliš), bezpečný okraj kolem obrazu (projektory ořezávají). Aktivní prvek je krémová pilulka.
- **Textové pole v dětském UI** (hledání) je záměrná výjimka z „dítě nepíše“: katalog zatím ovládají rodiče z klávesnice. Proto je i našeptávač a historie hledání (posledních 50 úspěšných dotazů, sdílená).
- **▶ přímo na dlaždici:** film/video vede rovnou na video, seriál přes `GET /titles/{id}/random-episode` (302) na náhodný díl, který respektuje filtr délky. Minimum klikání.
- **Stránky nebo posun** je nastavení (`paging`), protože není jasné, co je s ovladačem projektoru pohodlnější. V režimu posunu je celý seznam na jedné stránce a Zpět vrací na stejné místo.
- **Filtr délky a pásma** počítá server (jedna definice v `model/bands.go`); UI nemá vlastní logiku, kterou API neumí.
- **Pořadí epizod** se mění tlačítky ↑ ↓ (žádné přetahování, kvůli mobilu); obsazené číslo se prohodí v transakci.
- **`GET /api/v1/media` vyžaduje přihlášení**, na rozdíl od ostatního čtení.
- **Upload médií:** pole `kind` musí v multipart těle předcházet souboru (nebo jít v `?kind=`), aby šlo streamovat bez načtení do paměti.
- **`openapi.yaml` leží v `internal/api/`** kvůli `go:embed`; cesty v něm jsou plné a test ověřuje shodu s route table.
- **Štítek zdroje** (DAFilms, přehraj.to) je jen text a obecná ikona v barvách služby, loga služeb se nepoužívají. U seriálu se zdroj bere z první epizody.
- **Importér:** skupina se bere jako seriál od víc než 3 dílů stejného základu názvu, menší zůstanou filmy.
- **Odloženo:** načtení `og:image` z URL, WebP výstup, profily, historie sledování, kontrola odkazů, prostorová navigace a vlastní kurzor (kurzor je dobře vidět, šipky ovladač posouvají kurzor a stránka je nedostává).

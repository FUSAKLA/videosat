# Videosat

Domácí **index filmů a seriálů na přehraj.to** pro projektor a ovládání dálkovým ovladačem. Katalog drží odkazy, metadata a obrázky. Video nehostuje: přehrávač ho **streamuje přímo z CDN přehraj.to** do prohlížeče, takže aplikace nepotřebuje žádné úložiště.

- **Automatické hledání a indexace:** stačí vložit odkaz na film nebo seriál na ČSFD (nebo TMDB). Importér z něj vezme název, rok, popis, hodnocení a u seriálů řady a názvy dílů, najde nahrávky na přehraj.to, stáhne obrázky, složí GIF náhled a titul založí.
- **Streamování bez ukládání:** ▶ otevře vlastní přehrávač, který video pustí z CDN přehraj.to. Server jen přečte stránku nahrávky.
- **Vlastní video, když na přehraj.to není:** jde připojit ručně a přehraje se stejným přehrávačem (viz [docs/video.md](docs/video.md)). Volitelně se dá i stahovat vybrané tituly z přehraj.to na disk.

Jedna binárka v Go, SQLite a složka s obrázky. Stránky se renderují na serveru, klientský JS je jen hover náhled, našeptávač a posun dlouhých názvů. Rozhraní je česky. Běží i na Raspberry Pi 3B.

## Co umí

- **Katalog pro projektor:** hledání s našeptávačem, filtry (typ, délka, štítky, kolekce), dlaždice nebo seznam, pokračování v seriálu a vlastní přehrávač s pamětí pozice.
- **Importér titulů:** z odkazu na ČSFD nebo TMDB (nebo z názvu) najde nahrávky na přehraj.to (DAFilms je záložní zdroj), doplní metadata a obrázky a hlídá, že odkazy ještě fungují (kontrola jednou denně, jde vypnout). Jinak importér pracuje jen na pokyn, úlohy běží ve frontě.
- **Administrace:** tituly, řady a díly, štítky a kolekce, obrázky, nastavení, PIN. Skoro všechno se nastavuje za běhu, proměnné prostředí jsou jen výchozí hodnoty.
- **Export a import katalogu:** jeden soubor JSONL bez sítě, s volitelným zašifrováním odkazů na zdroje. Při importu vidíš rozdíly proti svému katalogu a rozhoduješ, čí hodnoty platí.
- **REST API** s OpenAPI specifikací (`/api/v1/openapi.yaml` na běžícím serveru), použitelné i pro agenta ([docs/agent.md](docs/agent.md)).

## Rychlý start

Potřeba je Go (verze v `go.mod`), CGO není potřeba.

```bash
make run     # http://localhost:8080 (a https://localhost:8443 se samopodepsaným certifikátem)
make test    # go vet, gofmt, go test
```

- Katalog: <http://localhost:8080/>, administrace: <http://localhost:8080/admin/> (vývojový PIN `123456`, vývojový token pro API je v `Makefile`).
- Klíč k TMDB (`VIDEOSAT_TMDB_KEY=...`) a adresa Pi pro `make deploy` patří do `.env.local`, který se necommituje. Vzor je v [.env.example](.env.example): `cp .env.example .env.local`.
- PIN do administrace a token pro API jsou volitelné: když nejsou nastavené, PIN se zadá při první návštěvě `/admin` a token se vygeneruje.

## Nasazení na Raspberry Pi

Cílem je Raspberry Pi s 64bitovým Raspberry Pi OS (Lite stačí) a SSH s uživatelem, který má `sudo`. Program běží jako služba `videosat`, data jsou v `/var/lib/videosat`.

**Jednou, příprava Pi:**

```bash
# z počítače: nahraj konfiguraci a systemd soubory
scp deploy/videosat.env.example deploy/videosat.service deploy/videosat-backup.service deploy/videosat-backup.timer user@pi:

# na Pi
sudo useradd -r -s /usr/sbin/nologin videosat
sudo mkdir -p /var/lib/videosat /var/backups/videosat
sudo chown videosat: /var/lib/videosat /var/backups/videosat
sudo install -m 600 videosat.env.example /etc/videosat.env      # a uprav ho (port, volitelně klíč k TMDB…)
sudo cp videosat.service videosat-backup.service videosat-backup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable videosat                   # spustí ho až první make deploy, protože binárka tu ještě není
sudo systemctl enable --now videosat-backup.timer
```

**Nasazení (poprvé i při každé aktualizaci)**, z počítače s Go:

```bash
make deploy HOST=user@pi     # nebo VIDEOSAT_PROD_SSH=user@pi v souboru .env.local a pak jen: make deploy
```

Přeloží arm64 binárku, nahraje ji na Pi, nahradí běžící verzi (předchozí zůstane jako `videosat.prev`), restartuje službu a když nenaběhne, vrátí předchozí verzi. `sudo` se zeptá na heslo v terminálu. Dál se hodí `make status` a `make restart`.

**Po prvním nasazení** otevři `http://<IP-pi>/admin` a hned nastav PIN (kdo přijde první, ten ho nastaví). Zkontrolovat službu jde i `deploy/smoke.sh http://<IP-pi>`. V routeru dej Pi pevnou IP. Databázi denně zálohuje `videosat-backup.timer` do `/var/backups/videosat`.

**Bez Go, z hotové binárky:** na stránce Releases jsou binárky pro Raspberry Pi s 64bitovým systémem (`videosat-linux-arm64`), s 32bitovým (`videosat-linux-armv7`) a pro x86-64 (`videosat-linux-amd64`) a `SHA256SUMS`. Staženou binárku nasadíš stejným skriptem: `deploy/deploy.sh user@pi videosat-linux-arm64`.

HTTPS, instalace jako aplikace, zálohy a celá konfigurace jsou v **[provozní příručce](docs/guide.md)**.

## Vydání a CI

Každý push a pull request projde `make test` (`go vet`, `gofmt`, testy) v GitHub Actions. Vydání se dělá tagem `vX.Y.Z`: workflow spustí testy, přeloží binárky pro arm64, ARMv7 a amd64 (`make release-binaries`) a publikuje je jako GitHub Release s kontrolními součty. Verze v `videosat version` se bere z tagu.

## Dokumentace

| | |
|---|---|
| [docs/guide.md](docs/guide.md) | provoz: konfigurace, nasazení na Pi, zálohy, export a import, API, bezpečnost, importér |
| [docs/video.md](docs/video.md) | přehrávání, streamování z CDN, volitelné lokální úložiště a vlastní video |
| [DESIGN.md](DESIGN.md) | návrh |
| [DECISIONS.md](DECISIONS.md) | důvody rozhodnutí |
| [CONTRIBUTING.md](CONTRIBUTING.md) | jak přispět (anglicky) |
| [docs/agent.md](docs/agent.md) | jak plnit katalog přes API (pro agenta): pravidla, import z odkazu na ČSFD, ruční přidání |
| [AGENTS.md](AGENTS.md) | pravidla pro agenty, kteří na projektu pracují (anglicky) |

## Bezpečnost

Aplikace patří **jen do domácí sítě**. Čtení je bez přihlášení, zápis vyžaduje PIN (administrace) nebo Bearer token (API). Bez certifikátu spojení není šifrované. Nevystavuj ji na internet. Podrobnosti jsou v příručce.

## Právní poznámky

- Videosat nehostuje ani nedistribuuje žádný videoobsah. Ukládá odkazy na třetí strany a při přehrávání pustí video z jejich CDN přímo do tvého prohlížeče (server jen přečte stránku nahrávky). Volitelně jde vybraná videa uložit na tvůj disk. **Za to, jaké zdroje používáš, a za dodržení jejich podmínek a autorského práva odpovídáš ty.**
- Odchozí požadavky dělá jen importér a jen na tvoje pokyny. K ČSFD nemá API, importér čte HTML stránku odkazovaného titulu, s pauzou a pod vlastním názvem, a nevyhledává (to zakazuje `robots.txt`). Přehraj.to importér volá střídmě, asi 5 dotazů za minutu.
- Export katalogu obsahuje odkazy na zdroje a texty z ČSFD a TMDB. Než soubor zveřejníš, rozmysli, jestli to smíš: odkazy lze v exportu zašifrovat heslem.
- Tento produkt používá TMDB API, ale není schválen ani certifikován TMDB. Jde o neoficiální projekt, který není nijak spojen s ČSFD, TMDB, DAFilms ani přehraj.to.

## Licence

[MIT](LICENSE).

## Vývoj

Jak přispět, jak se píší migrace, šablony a testy a jaké jsou konvence, je v [CONTRIBUTING.md](CONTRIBUTING.md).

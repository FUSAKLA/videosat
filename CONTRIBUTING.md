# Contributing

Thanks for looking at Videosat. It is a small personal project (an index of films and series on prehraj.to that streams from its CDN and fills itself from ČSFD links), so changes are welcome but reviewed with the home use in mind: one binary, a Raspberry Pi 3B as the target, no extra services.

For what the project is and how it is built, read [README.md](README.md) and [DESIGN.md](DESIGN.md). The conventions that are the same for people and for coding agents are in [AGENTS.md](AGENTS.md). This file is the short version for a contribution.

## Set up

You need Go (the version in `go.mod`); CGO is not needed. A devcontainer is defined in `.devcontainer/` if you prefer one.

```bash
make run     # http://localhost:8080 and https://localhost:8443, data in dev-data/ (not in git)
make test    # go vet, gofmt check and go test ./...
```

The administration is at `/admin/` with the development PIN `123456`. An API key for TMDB (`VIDEOSAT_TMDB_KEY=...`) goes into `.env.local`, which is not committed (copy `.env.example` as a start).

## Before you open a pull request

1. `make test` passes. It runs the formatting check, so run `gofmt -w` on what you touched.
2. The change has a test. Tests use `testify`, an in-memory SQLite database and `httptest`, never the network or real catalog data.
3. A change to the database schema is a new numbered migration in `internal/db/migrations/`. Do not edit an existing one.
4. A change to the API also changes `internal/api/openapi.yaml`.
5. The page follows the strict CSP: no inline scripts or styles.
6. You did not add secrets, a database, `dev-data/` content or saved copies of real third-party pages. Use `example.org` addresses in fixtures and tests.

Keep a pull request to one topic. Describe what changed and why, and how you checked it.

## Releases

A tag `vX.Y.Z` on `main` publishes a release: the workflow in `.github/workflows/release.yml` runs the tests, builds `videosat-linux-arm64`, `videosat-linux-armv7` and `videosat-linux-amd64` (`make release-binaries`) with `SHA256SUMS`, and creates the GitHub release with generated notes. `make release-binaries` builds the same files locally into `dist/release/`. Pull requests run `make test` in `.github/workflows/ci.yml`.

## Language and commits

- Code, comments, log messages, error text, identifiers and test names are in **English**. Text the owner reads in the UI (templates, flash messages, help texts) is in **Czech**. An error that reaches the owner is a typed or sentinel error in English from the lower layer, translated in the page layer.
- Commit messages are English and follow Conventional Commits: `feat(importer): …`, `fix(pages): …`, `docs: …`, `chore: …`, `test: …`.

## What fits, and what does not

Fits: fixes, tests, accessibility and remote-control usability of the catalog, performance on the Pi, better matching in the importer, documentation, translations of the docs.

Does not fit:

- anything that hosts, mirrors or redistributes video, routes the video through the server (it flows from the source CDN to the browser), or works around the protection of a site;
- crawling or raised request rates. The importer talks to other sites only on the owner's command, with pauses (about 5 requests a minute to prehraj.to), and does not search ČSFD, because its `robots.txt` forbids that;
- exposing the application to the internet. It is meant for a home network; a feature that needs the opposite needs a discussion first;
- new services or heavy dependencies (a database server, a queue, a JS framework). The binary stays one file.

## License

The project is under the [MIT license](LICENSE); by contributing you agree that your contribution is released under it.

## Security

Do not report a vulnerability in a public issue. Use GitHub's private vulnerability reporting on the repository (Security → Report a vulnerability). Please include how to reproduce it and which version you tried.

## Data and sources

The catalog stores metadata, images and links. Text and ratings from ČSFD and TMDB belong to them. If you share an export of your catalog, check that you may, and consider encrypting the links (`videosat export --passphrase-file …`).

This product uses the TMDB API but is not endorsed or certified by TMDB.

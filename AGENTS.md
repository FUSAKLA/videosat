# Agent instructions

Videosat is a small home index of films and series on prehraj.to, for a projector: one Go binary, SQLite and a directory of images. The catalog stores metadata, images and links. Titles are indexed automatically from a ČSFD (or TMDB) link, and the player streams the video straight from the CDN of prehraj.to, so no video storage is needed. Local video files are optional (a download of chosen titles, or a video attached by hand when it is not on prehraj.to); see [docs/video.md](docs/video.md). Read [README.md](README.md) for the overview, [DESIGN.md](DESIGN.md) for the current design and [DECISIONS.md](DECISIONS.md) for why things are the way they are.

## Commands

```bash
make test        # go vet, gofmt check, go test ./...  (run before you finish)
make run         # dev server on :8080 (http) and :8443 (https, self-signed), data in dev-data/
make build-arm64 # the Raspberry Pi binary
```

The binary has subcommands: `serve` (default), `backup`, `export`, `import`, `hash-pin`, `reset-auth`, `attach-video`, `video-thumbs`, `version`.

## Layout

| Path | What lives there |
|---|---|
| `cmd/videosat` | the program and its subcommands |
| `internal/db` | SQLite, migrations and **all SQL**; nothing outside this package talks to the database |
| `internal/model` | types, validation and normalization |
| `internal/catalog` | in-memory snapshot: filters, facets, sorting, search |
| `internal/api` | REST API; `openapi.yaml` is the source of truth for fields and errors |
| `internal/pages` | server-rendered HTML: catalog and administration (`templates/`, files named `admin_*` use the admin base) |
| `internal/importer` | the title importer (ČSFD, TMDB, DAFilms, prehraj.to) and its task queue (`internal/tasks`) |
| `internal/exchange` | export and import of the catalog file (JSONL, optional encryption of source links) |
| `internal/config`, `internal/settings` | environment defaults and the settings edited in the administration |
| `internal/auth`, `internal/tlsutil`, `internal/media`, `internal/videodl`, `internal/playback` | PIN, session, token and CSRF; certificates; images; local video downloads; playback tracking |
| `web/` | static files embedded into the binary (CSS, JS, icons) |
| `deploy/` | systemd units, `deploy.sh`, `smoke.sh` |
| `docs/` | operations guide (`guide.md`), playback and local video (`video.md`), filling the catalog through the API (`agent.md`) |

## Conventions

- **Schema changes are migrations.** Add `internal/db/migrations/NNNN_name.sql` with the next number. Never edit a migration that was released. Each runs in a transaction, and the database is copied to `catalog.db.bak-<version>` first.
- **The server is rendered, the CSP is strict** (`default-src 'self'`). No inline scripts or styles: put JS in `web/js/` and CSS in `web/css/`, and pass dynamic values through attributes or CSS variables set by the server.
- **Administration forms** are `POST` handlers behind `guard` (login and CSRF) that redirect with `redirectOK` or `redirectErr`. Register routes in `mountAdmin`. A new page needs a template, a route and a test in `internal/pages`.
- **A change to the API** updates `internal/api/openapi.yaml` and its tests in the same change.
- **The catalog file is a public format.** `internal/exchange` exports a whitelist of fields. Personal data (settings, PIN, progress, watched, pinned, downloaded videos) never goes in. An incompatible change raises `FormatVersion`.
- **Outgoing requests** are made by the importer only, on the owner's command, and must keep their pauses and limits (about 5 requests a minute to prehraj.to, no searching on ČSFD). Do not add automatic crawling or raise the rates.
- **Tests** use `testify`, an in-memory database (`db.Open(ctx, ":memory:")`) and `httptest`. They must not need network access or real catalog data. Use `example.org` addresses and small hand-made fixtures. Do not commit saved copies of real third-party pages.

## Filling the catalog through the API

Read [docs/agent.md](docs/agent.md): the rules, the sources, how to import from a ČSFD or TMDB link and how to add titles by hand. If an untracked `SKILLS.md` exists in the repository root, read it too: it holds the owner's private setup (the address of the production server, where its token is kept) and preferences, and it is not published.

## Git

- Commit messages are English and follow Conventional Commits (`feat(importer): …`, `fix(pages): …`, `chore: …`, `docs: …`).
- Leave changes uncommitted unless the task asks for a commit. Do not push.
- Never commit secrets, `.env.local`, `dev-data/` or any database.

## Devcontainer

Agents work inside the devcontainer defined in `.devcontainer/` (`Dockerfile` and `devcontainer.json`).

- Keep it up to date. When a change needs a new tool, runtime, package or port, update the devcontainer in the same change instead of installing things ad hoc in a running container, which is lost on rebuild.
- Add every tool you need for development to `.devcontainer/Dockerfile` (e.g. linters, code generators, `ffmpeg`, CLI helpers).
- Ports the project needs must be listed in `forwardPorts` in `devcontainer.json`. Currently `8080`, `8090` and `8443` (https of `make run`). Update the list when a new port is used.
- Do not mount secrets into the container (`~/.ssh`, kubeconfig, tokens). Pushing and deploys (`deploy/deploy.sh`, `make test-on-pi`) are done from the host.

## Language

- Everything in the code is in English: log messages (`slog`), error values and their text, code comments, identifiers, test names, commit messages.
- Czech is only for text the owner reads in the UI (templates, flash messages, help texts). When an error reaches the owner, return an English sentinel or typed error from the lower layer and translate it in the page layer (see `dirProblem` in `internal/pages/admin_misc.go`).
- Some older errors that are shown directly in the UI are still Czech (`internal/config/fields.go`, `internal/auth`, `internal/media`). Convert them the same way when touching them.

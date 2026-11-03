# Agent instructions

## Devcontainer

Agents work inside the devcontainer defined in `.devcontainer/` (`Dockerfile` and `devcontainer.json`).

- Keep it up to date. When a change needs a new tool, runtime, package or port, update the devcontainer in the same change instead of installing things ad hoc in a running container, which is lost on rebuild.
- Add every tool you need for development to `.devcontainer/Dockerfile` (e.g. linters, code generators, `ffmpeg`, CLI helpers).
- Ports the project needs must be listed in `forwardPorts` in `devcontainer.json`. Currently `8080` and `8090`. Update the list when a new port is used.
- Do not mount secrets into the container (`~/.ssh`, kubeconfig, tokens). Pushing and deploys (`deploy/deploy.sh`, `make test-on-pi`) are done from the host.

## Language

- Everything in the code is in English: log messages (`slog`), error values and their text, code comments, identifiers, test names, commit messages.
- Czech is only for text the owner reads in the UI (templates, flash messages, help texts). When an error reaches the owner, return an English sentinel or typed error from the lower layer and translate it in the page layer (see `dirProblem` in `internal/pages/admin_misc.go`).
- Some older errors that are shown directly in the UI are still Czech (`internal/config/fields.go`, `internal/auth`, `internal/media`). Convert them the same way when touching them.

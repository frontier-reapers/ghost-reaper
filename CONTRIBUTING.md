# Contributing to Ghost Reaper

Thank you for your interest in contributing to Ghost Reaper!

## Prerequisites

- **Go 1.27.5+**
- **Python 3.10+** with **`pytest`** (`pip install pytest`)

## Install the Commit Hook

With `pre-commit` installed, run this once per clone:

```bash
pre-commit install --install-hooks
```

The hook installs the pinned Gitleaks version and runs `go test -count=1 ./...`, `go vet ./...`, and a pinned `govulncheck` scan of the full Go module graph before each commit. Run `pre-commit run --all-files` to execute all checks manually.

Sign commits and use Conventional Commits (`feat:`, `fix:`, `docs:`, `refactor:`, `chore:`).

## Running Checks Locally

Run the full test and static analysis suite before opening a pull request:

```bash
go mod verify
go vet ./...
go test -count=1 ./...
python -m pytest -q
```

On Linux/macOS with a C toolchain, also run the Go race detector:

```bash
CGO_ENABLED=1 go test -race -count=1 ./...
```

## Hygiene & Privacy Rules

- **Never commit operator-specific data:** Do not commit character names, character IDs, owned structure IDs, base solar systems, private MCP URLs/credentials, local filesystem paths, or `data/*.db` files.
- **Keep private agent notes local:** Store operator-specific instructions in `AGENTS.local.md` (gitignored), never in `AGENTS.md` or tracked skills/tests.
- **Preserve single-writer and local-only guarantees:** Changes to `internal/server` or `internal/runner` must preserve loopback/`Host`/CSRF enforcement and atomic character/run reservations.

## License

By contributing to Ghost Reaper, you agree that your contributions will be licensed under the **Apache License 2.0** (see [LICENSE](LICENSE)).

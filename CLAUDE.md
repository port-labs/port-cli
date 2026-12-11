# Port CLI

Go CLI (`port`). Go version is pinned in `go.mod`; entry point is `cmd/port`, commands are in `internal/commands`, logic in `internal/modules`.

## Commands

- Build: `make build` (outputs `bin/port`)
- Test: `make test` (or `go test ./...`). No credentials needed.
- Format: `gofmt -l .` must print nothing (`make format` fixes it)
- Lint: `golangci-lint run ./...` (v2). `make lint` silently skips when golangci-lint is not installed, so run the binary directly.
- Verify everything, including a smoke run of the built binary: `.claude/skills/verify-port-cli/verify.sh`

## Conventions

- `.cursor/skills/` and `.agents/skills/` are gitignored. They are managed by `port skills sync`, so do not put committed files there.
- Follow `.cursor/rules/port-cli-pr-quality.mdc`: `migrate.go` must mirror `import.go`, and new `--include` dependencies are validated in export, import, migrate, and compare.
- Add a `CHANGELOG.md` entry for user-visible changes.

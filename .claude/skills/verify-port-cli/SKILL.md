---
name: verify-port-cli
description: Prove a change to the Port CLI (Go, `port` binary) works. Builds the binary, runs tests and lint, and smoke-runs the built binary offline with no Port credentials. Use before declaring any change in this repo done.
---

# Verify the Port CLI

The surface is a short-lived CLI, so there is no server to launch: build once, then run commands from a scratch directory with an empty `HOME`.

## Run

```bash
.claude/skills/verify-port-cli/verify.sh
```

It exits non-zero on the first failure and prints `VERIFY OK` at the end. It runs, in order:

1. **Doctor:** Go is on PATH and `golangci-lint` (v2) is installed. If it is missing the script fails. `make lint` does not: it prints a hint and exits 0, so never trust `make lint` alone. Install with `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest` (needs `$(go env GOPATH)/bin` on PATH).
2. **Build:** `make build` writes `bin/port` (gitignored) with version ldflags.
3. **Format:** `gofmt -l .` must be empty (CI checks this).
4. **Tests:** `go test -count=1 ./...`. All tests use `httptest`, so no network or credentials.
5. **Lint:** `golangci-lint run ./...`.
6. **Smoke** (binary from step 2, `env -i` with an empty `HOME`, run from a temp dir, so no config file, no env credentials, no network):
   - `port version -q` prints the same string as `git describe --tags --always --dirty`, which shows the ldflags were applied.
   - `port docs markdown -o <tmp>` writes `port.md`, which exercises the full cobra command tree.
   - `port api blueprints list --json-errors` exits non-zero with `"error_code": "AUTH_FAILED"`, which shows the missing-credentials guard fires before any request.

## Evidence

Keep the full script output. For a feature change, also run the affected command by hand with `bin/port` and record the command, stdout, stderr, and exit code. Say which tests cover the change.

## Needs Port credentials (not run by the script)

Anything that talks to a real Port org (`export`, `import`, `migrate`, `compare`, `api ...` with valid auth) needs `PORT_CLIENT_ID` and `PORT_CLIENT_SECRET`. Only run these when the user supplies credentials, and prefer a non-production org. Otherwise report them as unverified.

## Cleanup

The script deletes its temp dir on exit. `bin/` is a gitignored build output and can stay or be removed with `make clean`.

#!/usr/bin/env bash
# Build, test, lint, and smoke-run the Port CLI. Needs Go and golangci-lint v2; no Port credentials.
# Usage: .claude/skills/verify-port-cli/verify.sh   (from anywhere in the repo)
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
export PATH="$PATH:$(go env GOPATH)/bin"

step() { printf '\n== %s ==\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

step "doctor"
go version
command -v golangci-lint >/dev/null || fail "golangci-lint missing (make lint silently skips it). Install: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest"
golangci-lint --version

step "build (make build)"
make build

step "format (gofmt -l .)"
unformatted="$(gofmt -l .)"
[ -z "$unformatted" ] || fail "unformatted files:
$unformatted"

step "test (go test ./...)"
go test -count=1 ./...

step "lint (golangci-lint run ./...)"
golangci-lint run ./...

step "smoke: built binary, empty HOME, no credentials"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
port() { (cd "$scratch" && env -i HOME="$scratch/home" PATH="$PATH" "$OLDPWD/bin/port" "$@"); }
mkdir "$scratch/home"

want="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
got="$(port version -q)"
echo "port version -q -> $got (expected $want)"
[ "$got" = "$want" ] || fail "version mismatch: ldflags not applied"

port docs markdown -o "$scratch/docs" >/dev/null
[ -s "$scratch/docs/port.md" ] || fail "docs markdown did not write port.md"
echo "port docs markdown -> $(ls "$scratch/docs" | wc -l) files, port.md present"

rc=0
out="$(port api blueprints list --json-errors 2>&1)" || rc=$?
echo "port api blueprints list (no creds) -> exit $rc"
echo "$out" | grep -q '"error_code": "AUTH_FAILED"' || fail "expected AUTH_FAILED, got: $out"
[ "$rc" -ne 0 ] || fail "expected non-zero exit without credentials"
echo "error_code AUTH_FAILED as expected"

printf '\nVERIFY OK\n'

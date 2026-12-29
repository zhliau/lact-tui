#!/usr/bin/env bash
# The single gate for every task: formatting, vet, build, tests.
set -euo pipefail
cd "$(dirname "$0")"
unformatted=$(gofmt -l .)
if [[ -n $unformatted ]]; then
    gofmt -d .
    echo "not gofmt-formatted: $unformatted" >&2
    exit 1
fi
go vet ./...
go build -o lact-tui .
go test ./...
echo "verify: ok"

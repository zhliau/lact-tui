#!/usr/bin/env bash
# The single gate for every task: formatting (applied in place), vet, build, tests.
set -euo pipefail
cd "$(dirname "$0")"
gofmt -w .
go vet ./...
go build -o lact-tui .
go test ./...
echo "verify: ok"

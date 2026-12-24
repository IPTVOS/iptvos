#!/bin/sh
# Local and CI checks: formatting, vet, tests with the race detector.
set -eu
cd "$(dirname "$0")/.."
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	echo "gofmt needed:"; echo "$unformatted"; exit 1
fi
# The gateway is a separate Go module. Root ./... skips its packages.
(
    cd pay
    go vet ./...
    go test -race -count=1 ./...
    CGO_ENABLED=0 go build -trimpath -o /dev/null .
)
go vet ./...
# includes the chaos tests (internal/engine/chaos and the agent's TestChaos*):
# a red chaos run blocks a release
go test -race -count=1 ./...
go build -o /dev/null ./cmd/...
echo "ci: ok"

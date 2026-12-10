#!/bin/bash
# Runs the Go tests of src/caddy and src/console without building an OS image. Needs the network
# the first time (Go downloads the pinned modules). Never changes go.mod or go.sum.
set -euo pipefail
cd "$(dirname "$0")/../src"
command -v go > /dev/null || { echo "go isn't installed" >&2; exit 1; }
(cd caddy && GOFLAGS=-mod=readonly CGO_ENABLED=0 go test ./...)
(cd console && GOFLAGS=-mod=readonly CGO_ENABLED=0 go test ./...)

#!/usr/bin/env bash
# Installs one pinned Go tool, retrying on failure.
#
# CI installs golangci-lint and govulncheck from source with `go install`,
# which fetches their modules and checks them against sum.golang.org. That
# fetch is the one network step in those jobs that nothing caches (the tools
# are not module dependencies, so setup-go's go.sum-keyed cache misses them),
# and a dropped HTTP/2 stream there failed the Lint job on 2026-12-14 with
# no code at fault. Three tries with a short backoff ride out such a blip;
# a real failure (a bad version, a removed module) still fails after the
# third.
#
# Usage: scripts/go-install-retry.sh <module/path/cmd/tool@version>
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <module@version>" >&2
  exit 2
fi

for attempt in 1 2 3; do
  if go install "$1"; then
    exit 0
  fi
  if [ "$attempt" -lt 3 ]; then
    echo "go install $1 failed (attempt $attempt of 3); retrying in $((attempt * 10))s" >&2
    sleep $((attempt * 10))
  fi
done
echo "go install $1 failed three times" >&2
exit 1

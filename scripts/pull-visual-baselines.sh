#!/usr/bin/env bash
# Copies the linux visual baselines the "Visual baselines" workflow recorded
# for a branch into e2e/visual/__screenshots__/linux/ of this checkout, so they
# can be committed on that branch. See .github/workflows/visual-baselines.yml.
#
#   scripts/pull-visual-baselines.sh <branch> [remote]
#
# Refuses a run whose flake check failed (the workflow writes FLAKY then).
set -euo pipefail

if [ $# -lt 1 ]; then
	echo "usage: $0 <branch> [remote]" >&2
	exit 2
fi
source_ref="$1"
remote="${2:-origin}"
branch="visual-baselines/${source_ref//\//-}"
root="$(git rev-parse --show-toplevel)"
dest="$root/e2e/visual/__screenshots__/linux"

git -C "$root" fetch --quiet "$remote" "refs/heads/$branch"
if git -C "$root" cat-file -e FETCH_HEAD:FLAKY 2>/dev/null; then
	echo "$branch: the flake check failed on that run; not copying. Read report/ on that branch." >&2
	exit 1
fi
if ! git -C "$root" cat-file -e FETCH_HEAD:linux 2>/dev/null; then
	echo "$branch has no linux/ directory: the recording run produced no screenshots." >&2
	exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
git -C "$root" archive FETCH_HEAD linux | tar -x -C "$tmp"
rm -rf -- "$dest"
mkdir -p "$(dirname "$dest")"
mv "$tmp/linux" "$dest"
echo "Copied $(find "$dest" -name '*.png' | wc -l | tr -d ' ') baselines from $branch ($(git -C "$root" log -1 --format=%s FETCH_HEAD))."

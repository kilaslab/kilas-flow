#!/bin/sh
set -eu

# Proves the image for commands: it builds on the server's, the Execute Command
# node is available in it and not in the server's own, and a workflow draws a line
# of Thai into a video with it, reads the file back, and finds none of the server's
# secrets.

repo_dir=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$repo_dir"

for command in curl docker go node; do
	command -v "$command" >/dev/null 2>&1 || {
		echo "smoke-commands: $command is required" >&2
		exit 1
	}
done

# The server's image: `make docker` builds this one.
KILASFLOW_IMAGE=${KILASFLOW_SMOKE_IMAGE:-kilasflow:latest}
KILASFLOW_HOST_PORT=${KILASFLOW_SMOKE_PORT:-18087}
KILASFLOW_SMOKE_SECRET=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
KILASFLOW_HOST_ADDRESS=127.0.0.1
export KILASFLOW_IMAGE KILASFLOW_HOST_PORT KILASFLOW_SMOKE_SECRET KILASFLOW_HOST_ADDRESS
project="kilasflow-smoke-commands-$$"
work_dir=$(mktemp -d "${TMPDIR:-/tmp}/kilasflow-smoke-commands.XXXXXX")

# It works without an account, on a server that nobody else can reach.
cat >"$work_dir/env.yaml" <<YAML
services:
  kilasflow:
    environment:
      KILASFLOW_AUTH_ENABLED: "false"
      KILASFLOW_COMMANDS_MODE: "on"
      KILASFLOW_ENCRYPTION_KEY: $KILASFLOW_SMOKE_SECRET
YAML

compose() {
	docker compose -p "$project" -f compose.yaml "$@"
}

cleanup() {
	compose down -v --timeout 5 >/dev/null 2>&1 || true
	rm -rf "$work_dir"
}
trap cleanup EXIT INT TERM

fail() {
	echo "smoke-commands: $*" >&2
	compose logs --tail 40 >&2 || true
	exit 1
}

ready() {
	attempt=0
	until curl -fsS "http://127.0.0.1:$KILASFLOW_HOST_PORT/api/v1/ready" >/dev/null 2>&1; do
		attempt=$((attempt + 1))
		[ "$attempt" -lt 60 ] || fail "the server did not become ready"
		sleep 1
	done
}

unavailable() {
	curl -fsS "http://127.0.0.1:$KILASFLOW_HOST_PORT/api/v1/node-types" | node -e '
		const found = JSON.parse(require("fs").readFileSync(0, "utf8")).find((type) => type.type === "kilasflow.executeCommand");
		console.log(found ? found.unavailable || "available" : "missing");
	'
}

compose -f "$work_dir/env.yaml" up -d --no-build || fail "the server's own image did not start"
ready
case "$(unavailable)" in
*Dockerfile.commands*) ;;
*) fail "the server's own image has no shell, and the node says: $(unavailable)" ;;
esac
compose down --timeout 5 >/dev/null 2>&1

[ -n "${KILASFLOW_SMOKE_SKIP_BUILD:-}" ] || compose -f compose.commands.yaml build || fail "the image did not build"
compose -f compose.commands.yaml -f "$work_dir/env.yaml" up -d --no-build || fail "the image did not start"
ready
[ "$(unavailable)" = available ] || fail "the node cannot be used in the image: $(unavailable)"

KILASFLOW_SMOKE_URL="http://127.0.0.1:$KILASFLOW_HOST_PORT/api/v1" node scripts/smoke-commands.mjs || fail "the workflow did not make the video"

[ "$(compose exec -T kilasflow id -u)" = 65532 ] || fail "the image does not run as the server's own user"
if compose exec -T kilasflow sh -c 'echo x > /app/kilasflow' 2>/dev/null; then
	fail "the server's own program can be changed"
fi
# What a command may and may not do, tried in the container itself.
CGO_ENABLED=0 go test -c -o "$work_dir/hostcommand.test" ./internal/hostcommand
chmod 755 "$work_dir" "$work_dir/hostcommand.test"
docker run --rm --network none --pids-limit 1024 --read-only --tmpfs /tmp:exec --cap-drop ALL --security-opt no-new-privileges \
	-v "$work_dir/hostcommand.test:/test/hostcommand.test:ro" -w /tmp --entrypoint /test/hostcommand.test \
	kilasflow-commands:local -test.v 2>&1 | grep -v 'level=\| INFO ' >"$work_dir/walls.log" || true
grep -E '^ *--- (FAIL|SKIP)|^(PASS|FAIL|panic)' "$work_dir/walls.log" || true
grep -q '^PASS$' "$work_dir/walls.log" || {
	cat "$work_dir/walls.log" >&2
	fail "a command did what it may not"
}

grep -q -- '--- PASS: TestACustomerRendersAVideo' "$work_dir/walls.log" || {
	cat "$work_dir/walls.log" >&2
	fail "a customer's command was not tried within its walls"
}

echo "smoke-commands: a command draws Thai into a video in the image, and the server's own image says it has no shell"

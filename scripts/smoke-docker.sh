#!/bin/sh
set -eu

repo_dir=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$repo_dir"

for command in curl docker; do
	command -v "$command" >/dev/null 2>&1 || {
		echo "smoke-docker: $command is required" >&2
		exit 1
	}
done

work_dir=$(mktemp -d "${TMPDIR:-/tmp}/kilasflow-smoke-docker.XXXXXX")
data_dir="$work_dir/data"
container="kilasflow-smoke-$(date +%s)-$$"
image=${KILASFLOW_SMOKE_IMAGE:-kilasflow:latest}

cleanup() {
	docker rm -f "$container" >/dev/null 2>&1 || true
	# The non-root container writes files under the bind mount (the code cache)
	# that the host user may not be allowed to delete; remove those from a
	# throwaway container as root, and never let cleanup fail the smoke test.
	if ! rm -rf "$work_dir" 2>/dev/null; then
		docker run --rm --user 0 -v "$work_dir:/work" --entrypoint /busybox/rm "$image" -rf /work/data >/dev/null 2>&1 ||
			docker run --rm -v "$work_dir:/work" busybox:1.37 rm -rf /work/data >/dev/null 2>&1 || true
		rm -rf "$work_dir" 2>/dev/null || echo "smoke-docker: could not remove $work_dir" >&2
	fi
}
trap cleanup EXIT INT TERM

wait_for_ready() {
	attempt=0
	while [ "$attempt" -lt 50 ]; do
		if curl -fsS "$1/api/v1/ready" >/dev/null 2>&1; then
			return 0
		fi
		if [ "$(docker inspect -f '{{.State.Running}}' "$container" 2>/dev/null || true)" != true ]; then
			docker logs "$container" >&2 || true
			return 1
		fi
		attempt=$((attempt + 1))
		sleep 1
	done

	echo "smoke-docker: container did not become ready" >&2
	docker logs "$container" >&2 || true
	return 1
}

docker info >/dev/null

# Three ways to get the image under test, in precedence order.
#
# KILASFLOW_SMOKE_PULL fetches it from a registry. That is the only mode that can
# prove a published multi-architecture image: pulling one tag has to resolve
# through the manifest list to something this machine can actually run, and a
# locally built single-architecture image demonstrates nothing about that.
# --pull=always is not enough on its own here, because the run below would then be
# the first thing to notice a missing tag, and it reports that far less clearly.
if [ "${KILASFLOW_SMOKE_PULL:-0}" = 1 ]; then
	docker pull "$image" >/dev/null
elif [ "${KILASFLOW_SMOKE_SKIP_BUILD:-0}" != 1 ]; then
	make docker
fi
mkdir "$data_dir"
chmod 777 "$data_dir"
docker run -d --name "$container" -p 127.0.0.1::8080 \
	-v "$data_dir:/app/data" "$image" >/dev/null
port=$(docker inspect -f '{{(index (index .NetworkSettings.Ports "8080/tcp") 0).HostPort}}' "$container")
base_url="http://127.0.0.1:$port"

wait_for_ready "$base_url"
curl -fsS "$base_url/api/v1/health" | grep -q '"status":"ok"'
curl -fsS "$base_url/api/openapi.json" | grep -q '"openapi"'
curl -fsS "$base_url/app/workflows/smoke" | grep -qi '<!doctype html>'
test -f "$data_dir/kilasflow.db"

# A new server answers nobody until it has an owner. This container does not say
# how its port is published, so creating one takes the code from its log.
status() {
	curl -sS -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' "$@"
}
owner='"email":"owner@example.com","password":"correct horse battery"'
code=$(docker logs "$container" 2>&1 | sed -n 's/.*\/setup#\([A-Z0-9-]*\).*/\1/p' | tail -1)
test -n "$code"
test "$(status "$base_url/api/v1/workflows")" = 401
test "$(status -d "{$owner}" "$base_url/api/v1/setup/owner")" = 403
test "$(status -d "{$owner,\"code\":\"$code\"}" -c "$work_dir/cookies" "$base_url/api/v1/setup/owner")" = 200
test "$(status -b "$work_dir/cookies" "$base_url/api/v1/workflows")" = 200
test "$(status -d "{$owner,\"code\":\"$code\"}" "$base_url/api/v1/setup/owner")" = 409
# The way back in for an owner who lost the password.
printf 'another horse battery\n' | docker exec -i "$container" /app/kilasflow -reset-password owner@example.com >/dev/null
test "$(status -d '{"email":"owner@example.com","password":"another horse battery"}' "$base_url/api/v1/auth/login")" = 200

echo "smoke-docker: passed"

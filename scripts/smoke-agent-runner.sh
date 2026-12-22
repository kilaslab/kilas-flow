#!/bin/sh
set -eu

# Proves the coding agents' container: the image builds, the server finds both
# agents on it through compose.agent-runner.yaml, it holds none of the server's
# secrets, and internal/codingagent's tests hold inside the container, the ones
# that run the agents' own programs included. No model is ever called: the last part
# runs with no network at all, against a scripted one.

repo_dir=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$repo_dir"

for command in curl docker go node; do
	command -v "$command" >/dev/null 2>&1 || {
		echo "smoke-agent-runner: $command is required" >&2
		exit 1
	}
done

# The server's image: `make docker` builds this one.
KILASFLOW_IMAGE=${KILASFLOW_SMOKE_IMAGE:-kilasflow:latest}
KILASFLOW_CODINGAGENT_RUNNER_TOKEN=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
KILASFLOW_HOST_PORT=${KILASFLOW_SMOKE_PORT:-18086}
export KILASFLOW_IMAGE KILASFLOW_CODINGAGENT_RUNNER_TOKEN KILASFLOW_HOST_PORT
project="kilasflow-smoke-agents-$$"
work_dir=$(mktemp -d "${TMPDIR:-/tmp}/kilasflow-smoke-agents.XXXXXX")

compose() {
	docker compose -p "$project" -f compose.yaml -f compose.agent-runner.yaml "$@"
}

cleanup() {
	compose down -v --timeout 5 >/dev/null 2>&1 || true
	rm -rf "$work_dir"
}
trap cleanup EXIT INT TERM

fail() {
	echo "smoke-agent-runner: $*" >&2
	compose logs --tail 40 >&2 || true
	exit 1
}

if [ -z "${KILASFLOW_SMOKE_SKIP_BUILD:-}" ]; then
	compose build agent-runner
fi
compose up -d --no-build || fail "the containers did not start"

attempt=0
until compose logs agent-runner | grep -q '"unavailable":\[\]' && curl -fsS "http://127.0.0.1:$KILASFLOW_HOST_PORT/api/v1/node-types" >/dev/null 2>&1; do
	attempt=$((attempt + 1))
	[ "$attempt" -lt 60 ] || fail "an agent cannot run in the image"
	sleep 1
done
# That first look at the catalogue sent the server to the runner. What it says
# from here on is what the runner answered.
sleep 3
attempt=0
until curl -fsS "http://127.0.0.1:$KILASFLOW_HOST_PORT/api/v1/node-types" >"$work_dir/types.json" 2>/dev/null &&
	node -e '
		const found = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8")).find((type) => type.type === "kilasflow.codingAgent");
		if (!found) throw new Error("the catalogue has no Coding Agent node");
		process.exit(found.unavailable ? 1 : 0);
	' "$work_dir/types.json"; do
	attempt=$((attempt + 1))
	[ "$attempt" -lt 60 ] || fail "the server did not find an agent on the runner"
	sleep 1
done

if compose exec -T agent-runner env | grep -q 'ENCRYPTION_KEY\|DATABASE'; then
	fail "the runner was given the server's settings"
fi
if compose exec -T agent-runner sh -c 'echo x > /usr/local/bin/kilasflow' 2>/dev/null; then
	fail "the runner's own files can be changed"
fi
compose exec -T agent-runner node -e '
	fetch("http://127.0.0.1:8090/v1/info").then((answer) => process.exit(answer.status === 401 ? 0 : 1))
' || fail "the runner answered a caller without the token"

CGO_ENABLED=0 go test -c -o "$work_dir/codingagent.test" ./internal/codingagent
chmod 755 "$work_dir" "$work_dir/codingagent.test"
docker run --rm --network none --read-only --tmpfs /tmp:exec --cap-drop ALL --security-opt no-new-privileges \
	-v "$work_dir/codingagent.test:/test/codingagent.test:ro" -w /tmp --entrypoint /test/codingagent.test \
	-e CI=1 -e KILASFLOW_TEST_CLAUDE=/usr/local/bin/claude -e KILASFLOW_TEST_OPENCODE=/usr/local/bin/opencode \
	kilasflow-agent-runner:local -test.v 2>&1 | grep -v '^time=' >"$work_dir/real.log" || true
grep -E '^ *--- (FAIL|SKIP)|--- .*TestReal|^(PASS|FAIL|ok|panic)' "$work_dir/real.log" || true
grep -q '^PASS$' "$work_dir/real.log" || {
	cat "$work_dir/real.log" >&2
	fail "the agents did not behave as expected"
}

echo "smoke-agent-runner: passed"

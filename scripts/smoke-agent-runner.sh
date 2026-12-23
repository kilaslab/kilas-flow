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
# A subscription's token, which opens nothing.
CLAUDE_CODE_OAUTH_TOKEN=smoke-token-that-opens-nothing
KILASFLOW_CODINGAGENT_SUBSCRIPTION_TENANT=default
KILASFLOW_HOST_ADDRESS=127.0.0.1
export KILASFLOW_IMAGE KILASFLOW_CODINGAGENT_RUNNER_TOKEN KILASFLOW_HOST_PORT KILASFLOW_HOST_ADDRESS
export CLAUDE_CODE_OAUTH_TOKEN KILASFLOW_CODINGAGENT_SUBSCRIPTION_TENANT
project="kilasflow-smoke-agents-$$"
work_dir=$(mktemp -d "${TMPDIR:-/tmp}/kilasflow-smoke-agents.XXXXXX")

# This script reads the catalogue without an account, on a server that nobody
# else can reach.
cat >"$work_dir/open.yaml" <<'YAML'
services:
  kilasflow:
    environment:
      KILASFLOW_AUTH_ENABLED: "false"
YAML

compose() {
	docker compose -p "$project" -f compose.yaml -f compose.agent-runner.yaml -f "$work_dir/open.yaml" "$@"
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
compose logs agent-runner | grep -q '"signed_in":\["Claude' || fail "the runner did not find the subscription"
if compose logs | grep -q "$CLAUDE_CODE_OAUTH_TOKEN"; then
	fail "the subscription's token is in the log"
fi
if docker inspect "$(compose ps -q kilasflow)" | grep -q "$CLAUDE_CODE_OAUTH_TOKEN"; then
	fail "the server was given the subscription's token"
fi
# Where the owner signs in, with the agents' own programs.
compose exec -T agent-runner sh -c '
	touch /data/login/claude/.x /data/login/opencode/.x && rm /data/login/claude/.x /data/login/opencode/.x &&
	CLAUDE_CONFIG_DIR=/data/login/claude claude auth login --help >/dev/null && HOME=/tmp XDG_DATA_HOME=/data/login opencode auth list >/dev/null 2>&1
' || fail "nobody can sign in on the runner"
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

# The one test that needs the internet: a skill from a public repository.
docker run --rm --read-only --tmpfs /tmp:exec --cap-drop ALL --security-opt no-new-privileges \
	-v "$work_dir/codingagent.test:/test/codingagent.test:ro" -w /tmp --entrypoint /test/codingagent.test \
	-e CI=1 -e KILASFLOW_TEST_INTERNET=1 kilasflow-agent-runner:local -test.run TestAFetchedSkill >"$work_dir/skill.log" 2>&1 || {
	cat "$work_dir/skill.log" >&2
	fail "a skill was not fetched"
}

echo "smoke-agent-runner: passed"

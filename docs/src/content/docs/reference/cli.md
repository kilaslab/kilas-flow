---
title: Command line
description: Create, run and inspect KilasFlow workflows from a shell, a script or a coding agent.
sidebar:
  order: 5
---

Each command calls the [HTTP API](/reference/api/). On a terminal it prints for people, and
one JSON document when a script reads it.

## Set it up

The CLI is the `kilasflow` binary that also runs the server. It works from any machine
that reaches the server. In a checkout, with Go installed:

```sh
go build -o kilasflow ./cmd/kilasflow
sudo mv kilasflow /usr/local/bin/
```

Make a key in the editor under **Settings**, **API keys**, and put it in `$TOKEN`. Then
tell the CLI where the server is and give it the key:

```bash
export KILASFLOW_URL=http://localhost:8080
printf '%s' "$TOKEN" | kilasflow auth login --token -   # checks the key, then stores it
kilasflow auth whoami
```

The address and the key are now in `~/.config/kilasflow/config.toml`. Skip the login on a
server that asks nobody to sign in. A coding agent needs [a key that can do
less](/guides/build-with-a-coding-agent/#2-give-it-a-key).

## A first session

Save this workflow as `workflow.json`. It calls a host that does not exist, so its run
fails and you can see how to read that.

```json title="workflow.json"
{
  "schemaVersion": 1,
  "name": "Orders",
  "nodes": [
    { "id": "start", "name": "Start", "type": "kilasflow.manual", "typeVersion": 1,
      "position": { "x": 0, "y": 0 } },
    { "id": "orders", "name": "Get orders", "type": "kilasflow.httpRequest", "typeVersion": 1,
      "position": { "x": 240, "y": 0 },
      "parameters": { "method": "GET", "url": "https://api.example.test/orders" } }
  ],
  "connections": [
    { "id": "c1", "kind": "main", "source": { "nodeId": "start", "port": "main" },
      "target": { "nodeId": "orders", "port": "main" } }
  ],
  "settings": {}
}
```

Create it, run it, and look at the run:

```bash
WORKFLOW_ID=$(kilasflow workflow create --file workflow.json --quiet)
kilasflow workflow list
EXECUTION_ID=$(kilasflow run "$WORKFLOW_ID" --input '{"n":1}' --wait --quiet)
kilasflow exec get "$EXECUTION_ID"
```

`run --wait` exits 1 because the run failed, and its message names the node. `exec get`
shows every node that ran:

```text
status       failed
trigger      manual
duration     4ms
failed node  orders: node "Get orders": Get "https://api.example.test": … no such host

node    run  attempt  status     duration  error
start   0    1        succeeded  0ms
orders  0    1        failed     1ms       node "Get orders": Get "https://api.example.test": …
```

Correct the address in the file, save it as a new revision, and run it again:

```bash
kilasflow workflow update "$WORKFLOW_ID" --file workflow.json
kilasflow run "$WORKFLOW_ID" --wait
kilasflow exec list --workflow "$WORKFLOW_ID" --status failed --limit 10
```

On the rest of this page, an id is a shell variable such as `$WORKFLOW_ID`. Fill it from
the command that made the thing: `--quiet` prints only the id. A comment `# exit N` says
that the example ends with that exit code. Every other example exits 0.

## Find a command

```bash
kilasflow help             # every command
kilasflow context --json   # what is on this server, for an agent's first turn
```

`kilasflow workflow` lists the commands of one group, and `kilasflow workflow list --help`
the flags of one command, with an example. `kilasflow help --json` also gives the API
operation each command calls and whether it is [guarded](#guardrails).

`context` only reads. It prints these sections under `data`:

| Section | Holds |
| --- | --- |
| `cli` | The binary's `version`. |
| `server` | `url`, `ready`, its health answer, and `authEnabled`. |
| `identity` | `tenantId`, `kind`, `label`, `keyId`, `userId`, and a scoped key's `scopes` and `workflowId`. |
| `workflows`, `datastores`, `credentials` | The first 20 of each, by id and name. |
| `nodeTypes` | `count`, the size of the node catalogue. |
| `skills` | Whether the [skills](#kilasflow-skills) are installed, and whether they have drifted. |

`truncated: true` marks a list with more on the server, and `approximate: true` a `count`
that is only a lower bound. A section the key may not read holds its own `error.code`, and
the command still exits 0. `context` fails only when the server is not ready. On a
server without sign-in, `identity` is `{"authDisabled": true}`.

## Flags every command takes

| Flag | What it does |
| --- | --- |
| `--json` | Prints the JSON envelope on a terminal too. Wins over `--quiet`. |
| `--quiet` | Prints only the id, the status or the verdict. A listing prints one id per line. |
| `--verbose` | Traces the requests on stderr, with secrets redacted. |
| `--yes` | Confirms a [guarded](#guardrails) command. |
| `--timeout` | How long the command may take, such as `10s`. 30 seconds by default. |
| `--url`, `--token`, `--token-file`, `--config` | Which server and key to use. See [Configuration](#configuration-and-token-handling). |

Commands that write to the server also take
[`--skills-used`](#saying-which-skills-informed-a-write). A listing answers
`{items, count, nextCursor}`. When there is a `nextCursor`, pass it as `--cursor` for the
next page. `--limit` sets the size of a page.

`--file` takes a path, or `-` for standard input. `--body`, `--values`, `--payload`,
`--parameters`, `--context`, `--settings`, `--metadata`, `--custom-data` and the `--input` of `tool call`
take JSON, `@<file>` or `-`.

## Configuration and token handling

The CLI looks for the address and the key here, and the first one wins:

1. `--url`, and `--token` or `--token-file`
2. `KILASFLOW_URL` and `KILASFLOW_TOKEN`
3. The file `--config <path>` names, or `~/.config/kilasflow/config.toml` without it.
   `--config ''` reads no file.
4. For the address only, `http://127.0.0.1:8080`

The file is TOML with two keys, `url` and `token`. `auth login` writes it with mode `0600`.

```bash
kilasflow version --url ''                  # the binary's own version, without a server
kilasflow workflow list --url ''            # exit 2: no server URL
kilasflow health --url http://127.0.0.1:1   # exit 1: nothing answers there
```

Keep the key out of your shell history:

- Pipe it into `auth login --token -`, or use `--token-file` or `KILASFLOW_TOKEN`.
  `auth login --token <value>` is refused with exit 2.
- `--token-file` suits CI. The CLI refuses a file that other users can read. Run
  `chmod 600` on it.
- The CLI never prints the key, not in a trace, an error or `auth whoami`.

## Output

With `--json`, or when stdout is not a terminal, a command prints one JSON envelope and
nothing else. On a terminal it prints text. A failure there is the reason, then what to do next, then
the first 20 problems the server listed, each with its place:

```text
kilasflow: workflow validation failed; fix what the message names and run it again; …
  connection c1 (body/connections/0): connection must reference declared source and target ports; node "Call API" has no input "nope", only "main"
  node call (body/nodes/1/parameters/url): node "call": url is required
```

```json
{"ok":true,"data":{"status":"ok","version":"0.1.0-dev"},"meta":{"operation":"get-health","durationMs":2}}
{"ok":false,"error":{"code":"scope_denied","message":"…","status":403,"detail":{"problem":{}}}}
```

| Field | Holds |
| --- | --- |
| `data` | The API's response, unchanged. |
| `error.code` | What went wrong. See [Exit codes](#exit-codes). |
| `error.message` | The reason, then what to do next. |
| `error.detail.problem` | The server's own [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem, with secrets redacted. |
| `error.detail.body` | The first 4 KiB of an error that is not JSON, such as a proxy's page. |
| `error.detail.execution` | The whole record of a run that failed under `run --wait`. |
| `error.detail.issues` | Every problem `pack validate`, `pack install` or `skills check` found. |
| `meta.operation` | The API operation, or the command's name for a local command. |
| `meta.warnings` | What the CLI noticed and did not refuse. Also on stderr. Absent when empty. |

```bash
$ kilasflow health --quiet
ok

$ kilasflow workflow create --file wf.json --quiet
wf_01a12070-fc70-7d1f-ac07-b630e724fa81
```

### Commands that stream

These write their bytes to stdout in place of the envelope. A failure is on stderr and in
the exit code.

| Command | Writes | For an envelope |
| --- | --- | --- |
| `exec tail` | One JSON event per line in a pipe, text on a terminal. | Use `exec trace`. |
| `datastore export` | CSV. | `--out <path>` |
| `skills export` | The index or the tar archive. | `--out <path>` |
| `skills show` | The document. | `--json` |
| `api`, `workflow export`, `exec binary`, `node icon`, `datastore files download` with `--out -` | The raw bytes. | Leave `--out -` out. |
| `mcp serve` | The MCP protocol. | None. |

## Exit codes

<!-- generated:exit-codes -->
| Code | Meaning | Agent response |
| --- | --- | --- |
| 0 | success | continue |
| 1 | error (5xx, network, unexpected shape) | report, do not retry blindly |
| 2 | usage error | fix the invocation |
| 3 | **refused by authority** (`403`, `401`, a guarded verb without `--yes`, or a guarded verb on a scoped token) | do not retry; ask the user or drop the step |
| 4 | not found (`404`) | the resource does not exist for this tenant |
| 5 | conflict (`409`) — optimistic concurrency, idempotency mismatch | re-read, then decide |
| 6 | not ready (`503`, or `429`) — migrations outstanding, subsystem unconfigured, throttled | wait, then retry |

The mapping from an HTTP status to the exit code and `error.code` is part of the contract:

| HTTP status | Exit | `error.code` |
| --- | --- | --- |
| `200`, `201`, `202`, `204` | 0 | — |
| `400`, `422` | 2 | `bad_request` |
| `401` | 3 | `unauthenticated` |
| `403` | 3 | `scope_denied` |
| `404` | 4 | `not_found` |
| `409` | 5 | `conflict` |
| `429` | 6 | `rate_limited` |
| `503` | 6 | `not_ready` |
| any other `5xx` | 1 | `server_error` |
| any other status | 1 | `http_error` |

Code 3 is the important one, because it is not one condition. Four different refusals share it and are told apart by `error.code`:

| `error.code` | Means |
| --- | --- |
| `scope_denied` | a `403`, or a guarded verb called with a scoped agent token: this credential may not do this, whatever the flags |
| `unauthenticated` | a `401`: no usable credential was presented |
| `confirmation_required` | a guarded verb was called without `--yes` |
| `monthly_execution_limit_reached` | a `429` with this code from the server, the one that waiting does not help: the workspace has used its [runs for the month](/operate/tenants/#runs-per-month) |
<!-- /generated:exit-codes -->

`error.code` can also be one of these:

| `error.code` | Exit | Means |
| --- | --- | --- |
| `usage` | 2 | A wrong command, flag or argument. |
| `network_error` | 1 | No answer from the server. Check the address and that it runs. |
| `config_error` | 1 | The configuration file could not be read or written. |
| `output_error` | 1 | The output could not be written, for example on a full disk. |
| `answer_too_large` | 1 | Only from the server's own `/mcp`: the answer is over 4 MB. What was asked for was done. |
| `unexpected_response`, `unexpected_shape` | 1 | The answer, or the server's OpenAPI document, is not what this version of the CLI expects. |
| `error` | 1 | Another local failure. |
| `execution_failed` | 1 | The run you waited for failed or was cancelled. |
| `timeout` | 1 or 6 | `--timeout` passed: 1 from `run --wait`, 6 from `exec tail`. |
| `stream_closed` | 6 | The event feed closed before the run ended. |
| `invalid_pack`, `digest_mismatch` | 1 | The pack has a problem, or its bytes are not the ones approved. |
| `digest_required` | 2 | The pack brings no `pack.sha256` and you passed no `--sha256`. |
| `already_installed`, `pack_busy` | 5 | The pack's name is taken, or another install is running. |
| `install_conflict` | 5 | An installed skill file differs from this binary's. |
| `skills_drift` | 1 | `skills check` found a difference. |
| `bundle_unreadable` | 1 | The skills inside the binary could not be read. |
| `mcp_catalogue`, `mcp_transport` | 1 | `mcp serve` could not build its tools, or its connection failed. |

## Guardrails

A guarded command publishes, destroys, or hands out access. It has two gates:

- **`--yes`.** Without it the command sends nothing and exits 3 with
  `confirmation_required`. An agent passes `--yes` only when the user asked for that step.
- **A tenant-wide key**, but for the exceptions below. A key with scopes gets exit 3 with `scope_denied`, whatever the
  flags. Do not retry: use another key or drop the step.

| Needs | Commands |
| --- | --- |
| `--yes`, and a tenant-wide key or one with `workflow:activate` | `workflow activate`, `deactivate`<br>`workflow staging set`, `promote`, `stop`, and `workflow rollback` |
| `--yes` and a tenant-wide key | `workflow import`, `import-all`, `publish`, `delete`<br>`exec delete`<br>`credential create`, `import-n8n`, `update`, `delete`<br>`datastore create`, `rename`, `clear`, `delete`<br>`datastore columns add`, `rename`, `drop`, `unique`<br>`api-key create`, `revoke`<br>`endpoint host set`, `clear`<br>`endpoint keys create`, `delete`<br>`embed create-session` |
| `--yes` and the [operator key](/operate/tenants/#the-operator-credential) | `tenant create`, `update`, `delete`, `create-key`<br>`tenant hosts remove`<br>`tenant users create`, `disable`, `enable`, `set-password` |
| A tenant-wide key only | `event publish`, `event subscriptions`<br>`credential test`, `test-payload`<br>`workflow set-metadata`<br>`api-key list` |
| `--yes`, and a scope that allows it | `datastore rows delete`, `datastore files clear` (`datastore:write`)<br>`variable create`, `update`, `delete` (`workflow:write`)<br>`schedule create`, `update`, `delete` (`workflow:write`) |
| `--yes` only, because they change files on this machine | `pack install`, `uninstall` |

Reaching the same operation through [`kilasflow api`](#any-operation-kilasflow-api) or the
[MCP server](#kilasflow-mcp-serve) passes the same gates.

### Saying which skills informed a write

A command that writes to the server takes `--skills-used <name,name>`: the skills an agent
used for it. The server records them beside who made the change: on a workflow's revision,
on its publish events, and in a credential's audit trail. It keeps 32 names of up to 128
bytes each. A name this binary does not ship is still sent, with a warning.

## `kilasflow auth`

```bash
printf '%s' "$TOKEN" | kilasflow auth login --token -

# The tenant, the key and its scopes
kilasflow auth whoami --json

# Remove the stored key and keep the address
kilasflow auth logout
```

`auth login` asks the server about the key first and stores only one that works. It
prints `url`, `tenantId`, `kind` and `configPath`.

## `kilasflow workflow`

### Read and edit

```bash
# Newest first. Filters combine
kilasflow workflow list --limit 20 --json
kilasflow workflow list --tag billing --json
kilasflow workflow list --name orders --json
kilasflow workflow list --active false --quiet
kilasflow workflow list --metadata folder=billing --json

# The workflow with its newest document
kilasflow workflow get "$WORKFLOW_ID"

# Check a document and save nothing
kilasflow workflow validate --file patch.json
kilasflow workflow validate --file - --quiet < patch.json   # true or false

# Save a new workflow, or a new revision of one
kilasflow workflow create --file workflow.json --quiet
kilasflow workflow get "$WORKFLOW_ID" --json > edited.json
kilasflow workflow update "$WORKFLOW_ID" --file edited.json
kilasflow workflow update "$WORKFLOW_ID" --file edited.json   # exit 5: edited.json is a revision behind now
kilasflow workflow update "$WORKFLOW_ID" --file workflow.json --quiet
kilasflow workflow update "$WORKFLOW_ID" --file workflow.json --base-version "$VERSION_ID"   # exit 5: a newer revision exists

# Rename a node, and every expression and script that reads it by name
kilasflow workflow rename-node "$WORKFLOW_ID" "HTTP Request" "Get orders"

# Lay the nodes out from left to right, as the editor's Tidy up does
kilasflow workflow tidy "$WORKFLOW_ID"

# Copy it
kilasflow workflow duplicate "$WORKFLOW_ID" --name "Orders (copy)" --quiet
```

- `create`, `update` and `validate` read what `workflow get` and `get-version` print, also
  with the envelope around it. You can edit that file and send it back.
- `update` needs the whole document. What the file leaves out is not in the new revision,
  and that includes `tags`.
- An active workflow keeps running its old revision until you `activate` or `publish`.
- A file from `workflow get` says which revision it was read at. If somebody saved since,
  `update` exits 5: read it again and redo the edit. `--base-version` does this for a bare
  document. Without either, the save always goes through.
- `rename-node` takes the node's name or id. `rename-node` and `tidy` save a revision, and
  nothing when nothing changed. Notes move with the nodes they stood behind.
- `validate` exits 0 for an invalid document too. Read `data.valid`, and `data.diagnostics`
  for the node, the field and the reason. It also reports an expression that does not
  parse or names a node that does not exist.

### Revisions and publishing

```bash
kilasflow workflow versions "$WORKFLOW_ID" --limit 20 --cursor "$CURSOR"
kilasflow workflow get-version "$WORKFLOW_ID" "$VERSION_ID"

# What changed since the live revision, or between any two
kilasflow workflow diff "$WORKFLOW_ID"
kilasflow workflow diff "$WORKFLOW_ID" --from "$VERSION_ID" --json

# Save an older document as the newest revision
kilasflow workflow restore "$WORKFLOW_ID" "$VERSION_ID" --reason "bad mapping"

# Make the latest revision the live one, or any revision you name
kilasflow workflow activate "$WORKFLOW_ID" --yes
kilasflow workflow activate "$WORKFLOW_ID" --base-version "$VERSION_ID" --yes   # exit 5: a newer revision exists
kilasflow workflow publish "$WORKFLOW_ID" "$VERSION_ID" --reason "roll back" --yes

# Who published what, with the reasons
kilasflow workflow publish-events "$WORKFLOW_ID"

# The public address of each webhook trigger
kilasflow workflow webhooks "$WORKFLOW_ID"

# Whether its polling and message queue triggers work, and why not
kilasflow workflow triggers "$WORKFLOW_ID"

kilasflow workflow deactivate "$WORKFLOW_ID" --yes
kilasflow workflow activate --all --yes
kilasflow workflow deactivate --all --yes
kilasflow workflow delete "$WORKFLOW_ID" --yes
kilasflow workflow get "$WORKFLOW_ID"   # exit 4: it is gone
```

- `activate` puts live whatever is latest, which can be a draft somebody is editing. With
  `--base-version` it stops when that is not the revision you looked at.
- `diff` lists the nodes, parameters, connections and settings that differ. `cosmeticOnly`
  is true when only positions and notes do.
- `publish` also activates a workflow that was off. Use it to roll back.
- A webhook's address stays the same, so you can hand it out early. It answers `404` until
  the workflow is active.
- `activate --all` works out the order: a workflow that calls another is activated after it.
  If the server still refuses some at the end, it names the first. `data.changed` lists
  the ids that changed.

### Get a real request while you build

```bash
# Prints the address to call, and waits there for 5 minutes. Nothing runs
kilasflow workflow listen "$WEBHOOK_WORKFLOW_ID" "$NODE_ID"

# The request, once it came
kilasflow workflow listen-status "$WEBHOOK_WORKFLOW_ID" "$NODE_ID"

# Stay until the next request comes, or until the time is over
kilasflow workflow listen "$WEBHOOK_WORKFLOW_ID" "$NODE_ID" --restart --seconds 10 --wait   # exit 1: nobody called

kilasflow workflow listen-stop "$WEBHOOK_WORKFLOW_ID" "$NODE_ID"
```

- It is for a [webhook trigger](/concepts/webhooks/#try-it-with-a-real-request) of a workflow
  that is not active. An active one answers `409`, because a request runs it.
- Give `data.request` to `kilasflow run --input` to try the workflow with it.

### Staging

Serve a revision of a workflow's API beside the published one, [with test credentials and
data](/concepts/api-endpoints/#staging).

```bash
# Put the latest revision on staging, with a test credential in place of the live one
kilasflow workflow staging set "$API_WORKFLOW_ID" --credential "$CREDENTIAL_ID=$TEST_CREDENTIAL_ID" --yes
kilasflow workflow staging get "$API_WORKFLOW_ID"

# Publish the revision on staging, and go back to the one before it
kilasflow workflow staging promote "$API_WORKFLOW_ID" --yes
kilasflow workflow rollback "$API_WORKFLOW_ID" --reason "wrong totals" --yes

kilasflow workflow staging stop "$API_WORKFLOW_ID" --yes
```

- `set` exits 2 when a stand-in is missing, and `error.detail.problem.errors` names each. Pass
  `--credential`, `--data-table`, `--workflow` or `--collection` as `live=test`. Give the
  same id twice to share production's.
- `get` has `needs`, the stand-ins chosen so far, and `baseUrl`, the address.
- `--revision` on `promote` and `rollback` refuses the move with exit 5 when somebody else
  changed it in between.
- `endpoint list`, `openapi`, `requests`, `stats` and `keys create` and `exec list` take
  `--environment staging`.

### Import and export n8n workflows

With `--dir`, a file that can't be imported doesn't stop the others. The command then fails,
`data.imported` lists what was saved, and `data.failed` each other file and why. Import only
those again.

```bash
kilasflow workflow import --file n8n.json --yes --quiet
kilasflow workflow import --dir exports/ --yes
kilasflow workflow import --file n8n.json --name "Orders from n8n" --yes --quiet

# A whole n8n export: first the report, then the import, with the calls connected
kilasflow workflow import-all --file export.json --preview
kilasflow workflow import-all --file export.json --connect-by-name --yes

# Translate and save nothing. --workflow n8nId=workflowId swaps ids in Execute Workflow nodes
kilasflow workflow convert --file n8n.json

# The import report stored with a revision
kilasflow workflow diagnostics "$WORKFLOW_ID" --version-id "$VERSION_ID"

kilasflow workflow export "$WORKFLOW_ID" --format n8n
kilasflow workflow export "$WORKFLOW_ID" --out n8n.json
kilasflow workflow export --all --out-dir backup/
```

- `import` takes the file n8n wrote, as it is. The answer has the saved workflow, its
  webhook addresses and `unsupported`, the parts that did not come over.
- `--workflow n8nId=workflowId`, on `import` and `convert`, points an Execute Workflow node
  at the KilasFlow workflow that took the place of the n8n one. Repeat it for each.
- `--dir` imports every `.json` in name order and stops at the first one the server refuses.
- `export --out` writes a file that n8n's **Import from File** reads. What n8n cannot hold
  is in the envelope under `lossy`, or on stderr with `--out -`. `--all` names the files by
  workflow id.

### Try a draft, read a contract

```bash
# Run a document as this workflow without saving it
kilasflow workflow run-draft "$WORKFLOW_ID" --file patch.json --wait
kilasflow workflow run-draft "$WORKFLOW_ID" --file patch.json --destination-node set --destination-mode exclusive --quiet

# The input and output schemas it declares to workflows that call it
kilasflow workflow contract "$WORKFLOW_ID"

# Replace the labels your own system keeps on it
kilasflow workflow set-metadata "$WORKFLOW_ID" --metadata '{"folder":"billing"}'
```

- `run-draft` takes the flags of [`run`](#kilasflow-run) except `--revision` and
  `--idempotency-key`. It needs both `workflow:write` and `workflow:run`.
- `set-metadata` removes every key you leave out, and `{}` clears them all. It needs a
  tenant-wide key.

## `kilasflow run`

```bash
# Start from one trigger, or from every trigger without --trigger
kilasflow run "$WORKFLOW_ID" --input '{"n":1}' --trigger manual

# Wait for the end. Prints the run's id first
kilasflow run "$WORKFLOW_ID" --input-file payload.json --wait --quiet

# One revision, instead of the latest saved one
kilasflow run "$WORKFLOW_ID" --revision "$VERSION_ID"

# Only up to one node, as a test run
kilasflow run "$WORKFLOW_ID" --destination-node set --test

# Safe to repeat: the second call returns the first run
kilasflow run "$WORKFLOW_ID" --idempotency-key order-42
kilasflow run "$WORKFLOW_ID" --idempotency-key order-42 --quiet
```

- `run` uses the latest **saved** revision, also when an older one is active.
- `--input` takes JSON or `@<file>`. `--input-file` takes a path or `-`. The JSON is one object, the
  item the run starts with: a list, a text or a number exits 2.
- `--destination-node` stops after that node, and `--destination-mode exclusive` before it.
  `--test` marks a [test run](/guides/test-runs/).
- Without `--wait` the command returns as soon as the server accepts the run.
- With `--wait`, a run that succeeded exits 0 with its record in `data`. One that failed or
  was cancelled exits 1 with `execution_failed`, and `error.message` names the first node
  that failed.
- `--wait` gives up after five minutes, or after `--timeout`, with exit 1 and `timeout`. The
  run goes on: read it with `exec get`. `--poll` sets how often it looks, 500 ms by default.
- The same `--idempotency-key` with a different request exits 5. Without a key, a second
  call is a second run.

## `kilasflow exec`

```bash
# Also --trigger, --started-after and --started-before (RFC 3339)
kilasflow exec list --workflow "$WORKFLOW_ID" --status failed --limit 10
kilasflow exec list --custom-data order=42

# The record, with every node's input, output and error
kilasflow exec get "$EXECUTION_ID"

# The steps without their data, or with at most so many bytes of it
kilasflow exec get "$EXECUTION_ID" --no-data
kilasflow exec get "$EXECUTION_ID" --max-data 65536

kilasflow exec cancel "$EXECUTION_ID"

# Run it again with the same input. --current-revision uses the corrected workflow
kilasflow exec retry "$EXECUTION_ID" --quiet

# The run's events: in one envelope, or one line each as they arrive
kilasflow exec trace "$EXECUTION_ID" --json
kilasflow exec tail "$EXECUTION_ID"

kilasflow exec delete "$EXECUTION_ID" --yes
```

- A status is `queued`, `running`, `cancelling`, `waiting`, `succeeded`, `failed` or
  `cancelled`. `--status` repeats.
- `cancel` only asks. Read the run back to see whether it stopped.
- `retry` runs the revision the first run used. It exits 5 while that run is still going.
- `delete` removes a finished run with its files for good. It exits 5 for one that has not
  ended: cancel it first.
- `trace` returns after 30 seconds, or `--timeout`, with `terminal: false` if the run is
  still going. Pass its `lastEventId` as `--from` to go on. `truncated: true` means some
  events are missing: `exec get` has every node run.
- `tail` follows the run to its end and exits 0, also when the run failed. With `--timeout`
  it exits 6 if the run has not ended by then.

### What a run left behind

```bash
# The document it ran, also for an unsaved draft
kilasflow exec document "$EXECUTION_ID"

# A file one of its items carries. The id is in the item's `binary` data
kilasflow exec binary "$EXECUTION_ID" "$BINARY_ID"
kilasflow exec binary "$EXECUTION_ID" "$BINARY_ID" --out orders.json

# Answer a question a Respond to Chat node waits on, in a run of the editor's chat
kilasflow exec chat-reply "$EXECUTION_ID" --session chat-1 --message "Yes, ship it"   # exit 3: an API key may not
```

- Without `--out`, `data` has the file's `name`, `contentType`, `bytes` and its content, as
  `text` or as `base64`. `--out <path>` writes the file with mode `0600`, and `--out -`
  streams it. `node icon` and `datastore files download` work the same way.
- `chat-reply` needs the `sessionId` of the message that started the run. On a server with
  sign-in, an API key gets `scope_denied`: answer in the editor.

## `kilasflow debug`

Try an expression on a run that already happened. Nothing runs again.

```bash
kilasflow debug eval '$("HTTP Request").first().json.status' --execution "$EXECUTION_ID"

# As the parameters of one node saw it
kilasflow debug eval '$json.status' --execution "$EXECUTION_ID" --node set
kilasflow debug eval '$json.status' --execution "$EXECUTION_ID" --node set --run 0 --item 0

# As a node connected behind "set" would see it, before you add one
kilasflow debug eval '$json.status' --execution "$EXECUTION_ID" --node set --output 0

# Only the value
kilasflow debug eval '$("Set").first().json.n' --execution "$EXECUTION_ID" --quiet

kilasflow debug eval '$json.status' --execution "$EXECUTION_ID" --node set --run 3   # exit 2: the node ran once
```

- With `--node`, `$json` is an item that node **received**. With `--output` as well, it is
  an item the node **put out** on that output, so you can try an expression for the next
  node before it exists.
- `--run` and `--item` count from 0. They default to the last run that received items, and
  its first item. `--run`, `--item` and `--output` need `--node`.
- `--execution` is required. Find the id with `exec list`.

## `kilasflow node`

What each node type is called and what it takes.

```bash
kilasflow node search "send telegram message"        # find one by what it does
kilasflow node list --json                           # every definition, over 1 MB
kilasflow node describe kilasflow.httpRequest
kilasflow node describe httpRequest                  # the short name works too
kilasflow node describe n8n-nodes-base.httpRequest   # and the n8n name
kilasflow node describe set --version 1              # an older version, as a saved node may have
kilasflow node describe htpRequst                    # exit 4: the message suggests the closest names

# The choices of a dropdown field
kilasflow node options kilasflow.executeWorkflow --property workflowId --mode list
kilasflow node options kilasflow.lmChatOpenAi --property model --mode list --param baseUrl=https://gateway.example.test/v1 --credential "$CREDENTIAL_ID"   # exit 1: the server may not call that host
kilasflow node options kilasflow.lmChatOpenAi --property model --mode list --parameters '{"baseUrl":{"mode":"expression","value":"{{ $json.baseUrl }}"}}'

# The columns a mapping field fills, with their types
kilasflow node schema kilasflow.datastore --property columns --param dataTableId="$DATASTORE_ID"

# What an expression may use, and a node's icon
kilasflow node grammar
kilasflow node icon kilasflow.openAi --theme dark --out icon.svg
```

- `search` prints the best matches first, 10 of them unless `--limit` says otherwise, with
  the credential types each can use. `--category Triggers` keeps to one category.
- `describe` answers with the newest version. A short name that two node types share exits
  2 and names both.
- `options` and `schema` need `--property`. For a field with
  several modes, `--mode` picks the list; without it, you get the first one it has.
- `--credential` is for a list from an outside service, such as the models of a chat model.
- Some lists depend on other fields, such as `baseUrl`. Set each with
  `--param name=value`, which always sends a string, or all of them as JSON with
  `--parameters`. If one is an expression, the list is empty and `reason` says so.
- `icon` exits 4 for a node that uses a built-in icon. `--theme` is `light` or `dark`.
- `options`, `schema` and `icon` take `--version` for an older version of the node.

## `kilasflow credential`

```bash
kilasflow credential list --limit 20
kilasflow credential get "$CREDENTIAL_ID"

# Does it work? Prints true or false
kilasflow credential test "$CREDENTIAL_ID" --quiet

# Each type with the fields it takes
kilasflow credential types

kilasflow credential create --file credential.json --yes --quiet
kilasflow credential update "$CREDENTIAL_ID" --file credential.json --yes

# Test fields without storing them
kilasflow credential test-payload httpHeaderAuth --file credential-fields.json

# Bring the credentials of an n8n server along
kilasflow credential import-n8n --file credentials.json --preview
kilasflow credential import-n8n --file credentials.json --yes

kilasflow credential delete "$CREDENTIAL_ID" --yes
kilasflow credential delete "$IN_USE_CREDENTIAL_ID" --yes   # exit 5: a workflow uses it
kilasflow credential delete "$IN_USE_CREDENTIAL_ID" --force --yes
```

```json title="credential.json"
{
  "name": "Billing API",
  "type": "httpHeaderAuth",
  "fields": { "name": "X-Api-Key", "value": "<api-key>" }
}
```

- No command prints a stored secret. `credential get` shows it as `••••••••`. Send that back
  in `update` to keep the stored value.
- `test-payload` reads `{fields, credentialId?, allowedDomains?}`. With `credentialId`, a
  placeholder stands for that credential's stored value.
- `credential get` lists the workflows that use it under `usedBy`.
- `import-n8n` takes [the decrypted export of n8n](/guides/n8n-migration/#bring-the-credentials). It
  prints names and types, never a value, and leaves alone what is here under the same name and
  type. There is no tool for it over MCP: a person runs it.
- An OAuth credential is connected in the editor, where a person presses **Connect**.

## `kilasflow datastore`

### Rows

```bash
kilasflow datastore list
kilasflow datastore get "$DATASTORE_ID"

# Read rows
kilasflow datastore rows "$DATASTORE_ID" --limit 50
kilasflow datastore rows "$DATASTORE_ID" --where status=active --sort qty:desc --select sku --select qty
kilasflow datastore rows get "$DATASTORE_ID" "$ROW_ID"
kilasflow datastore rows count "$DATASTORE_ID" --where status=active
kilasflow datastore rows count "$DATASTORE_ID" --filter '{"type":"and","filters":[{"columnName":"qty","condition":"gt","value":2}]}' --quiet

# Write rows
kilasflow datastore rows insert "$DATASTORE_ID" --values '{"sku":"A-1","qty":3,"status":"active"}'
kilasflow datastore rows insert "$DATASTORE_ID" --values '{"sku":"A-9"}' --idempotency-key order-9 --quiet
kilasflow datastore rows update "$DATASTORE_ID" --where sku=A-1 --values '{"qty":5}'
kilasflow datastore rows upsert "$DATASTORE_ID" --where sku=B-2 --values '{"qty":1}'
kilasflow datastore rows increment "$DATASTORE_ID" qty --where sku=A-1 --amount 2
kilasflow datastore rows delete "$DATASTORE_ID" --where sku=A-1 --yes
kilasflow datastore rows delete "$DATASTORE_ID" --yes   # exit 2: it does not say which rows

# Files in and out
kilasflow datastore rows import "$DATASTORE_ID" --file orders.csv
kilasflow datastore rows import-status "$DATASTORE_ID" "$IMPORT_ID"
kilasflow datastore export "$DATASTORE_ID" > rows.csv
kilasflow datastore export "$DATASTORE_ID" --out rows.csv --json
kilasflow datastore export "$DATASTORE_ID" --system-columns > rows.csv   # with id, createdAt and updatedAt
```

- `--where column=value` means equal, and repeats. All must match, or any with
  `--match any`. A value that looks like JSON is read as JSON, so quote a number in a text
  column: `--where 'code="123"'`. For any other comparison use `--filter`.
- `update`, `upsert`, `increment` and `delete` refuse to run without a condition.
  `datastore clear` empties a table.
- `--sort` takes `column`, `column:asc` or `column:desc`, up to five times. A cursor works
  only with the filter and order it came from.
- `upsert` inserts a row when nothing matches. `increment` adds 1 unless `--amount` says
  otherwise, and a negative amount subtracts.
- `--idempotency-key` on `insert` and `upsert` makes a retry safe. `--if-updated-at` on
  `update` and `delete` exits 5 when the row has changed since that `updatedAt`.
- `rows import` reads CSV with a header, a JSON array, or one JSON row per line. It goes by
  the file's extension, or `--format csv|json|ndjson`. Standard input is read as JSON. One
  bad row and nothing is imported.
- `--timezone Asia/Jakarta` is the zone of dates in the file that have no offset. It is UTC
  without it.
- `--upsert-on <column>` updates the row with the same value in that unique column. Over 5
  MiB an import needs `--async`, which answers with a job for `import-status`.

### Tables and columns

```bash
kilasflow datastore create orders --yes --quiet
kilasflow datastore create customers --columns '[{"name":"email","type":"string","required":true,"unique":true}]' --yes --quiet
kilasflow datastore rename "$DATASTORE_ID" orders-2026 --yes

kilasflow datastore columns add "$DATASTORE_ID" note --type string --yes
kilasflow datastore columns rename "$DATASTORE_ID" note memo --yes
kilasflow datastore columns drop "$DATASTORE_ID" memo --yes
kilasflow datastore columns add "$DATASTORE_ID" stage --type options --option open --option closed --default open --yes
kilasflow datastore columns add "$DATASTORE_ID" code --type string --yes
kilasflow datastore columns unique "$DATASTORE_ID" code --unique true --yes

# Draft a workflow that serves the table as a REST API, and save nothing
kilasflow datastore endpoint-workflow "$DATASTORE_ID" --resource orders --operations list,get

# Delete every row, or the table
kilasflow datastore clear "$DATASTORE_ID" --yes
kilasflow datastore delete "$DATASTORE_ID" --yes
```

- `--columns` takes a JSON array, or `@<file>`. A column has a `name` and a `type`, and may
  have `required`, `unique`, `default`, `options`, `references` and `accept`.
- A column's `--type` is `string`, `number`, `integer`, `decimal`, `boolean`, `date`,
  `dateOnly`, `options`, `json`, `reference` or `file`.
- `--unique`, `--required` and `--default <json>` describe the column. An `options` column
  takes `--option`, a `reference` column `--references <datastoreId>`, and a `file` column
  `--accept <type/subtype>`.
- `columns unique` exits 5 when rows already repeat a value.
- `endpoint-workflow` puts the document in `data.document`. Save it with
  `workflow create`. Its callers need an endpoint key, unless you pass
  `--authentication none`, which answers anybody.

### Files in a data table

A `file` column holds one file per row. The argument after the table is the row's id.

```bash
kilasflow datastore columns add "$DATASTORE_ID" invoice --type file --yes
kilasflow datastore rows insert "$DATASTORE_ID" --values '{}' --quiet   # 1 in an empty table
kilasflow datastore files upload "$DATASTORE_ID" 1 invoice --text "paid" --name note.txt
kilasflow datastore files upload "$DATASTORE_ID" 1 invoice --from payload.json
kilasflow datastore files download "$DATASTORE_ID" 1 invoice --out note.txt
kilasflow datastore files clear "$DATASTORE_ID" 1 invoice --yes
```

`upload` replaces the file the row had. It takes `--from <path>` or `-`, `--text` or
`--base64`. A file may be 10 MiB, unless the server's
[`binary.max_file_bytes`](/operate/configuration-reference/) says otherwise.

## `kilasflow variable`

Values that every workflow reads as `$vars.KEY`.

```bash
kilasflow variable list
kilasflow variable create REGION --value jakarta --yes --quiet
kilasflow variable update "$VARIABLE_ID" --value bandung --yes
kilasflow variable delete "$VARIABLE_ID" --yes
```

A variable is plain text that `variable list` prints. Put a secret in a
[credential](#kilasflow-credential). A change counts from each workflow's next run.
`update` changes `--value`, `--key` or both.

## `kilasflow schedule`

```bash
kilasflow schedule list --limit 20

# Read an expression in plain words, with its next run times
kilasflow schedule preview --cron "TZ=Asia/Jakarta 0 9 * * 1-5" --count 5
kilasflow schedule timezones --quiet

# --active false stores it paused. --node starts from one trigger
kilasflow schedule create "$WORKFLOW_ID" --cron "0 9 * * *" --active false --yes --quiet
kilasflow schedule update "$SCHEDULE_ID" --cron "0 8 * * *" --yes
kilasflow schedule update "$SCHEDULE_ID" --active true --yes
kilasflow schedule update "$SCHEDULE_ID" --yes   # exit 2: nothing to change
kilasflow schedule delete "$SCHEDULE_ID" --yes
```

- An expression has five fields, or six with seconds first. It is in UTC unless it starts
  with a zone, such as `TZ=Asia/Jakarta`.
- `preview --locale id` describes the times in Indonesian. An agent should show the user
  what `preview` answers before it creates the schedule.
- `update` changes only what you pass.
- A Schedule Trigger node in a workflow makes its own schedule when you activate the
  workflow. Change that one in the document.

## `kilasflow event`

Start every active workflow that listens for an [event](/guides/app-events/). It needs a
tenant-wide key.

```bash
kilasflow event publish order.paid --payload '{"orderId":"A-1"}'
kilasflow event publish order.paid --payload @payload.json --idempotency-key order-A-1
kilasflow event publish order.paid --custom-data '{"customer":"Sari"}'   # labels the runs it starts
kilasflow event subscriptions   # the types active workflows listen for
```

- The type has to match exactly. An event nobody listens for is accepted and starts nothing.
- `--event-id` is your own id for the event: sent again within five minutes, it reaches each
  workflow once. `--idempotency-key` makes a retry of the same request safe.
- `--occurred-at` is an RFC 3339 time, now by default.

## `kilasflow tool`

Call the tools that active workflows publish with a Tool Trigger.

```bash
kilasflow tool list
kilasflow tool call check_order_status --input '{"receipt":"SRV-0012"}'   # exit 4: no active workflow publishes it
```

- `tool list` gives each tool's name, description and input schema. An input that does not
  fit the schema exits 2 and runs nothing.
- `--context` is a JSON object with what you know beside the input. The workflow reads it as
  `$json.context`.
- `"status": "running"` means no answer within 25 seconds. Repeat the call with the same
  `--idempotency-key` to wait for it without running it again.

## `kilasflow api-key`

Keys for this tenant. For another tenant use `tenant create-key`, and for callers of your
published endpoints `endpoint keys create`.

```bash
kilasflow api-key list --limit 20
kilasflow api-key create --label agent --scope workflow:read --scope workflow:run --yes
kilasflow api-key create --label "one workflow" --scope workflow:run --workflow "$WORKFLOW_ID" --expires-at 2099-01-01T00:00:00Z --yes --quiet
kilasflow api-key revoke "$KEY_ID" --yes
```

- **A key without `--scope` can do everything in the tenant.** The [scopes](/operate/tenants/#scoped-api-keys)
  are `workflow:read`, `workflow:write`, `workflow:run`, `workflow:activate`,
  `datastore:read` and `datastore:write`.
- The key is shown once, as `token`. For every command that makes a key, `--quiet` prints
  the key and not its id.
- `revoke` works at once and cannot be undone.

## `kilasflow endpoint`

The [API your workflows publish](/concepts/api-endpoints/), who called it, and its keys.

```bash
kilasflow endpoint list
kilasflow endpoint openapi

# The last seven days, newest first. Also --method and --pattern
kilasflow endpoint requests --outcome serverError --limit 20
kilasflow endpoint stats --window 24h

# Read the DNS record that proves a domain, serve the API there, and stop again
kilasflow endpoint host get --host api.acme.com
kilasflow endpoint host set api.acme.com --yes   # exit 2: until that record is there
kilasflow endpoint host clear --yes

kilasflow endpoint keys list
kilasflow endpoint keys create --name partner --endpoint "GET /v1/orders" --rate-limit 60 --yes
kilasflow endpoint keys delete "$ENDPOINT_KEY_ID" --yes
```

- `--outcome` is `success`, `clientError` or `serverError`. For the next page of
  `requests`, pass `next` as `--before`. The log holds no body, header or parameter value.
- `--window` is `1h`, `24h` or `7d`.
- `host set` takes a [host name](/concepts/api-endpoints/#a-host-for-your-api) with no scheme
  or port. Point it at this server first, and make the DNS record that `host get` names.
  Without the record the answer is 422 and names it too.
- `--endpoint` repeats. Without it the key calls every endpoint. `--rate-limit` is requests
  a minute. The key cannot call the management API.

## `kilasflow overview`, `usage` and `notification`

```bash
# Counts, and the last 24 hours of runs with the newest failures
kilasflow overview

# Runs, run time, model calls and tokens, over UTC days with both ends included
kilasflow usage --granularity total
kilasflow usage --from 2026-11-01 --to 2026-11-30 --granularity month

# Outgoing notifications the server gave up on
kilasflow notification deliveries --status dead --limit 20
```

`usage` covers this month by day unless you say otherwise. `--status` is `pending`,
`delivered` or `dead`.

## `kilasflow tenant`

Every command here needs the [operator key](/operate/tenants/#the-operator-credential).
Any other key gets `scope_denied`.

```bash
kilasflow tenant list
kilasflow tenant get acme
kilasflow tenant usage acme --granularity month

# The domains workspaces serve their API at, and take one away
kilasflow tenant hosts list
kilasflow tenant hosts remove api.acme.com --yes   # exit 4: once no workspace has it

kilasflow tenant create globex --name "Globex" --yes
kilasflow tenant update acme --settings '{"limits":{"maxActiveWorkflows":50}}' --yes

# The tenant's first key, shown once
kilasflow tenant create-key acme --label "acme backend" --yes

# Its accounts
kilasflow tenant users acme
kilasflow tenant users create acme --file account.json --yes --quiet
kilasflow tenant users disable acme "$USER_ID" --yes
kilasflow tenant users enable acme "$USER_ID" --yes
kilasflow tenant users set-password acme "$USER_ID" --file password.json --yes

# Everything the tenant owns, for good
kilasflow tenant delete acme --yes
```

- `create` exits 5 for an id that is taken.
- `update` merges. A field you leave out keeps its value, and `null` removes one, so the
  server's own setting counts again. An unknown key exits 2 and changes nothing.
- `account.json` is `{email, name, password}` and `password.json` is `{password}`. There is
  no password flag, because it would end up in your shell history.
- `disable` works from the next request and keeps what the account made. `set-password`
  signs it out everywhere.
- **`delete` cannot be undone.** It removes workflows, runs, files, credentials, data tables,
  accounts and keys. If you lost the answer, repeat it until every count is zero and
  `tenantRemoved` is false.
- To list the accounts of a tenant whose id is `create`, `disable`, `enable` or
  `set-password`, write `kilasflow tenant users -- create`.

## `kilasflow embed`

```bash
kilasflow embed create-session --file embed-session.json --yes
```

This makes a session token for the [embedded editor](/guides/embedding/), to try it out. In
production your backend makes them. The file holds one of `workflowId`, `datastoreId` or
`workspace`, plus `scopes` and the exact `origin` of the page. The origin has to be in the
server's `embed.allowed_origins`. `kilasflow api create-embed-session --schema` lists every
field. The token is shown once and lasts minutes.

## `kilasflow pack validate`

Check a [node pack](/reference/node-packs/) with the loader the server uses. It needs no
server.

```bash
kilasflow pack validate ./my-pack
kilasflow pack validate ./packs/waha/pack-202502.json --json
kilasflow pack validate ./packs/telegram   # exit 1: that directory has no pack.sha256
kilasflow pack validate ./no-such-pack     # exit 2: nothing was checked
```

A directory needs `pack.json` and `pack.sha256`, which holds the manifest's SHA-256 in hex.
A pack with problems exits 1 with `invalid_pack`, and `error.detail.issues` lists all of
them with the file, the path in it and a message. What one pack alone can't settle is a
`warning`, such as a credential type that another pack may declare. A pack with only
warnings is valid and exits 0.

## `kilasflow pack install`, `uninstall` and `list`

These change the packs directory on the machine the server runs on. Run them there, with
the server's environment.

```bash
# What it adds and which hosts it may reach. Changes nothing
kilasflow pack install ./my-pack --dir ./server-packs --dry-run

kilasflow pack install ./my-pack --dir ./server-packs --yes
kilasflow pack list --dir ./server-packs
kilasflow pack install ./my-pack --dir ./server-packs --yes   # exit 5: that name is taken
kilasflow pack install ./my-pack --dir ./server-packs --replace --yes
kilasflow pack install https://example.com/pack.tgz --yes     # exit 2: a local directory only
kilasflow pack uninstall my-pack --dir ./server-packs --yes
kilasflow pack uninstall my-pack --dir ./server-packs --yes   # exit 4: nothing is installed as my-pack
```

- **Restart the API and every worker afterwards.** Each needs the same packs directory. A
  workflow whose node type is gone can no longer run.
- **A pack is somebody's code and requests, and every tenant gets it.** Read `--dry-run`
  first: `hosts` lists the addresses it names, and `anyHost: true` marks a module that picks
  its own.
- **Approve the digest.** The pack's own `pack.sha256` proves that the files belong
  together, not who made them. For a pack from somebody else, pass `--sha256` with the digest
  its author published. `selfAttested: true` in the answer means you
  passed no digest.
- Without `--dir`, the directory is `KILASFLOW_PACKS_DIR`, or `packs.dir` in the server's
  `config.yaml`. `--server-config` names that file when it is elsewhere.
- `--name` installs under another name than the directory's.
- An install that would stop the server from starting exits 1 with `invalid_pack` and
  changes nothing. That includes a node type the server already has.
- The install copies `pack.json`, the module it names, and `README`, `CHANGELOG`, `LICENSE`,
  `COPYING` and `NOTICE` files. `skipped` lists the rest. It refuses symbolic links, a
  manifest over 8 MiB, a module over 64 MiB and a document over 1 MiB.
- `pack list` says in `loads` whether the server would start with the directory as it is, in
  `problem` why not, and in `ignored` what it passes over. If an install was cut off,
  `warnings` names it. The next install or uninstall puts the old pack back.

## `kilasflow skills`

Skills teach a coding agent how to use KilasFlow. They are inside the binary, so these
commands need no server.

```bash
kilasflow skills list
kilasflow skills show kilasflow-triggers
kilasflow skills show kilasflow-triggers --reference WEBHOOK_DELIVERY.md

# Into .agents/skills of this project, or for all your projects
kilasflow skills install
kilasflow skills install --target claude --scope user

# Is the installed copy the one in this binary?
kilasflow skills check

# json for the index, tar for everything
kilasflow skills export --format tar --out kilasflow-skills.tar
```

| `--target` | Directory |
| --- | --- |
| `agents` (default) | `.agents/skills` |
| `claude` | `.claude/skills` |
| `codex` | `.agents/skills`, the directory [Codex documents](https://developers.openai.com/codex/skills) |
| `dir:<path>` | The one you name. |

- `--scope project`, the default, starts at the root of the git checkout, or at the working
  directory outside one. `--scope user` starts at your home directory.
- Install again after each upgrade. If you edited an installed file, the install stops with
  `install_conflict` and keeps your edit. `--force` overwrites it, and `--dry-run` only
  shows where the files would go.
- `v0.1.0` installed `--target codex` into `.codex/skills`. Codex still reads that directory, so
  `check --target codex` looks there when `.agents/skills` has no copy. To move, install again
  and delete the old copy, or Codex lists each skill twice.
- `check` exits 1 with `skills_drift` and lists each difference in `error.detail.issues`. It
  repairs nothing, and it ignores skills that are not KilasFlow's.

## `kilasflow mcp serve`

Give the commands on this page to an MCP client as tools. [Build with a coding
agent](/guides/build-with-a-coding-agent/#4-connect-the-mcp-server) has the client's side.

```bash
kilasflow mcp serve   # over stdin and stdout, for a client that starts it
kilasflow mcp serve --tools agent   # only the tools an agent needs to build and watch workflows
```

- Each command is a tool with underscores in its name, such as `workflow_get` or
  `datastore_columns_rename`. Its flags and arguments are the tool's properties.
- A tool answers with the command's JSON envelope as text. `isError` marks a failure, and
  `error.code` says which.
- A guarded tool takes `confirm: true` where the command takes `--yes`. So do
  `auth_logout`, `skills_install`, and `api` for a guarded operation.
- A tool that reads a `file` also takes `document`: the JSON itself. `file` is a path on the
  machine `mcp serve` runs on, and `-` is refused.
- **What passes through a tool is in the client's transcript**: a secret you send as
  `document`, and a key that a tool makes. Use a shell for those when that matters.
- The server address and key are read once, when `mcp serve` starts. No tool takes them.
  `--timeout` is the limit for one call.
- `serve`, `mcp serve`, `auth login`, `pack install` and `pack uninstall` are not tools. A
  person runs them.
- **`--tools agent`** offers about 30 tools instead of all of them, for an agent that hands work
  over rather than runs the server. Their lists and texts from a run are cut short, and
  `meta.open` is the page of the editor that shows the workflow or the run.
- [The server's own `/mcp`](/guides/connect-an-ai-agent/) offers the same set, and with
  `?tools=all` every command that a key with scopes may run.
- It speaks protocol versions `2025-11-25`, `2025-06-18`, `2025-03-26` and `2024-11-05`, with
  tools only: no resources, prompts or sampling.
- `readOnlyHint` marks a tool that only reads, and `destructiveHint` one that destroys,
  publishes or overwrites. `api` always has the second.

### Over HTTP: `--http`

For a client that cannot start a process, such as one on another machine or an [MCP Client
Tool in a workflow](/guides/build-with-a-coding-agent/#use-the-same-tools-from-a-workflow):

```bash
export KILASFLOW_MCP_TOKEN="$(openssl rand -hex 32)"
kilasflow mcp serve --http 8765   # http://127.0.0.1:8765/mcp, until you stop it
```

- **Whoever holds this token acts with the server's API key.** Every request needs
  `Authorization: Bearer <token>`, or it gets `401`. The token has at least 32 characters
  and no spaces. `--http-token-file` reads it from a file.
- It listens on this machine only. For another address, also pass `--http-allow-remote`, and
  put a proxy with TLS in front, because this is plain HTTP. A web page that is not on this
  machine gets `403`.
- The one route is `POST /mcp` with JSON. There is no event stream and no session. Calls are
  answered one at a time, and `--timeout` has to be above zero.
- **Tools cannot name files on the server's machine.** Send `document`, or the JSON itself,
  and leave `out` away to get the content back. `pack_validate`, `pack_list`,
  `skills_install`, `skills_check` and `auth_logout` are not there.
- `--http-allow-paths <dir>` lets tools read and write inside one directory, and adds
  `pack_validate`, `skills_install` and `skills_check`. Choose a directory that holds only
  what these clients may read and change. The CLI refuses one that holds its configuration or
  a token file.
- The outbound guard of a KilasFlow server refuses its own machine. Allow this one address
  with `allowed_private_endpoints: ["127.0.0.1:8765"]` under `outbound`.

## Any operation: `kilasflow api`

Call an operation of the [HTTP API](/reference/api/) by its id, also one that has no
command.

```bash
# The ids this server has, and what one takes
kilasflow api --list
kilasflow api create-workflow --schema

# --path fills the address. --query and --header add to the request
kilasflow api get-workflow --path id="$WORKFLOW_ID"
kilasflow api run-workflow --path id="$WORKFLOW_ID" --body '{"input":{"n":1}}'

# --out writes the answer's bytes to a file, or to stdout with -
kilasflow api export-datastore-rows --path id="$DATASTORE_ID" --out rows.csv

kilasflow api not-an-operation   # exit 2: this server has no such operation
```

- `--path`, `--query` and `--header` take `name=value` and repeat. A path value that is
  missing or empty exits 2 before anything is sent.
- `--body-file` sends a file as it is, also one that is not JSON.
- An answer that is not JSON is in `data.raw` as base64, with `data.contentType`.
- A [guarded](#guardrails) operation still needs `--yes` and a tenant-wide key.

## Server commands

The same binary runs the server:

```bash
kilasflow                      # serves: API, worker, scheduler
kilasflow serve                # the same
kilasflow -config config.yaml  # with a named configuration file

# Is it up, and can it serve? `kilasflow ready` exits 6 while it cannot
kilasflow health
kilasflow version

# Is there a newer version? As far as the server knows, which asks nobody by itself
kilasflow updates
```

`kilasflow updates check` has the server [ask GitHub](/operate/upgrades/#knowing-about-a-new-version)
for a newer version and for published security faults of its own.

These flags do one thing to the server's data and exit. They read the server's configuration, and all
but `-restore` work while it runs:

```bash
kilasflow -create-owner you@example.com     # the owner account, for a server without a browser
kilasflow -reset-password you@example.com   # a new password, and signs the account out everywhere
kilasflow -reseal-credentials               # after a key rotation
kilasflow -backup kilasflow.tar.gz          # everything the server keeps, in one file
kilasflow -check-backup kilasflow.tar.gz    # is it whole, and does this key open it
kilasflow -restore kilasflow.tar.gz         # put it back, with the server stopped; add -replace over data
```

The first two ask for the password, or read it from the first line of standard input. In a
container, write `docker compose exec kilasflow /app/kilasflow` in place of `kilasflow`.

`kilasflow agent-runner` is a server for [coding agents on another
machine](/guides/coding-agent/).

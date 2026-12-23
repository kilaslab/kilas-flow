---
title: Agent CLI
description: The `kilasflow <verb>` surface for agents and scripts — the command tree, the JSON envelope, exit codes, and how a token is resolved without ever being printed.
sidebar:
  order: 5
---

KilasFlow is driven from three places: the editor, the HTTP API, and this
command line. The CLI adds no capability the API does not already have — it is
a client of `/api/v1`, one verb per operation — but it makes the API usable
from a shell and, more to the point, from an agent that has to decide what to do
next from an exit code and one JSON document.

Two rules keep it honest:

- **One verb per operation, no aliases.** Every verb maps to exactly one
  operation id, and that mapping is recorded in the command's own metadata.
  `run` is the only way to start a run; `workflow run` does not exist. There is
  one documented exception, and it runs the other way: `node list` and `node
  describe` are two views of one operation (`list-node-types`), because there is
  no operation that returns a single node and reading the whole catalogue (one
  entry per node type and version) to
  answer "what does httpRequest take?" is the wrong shape for an agent's context.
  The verbs that are local rather than remote — `version`, `help`, `context`,
  `api <operation-id>`, `auth login`, `auth logout`, the four `pack` verbs, the five
  `skills` verbs and `mcp serve` — either need no server or reach several
  operations, and each says so in its own section below.
- **`kflow` is not an alias.** The stale `bin/kflow` binary was a build of the
  server under an older name. It was deleted rather than kept as a second
  entry point, so there is one name to document and one to remember.

The examples on this page run as written. The ids a server issues are shell
variables — `$WORKFLOW_ID`, `$VERSION_ID`, `$EXECUTION_ID`, `$CREDENTIAL_ID`,
`$IN_USE_CREDENTIAL_ID` (a credential a workflow attaches), `$BINARY_ID` (a file
an execution's item carries), `$DATASTORE_ID`, `$ROW_ID`, `$IMPORT_ID`,
`$VARIABLE_ID`, `$SCHEDULE_ID`, `$USER_ID` (an account of the tenant `acme`),
`$KEY_ID`, `$ENDPOINT_KEY_ID` and `$CURSOR` — which you fill from the command that made them (`--quiet` prints
just the id); `$TOKEN` is an API token you hold. A trailing
`# exit N` says the example ends with that exit code, and every example without
one exits 0. `make smoke-cli-examples` runs each of them against a booted
server in CI, so an example that stops being true fails the build.

## Coexistence with the server binary

The binary keeps its original meaning: **`kilasflow` with no subcommand serves**.
The container entrypoint and every Compose file depend on that, so it cannot
change.

```bash
kilasflow                      # serves: API, worker, scheduler
kilasflow serve                # the same thing, spelled out, for scripts
kilasflow -config config.yaml  # serves with a named configuration file
kilasflow version              # a CLI verb
```

Three flags make the server binary do one thing on its database and exit. They read
the server's configuration, and work while it runs:

```bash
kilasflow -create-owner you@example.com     # create the owner account, for a server without a browser
kilasflow -reset-password you@example.com   # give an account a new password and end its sessions
kilasflow -reseal-credentials               # after a key rotation
```

The first two ask for the password without showing it, or read it from the first
line of standard input when that is not a terminal. In a container, put
`docker compose exec kilasflow /app/kilasflow` in place of `kilasflow`.

`kilasflow agent-runner` is a server too, not a CLI verb: it runs coding agents
for a KilasFlow server elsewhere, as the [guide](/guides/coding-agent/) says.

The dispatcher only claims an invocation whose first word is a verb. An
invocation that starts with a flag (`-config`, `-version`, `-role`, `-h`) or
that names no verb belongs to the server, and a CLI verb never parses the
server's flags.

## Command tree

Every row below exists in the binary, and the state column says so. A row
marked *guarded* refuses to run without `--yes` **and** refuses a scoped agent
token outright — see [Guardrails](#guardrails).

| Verb | Operation id | State |
| --- | --- | --- |
| `kilasflow version` | — (local; probes `get-health`) | available |
| `kilasflow health` | `get-health` | available |
| `kilasflow ready` | `get-ready` | available |
| `kilasflow help` | — (local; generated from the verb registry) | available |
| `kilasflow <noun>`, `kilasflow <noun> --help` | — (local; the noun's own verbs, e.g. `kilasflow workflow`) | available |
| `kilasflow serve` | — (the server) | available |
| `kilasflow api <operation-id>` | any id from `/api/openapi.json` | available |
| `kilasflow context` | — (local briefing over read operations) | available |
| `kilasflow auth login` \| `logout` | — (local credential storage) | available |
| `kilasflow auth whoami` | `get-me` | available |
| `kilasflow workflow list` | `list-workflows` | available |
| `kilasflow workflow get` | `get-workflow` | available |
| `kilasflow workflow create` | `create-workflow` | available |
| `kilasflow workflow update` | `update-workflow` | available |
| `kilasflow workflow import` | `import-workflow` | available, *guarded* |
| `kilasflow workflow validate` | `validate-workflow-document` | available |
| `kilasflow workflow duplicate` | `duplicate-workflow` | available |
| `kilasflow workflow versions` | `list-workflow-versions` | available |
| `kilasflow workflow get-version` | `get-workflow-version` | available |
| `kilasflow workflow restore` | `restore-workflow-version` | available |
| `kilasflow workflow publish` | `publish-workflow-version` | available, *guarded* |
| `kilasflow workflow publish-events` | `list-workflow-publish-events` | available |
| `kilasflow workflow webhooks` | `list-workflow-webhooks` | available |
| `kilasflow workflow export` | `export-workflow` | available |
| `kilasflow workflow diagnostics` | `workflow-diagnostics` | available |
| `kilasflow workflow activate` | `activate-workflow` | available, *guarded* |
| `kilasflow workflow deactivate` | `deactivate-workflow` | available, *guarded* |
| `kilasflow workflow delete` | `delete-workflow` | available, *guarded* |
| `kilasflow workflow run-draft` | `run-workflow-draft` | available |
| `kilasflow workflow convert` | `convert-workflow-fragment` | available |
| `kilasflow workflow contract` | `get-workflow-contract` | available |
| `kilasflow workflow set-metadata` | `set-workflow-metadata` | available |
| `kilasflow run` | `run-workflow` | available |
| `kilasflow exec list` | `list-executions` | available |
| `kilasflow exec get` | `get-execution` | available |
| `kilasflow exec trace` | `stream-execution-events` | available |
| `kilasflow exec tail` | `stream-execution-events` | available |
| `kilasflow exec cancel` | `cancel-execution` | available |
| `kilasflow exec retry` | `retry-execution` | available |
| `kilasflow exec delete` | `delete-execution` | available, *guarded* |
| `kilasflow exec document` | `get-execution-document` | available |
| `kilasflow exec binary` | `get-execution-binary` | available |
| `kilasflow exec chat-reply` | `reply-to-execution-chat` | available |
| `kilasflow event publish` | `publish-event` | available |
| `kilasflow event subscriptions` | `list-event-subscriptions` | available |
| `kilasflow tool list` | `list-tools` | available |
| `kilasflow tool call` | `call-tool` | available |
| `kilasflow debug eval` | `eval-expression` | available |
| `kilasflow node list` | `list-node-types` | available |
| `kilasflow node describe` | `list-node-types` (the catalogue, reduced to one entry) | available |
| `kilasflow node options` | `load-node-property-options` | available |
| `kilasflow node schema` | `load-node-property-schema` | available |
| `kilasflow node icon` | `get-node-icon` | available |
| `kilasflow node grammar` | `get-expression-grammar` | available |
| `kilasflow credential list` | `list-credentials` | available |
| `kilasflow credential get` | `get-credential` | available |
| `kilasflow credential test` | `test-credential` | available |
| `kilasflow credential create` | `create-credential` | available, *guarded* |
| `kilasflow credential update` | `update-credential` | available, *guarded* |
| `kilasflow credential delete` | `delete-credential` | available, *guarded* |
| `kilasflow credential types` | `list-credential-types` | available |
| `kilasflow credential test-payload` | `test-credential-payload` | available |
| `kilasflow datastore list` | `list-datastores` | available |
| `kilasflow datastore get` | `get-datastore` | available |
| `kilasflow datastore rows` | `list-datastore-rows` | available |
| `kilasflow datastore rows get` | `get-datastore-row` | available |
| `kilasflow datastore rows count` | `count-datastore-rows` | available |
| `kilasflow datastore rows insert` | `insert-datastore-row` | available |
| `kilasflow datastore rows update` | `update-datastore-rows` | available |
| `kilasflow datastore rows upsert` | `upsert-datastore-row` | available |
| `kilasflow datastore rows increment` | `increment-datastore-rows` | available |
| `kilasflow datastore rows delete` | `delete-datastore-rows` | available, *guarded* (`--yes` only) |
| `kilasflow datastore rows import` | `import-datastore-rows` | available |
| `kilasflow datastore rows import-status` | `get-datastore-import` | available |
| `kilasflow datastore export` | `export-datastore-rows` | available |
| `kilasflow datastore create` | `create-datastore` | available, *guarded* |
| `kilasflow datastore rename` | `rename-datastore` | available, *guarded* |
| `kilasflow datastore delete` | `delete-datastore` | available, *guarded* |
| `kilasflow datastore clear` | `clear-datastore` | available, *guarded* |
| `kilasflow datastore columns add` | `add-datastore-column` | available, *guarded* |
| `kilasflow datastore columns rename` | `rename-datastore-column` | available, *guarded* |
| `kilasflow datastore columns drop` | `delete-datastore-column` | available, *guarded* |
| `kilasflow datastore columns unique` | `set-datastore-column-unique` | available, *guarded* |
| `kilasflow datastore endpoint-workflow` | `get-datastore-endpoint-workflow` | available |
| `kilasflow datastore files upload` | `upload-datastore-file` | available |
| `kilasflow datastore files download` | `download-datastore-file` | available |
| `kilasflow datastore files clear` | `clear-datastore-file` | available, *guarded* (`--yes` only) |
| `kilasflow variable list` | `list-variables` | available |
| `kilasflow variable create` | `create-variable` | available, *guarded* (`--yes` only) |
| `kilasflow variable update` | `update-variable` | available, *guarded* (`--yes` only) |
| `kilasflow variable delete` | `delete-variable` | available, *guarded* (`--yes` only) |
| `kilasflow schedule list` | `list-schedules` | available |
| `kilasflow schedule preview` | `preview-schedule` | available |
| `kilasflow schedule timezones` | `list-schedule-timezones` | available |
| `kilasflow schedule create` | `create-schedule` | available, *guarded* (`--yes` only) |
| `kilasflow schedule update` | `update-schedule` | available, *guarded* (`--yes` only) |
| `kilasflow schedule delete` | `delete-schedule` | available, *guarded* (`--yes` only) |
| `kilasflow tenant list` | `list-tenants` | available |
| `kilasflow tenant get` | `get-tenant` | available |
| `kilasflow tenant users` | `list-tenant-users` | available |
| `kilasflow tenant delete` | `delete-tenant` | available, *guarded* (operator credential) |
| `kilasflow tenant create` | `create-tenant` | available, *guarded* (operator credential) |
| `kilasflow tenant update` | `update-tenant` | available, *guarded* (operator credential) |
| `kilasflow tenant usage` | `get-tenant-usage` | available (operator credential) |
| `kilasflow tenant create-key` | `create-tenant-api-key` | available, *guarded* (operator credential) |
| `kilasflow tenant users create` | `create-tenant-user` | available, *guarded* (operator credential) |
| `kilasflow tenant users disable` | `disable-tenant-user` | available, *guarded* (operator credential) |
| `kilasflow tenant users enable` | `enable-tenant-user` | available, *guarded* (operator credential) |
| `kilasflow tenant users set-password` | `set-tenant-user-password` | available, *guarded* (operator credential) |
| `kilasflow api-key list` | `list-api-keys` | available |
| `kilasflow api-key create` | `create-api-key` | available, *guarded* |
| `kilasflow api-key revoke` | `revoke-api-key` | available, *guarded* |
| `kilasflow endpoint list` | `list-endpoints` | available |
| `kilasflow endpoint openapi` | `get-endpoints-openapi` | available |
| `kilasflow endpoint requests` | `list-endpoint-requests` | available |
| `kilasflow endpoint stats` | `get-endpoint-stats` | available |
| `kilasflow endpoint keys list` | `list-endpoint-keys` | available |
| `kilasflow endpoint keys create` | `create-endpoint-key` | available, *guarded* |
| `kilasflow endpoint keys delete` | `delete-endpoint-key` | available, *guarded* |
| `kilasflow overview` | `get-overview` | available |
| `kilasflow usage` | `get-usage` | available |
| `kilasflow notification deliveries` | `list-notification-deliveries` | available |
| `kilasflow embed create-session` | `create-embed-session` | available, *guarded* |
| `kilasflow pack validate` | — (local; runs the pack loader) | available |
| `kilasflow pack install` | — (local; the packs directory of the server on this machine) | available, *guarded* (`--yes` only) |
| `kilasflow pack uninstall` | — (local; the same directory) | available, *guarded* (`--yes` only) |
| `kilasflow pack list` | — (local; the same directory) | available |
| `kilasflow skills list` \| `show` \| `install` \| `check` \| `export` | — (local; the bundle embedded in the binary) | available |
| `kilasflow mcp serve` | — (local; publishes the command tree as MCP tools on stdin/stdout) | available |

An operation without a verb is one somebody decided about. A test walks the
OpenAPI document this build serves and fails for an operation that has neither a
verb nor a reason, and the reasons are these:

- `login` and `logout` sign a browser in and out with a cookie. The CLI
  authenticates with a key: see [`kilasflow auth`](#kilasflow-auth).
- `create-stream-ticket` mints what a browser's `EventSource` spends because it
  cannot send a header. `exec trace` and `exec tail` stream with the caller's own
  credential.
- `start-credential-oauth` answers an address and a cookie, and the provider's
  answer is accepted only from a browser that holds the cookie, so an address
  obtained here would fail for whoever opened it. A person presses Connect in
  the editor.

Installing a node pack has no operation on purpose: it is a command for the
operator of the server's machine, [`kilasflow pack
install`](#kilasflow-pack-install-uninstall-and-list).

## The escape hatch: `kilasflow api <operation-id>`

Every operation a running server serves is reachable by its operation id, so
there are no dead ends: an operation nobody has written a verb for is callable
today, and the CLI can be complete on day one.

```bash
kilasflow api --list                            # every id this server serves
kilasflow api create-workflow --schema          # its parameters and body schema; calls nothing
kilasflow api get-workflow --path id="$WORKFLOW_ID"
kilasflow api run-workflow --path id="$WORKFLOW_ID" --body '{"input":{"n":1}}'
kilasflow api export-datastore-rows --path id="$DATASTORE_ID" --out rows.csv
kilasflow api not-an-operation                  # exit 2: refused before anything is called
```

- `--list` prints the operation ids **the running server serves**, read from its
  `/api/openapi.json` at call time, sorted. Nothing is compiled in: a table
  baked into the binary would describe a server the CLI is not talking to.
  `--quiet` prints one id per line for a shell pipeline.
- `--path name=value` fills the `{name}` placeholders of the operation's served
  path (repeatable, value URL-escaped). A placeholder with no value — including
  one whose value is empty or only whitespace, which is what an unset shell
  variable produces — is exit 2 before the operation's request is sent, naming
  every `--path` it needs and writing nothing to `--out`. The one request such a
  call does make is the `/api/openapi.json` read that resolves the operation, so
  with the server unreachable there is nothing to resolve against and the call
  fails as `network_error` instead of reaching the refusal. It has to be refused
  here: the substituted path is a real-looking route the server answers with a
  `404`, which reads as a resource that does not exist rather than as a request
  that should never have been sent. A `--path` the operation does not use is
  ignored.
- `--query name=value` and `--header name=value` add query parameters and
  request headers.
- `--body` takes JSON, `@<file>`, or `-` for stdin; `--body-file <path>` reads a
  file. An inline body must be valid JSON; a file or stdin may be anything,
  because operations such as the CSV import take bytes that are not JSON.
- A JSON response is printed unmodified under `data`. A response that is not
  JSON (CSV, an event stream) is carried as `data.raw` (base64) plus
  `data.contentType`. `--out <path>` writes the bytes to a file and reports the
  path in the envelope; `--out -` writes them to stdout raw.
- `meta.operation` is the resolved operation id, so an `api` call traces back to
  the API operation in a log line exactly like a named verb.
- `--quiet` prints the response's `id` field — the identifier a caller would
  pipe into the next command. A response without one (a listing, a 204) prints
  nothing rather than a guess.
- **An unknown operation id is refused with exit 2 before the operation is
  called.** It has to be: an unknown `/api/v1` path answers a `404`
  `application/problem+json`, the same status a missing resource gets, so a
  status code cannot tell a wrong path from a right one. The only request such a
  refusal makes is the `/api/openapi.json` read that makes the refusal possible.
- **A guarded operation is guarded by id, not only by name.** If the operation
  id names one of the operations a guarded verb wraps (`activate-workflow`,
  `deactivate-workflow`, `delete-workflow`, `publish-workflow-version`,
  `delete-execution`, `create/update/delete-schedule`, `delete-datastore-rows`,
  `create/update/delete-credential`,
  `create/rename/delete/clear-datastore`, the column operations,
  `set-datastore-column-unique`, `clear-datastore-file`,
  `create/update/delete-variable`, every `tenant` write, and the verbs that mint
  or revoke a key or an embed session), `api` asks for the same `--yes` and the same tenant-wide
  key that verb would, before `/api/openapi.json` is even read: without
  `--yes` the call is refused with exit 3 (`confirmation_required`) and sends
  nothing at all, and `--yes` on a scoped agent token is still refused with
  `scope_denied`. The escape hatch is a **naming** bypass, never a consent or
  an authority bypass: it sends the configured credential, adds and removes no
  scope, and carries a `403` through as exit 3 (`scope_denied`) exactly like a
  named verb.

## `kilasflow context`

The first command of an agent session: one read-only document describing the
CLI, the server, the caller, and what exists.

```bash
$ kilasflow context --json
```

`data` holds eight sections:

| Section | Holds |
| --- | --- |
| `cli` | the binary's `version` |
| `server` | `url`, `ready`, the `get-health` body, and `authEnabled` lifted from it (`null` when the server does not say) |
| `identity` | `tenantId`, `kind`, `label`, `keyId`, `userId`, and for a scoped key its `scopes` and bound `workflowId`; `authDisabled: true` and nothing else when the instance asks nobody to sign in |
| `workflows` | `count`, `items` (`id`, `name`, `active`), `truncated`, `approximate` |
| `datastores` | `count`, `items` (`id`, `name`), `truncated`, `approximate` |
| `credentials` | `count`, `items` (`id`, `name`, `type`), `truncated`, `approximate` |
| `nodeTypes` | `count` |
| `skills` | `bundleVersion`, `installed`, `drift`, `installations` (`target`, `scope`, `path`, `ok`, `differences`) |

The three listings are capped at 20 items and set `truncated` when the server
says there is another page (`X-Next-Cursor`), so a briefing never turns into a
download. `count` is how many items the section lists: the API reports no
total, so `approximate: true` marks a `count` that is a lower bound, and
`approximate: false` one that is the total. `credentials` names what a node can
be wired to and never carries a value. `nodeTypes` reports the catalogue size
only.

`skills` says whether the bundle inside this binary is installed where a
harness reads it. It looks in the three harness directories (`.claude/skills`,
`.codex/skills`, `.agents/skills`) under the checkout and under the home
directory, and lists each one that holds the bundle with the verdict
`skills check` gives it. `installed: false` means no harness directory holds
it (`kilasflow skills install`); `drift: true` means an installed copy differs
from this binary's (`kilasflow skills check --target <target> --scope <scope>`
names each difference). A directory that holds only other tools' skills is not
an installation.

On a terminal the briefing prints the same sections as lines, then the
workflows, datastores and credentials it listed by name.

Each section fails **independently**: a section the caller may not read, or one
that is not configured, is recorded under its own `error.code` and the command
still exits 0. "There are no workflows" and "listing workflows was refused" are
different facts, and an agent that cannot tell them apart plans the wrong next
step. An auth-disabled instance genuinely has no identity, so `get-me`'s `401`
is not a failure of the briefing: when `server.authEnabled` is `false` the
section reads `{"authDisabled": true}`, because no login would change it, and
when the server did not say, the `401` is recorded in `identity.error`.
Readiness is the one
exception: when `get-ready` fails, the command fails with that status's exit
code, because a briefing about an instance that cannot serve would only hide the
reason.

## `kilasflow auth`

The credential verbs. `login` and `logout` are local: they validate a token
against `get-me` and write the caller's own configuration file. They carry no
operation id because the API's `login` and `logout` operations mint and clear a
*browser cookie*, which is not what this stores.

```bash
printf '%s' "$TOKEN" | kilasflow auth login --token -   # validate, then store at 0600
kilasflow auth whoami --json                            # the identity it resolves to
kilasflow auth logout                                   # remove the token, keep the URL
```

- `auth login` takes the token from stdin (`--token -`), from `--token-file`, or
  from `KILASFLOW_TOKEN`. **`--token <value>` is refused** (exit 2): a credential
  on a command line lands in shell history and in the process listing, which is
  the whole reason this verb exists.
- The token is validated against `get-me` **before** it is written. An invalid
  token is never stored, so the next command fails where the mistake is rather
  than somewhere else.
- `auth login` prints where the credential went and as whom it acts
  (`url`, `tenantId`, `kind`, `configPath`) — never the token itself.
- `auth logout` removes the `token` key and keeps `url`. With no configuration
  file it is a no-op that still exits 0.
- `auth whoami` prints `tenantId`, `kind`, `label`, `keyId`, `userId`. The
  credential has no field in that projection and never will.

## `kilasflow workflow`

The read surface, the verbs that save a document, and the guarded lifecycle verbs. Each verb
addresses the stable path documented in the [API contract](/reference/api/)
rather than resolving it from `/api/openapi.json` at call time: `workflow get`
should be one request.

```bash
kilasflow workflow list --limit 20 --json
kilasflow workflow list --tag billing --json             # only workflows carrying the tag
kilasflow workflow list --name orders --json             # name contains "orders" (case is ignored)
kilasflow workflow list --active false --quiet           # one inactive id per line
kilasflow workflow get "$WORKFLOW_ID"
kilasflow workflow create --file workflow.json --quiet   # the new id
kilasflow workflow get "$WORKFLOW_ID" --json > edited.json
kilasflow workflow update "$WORKFLOW_ID" --file edited.json            # what get printed, with your edit in it
kilasflow workflow update "$WORKFLOW_ID" --file edited.json            # exit 5: edited.json is a revision behind now
kilasflow workflow update "$WORKFLOW_ID" --file workflow.json --quiet  # the new revision's id
kilasflow workflow update "$WORKFLOW_ID" --file workflow.json --base-version "$VERSION_ID"   # exit 5: a newer revision exists
kilasflow workflow import --file n8n.json --yes --quiet  # the imported workflow's id
kilasflow workflow import --dir exports/ --yes           # every .json in the directory
kilasflow workflow validate --file patch.json            # exit 0, then read data.valid
kilasflow workflow validate --file - --quiet < patch.json  # true / false
kilasflow workflow duplicate "$WORKFLOW_ID" --name "Orders (copy)" --quiet  # the copy's id
kilasflow workflow versions "$WORKFLOW_ID" --limit 20 --cursor "$CURSOR"
kilasflow workflow get-version "$WORKFLOW_ID" "$VERSION_ID"
kilasflow workflow restore "$WORKFLOW_ID" "$VERSION_ID" --reason "bad mapping"   # appends, never rewinds
kilasflow workflow publish "$WORKFLOW_ID" "$VERSION_ID" --reason "roll back" --yes
kilasflow workflow publish-events "$WORKFLOW_ID"
kilasflow workflow webhooks "$WORKFLOW_ID"               # the public address of each webhook trigger
kilasflow workflow export "$WORKFLOW_ID" --format n8n
kilasflow workflow export "$WORKFLOW_ID" --out n8n.json  # the bare n8n document
kilasflow workflow export --all --out-dir backup/        # one bare document per workflow
kilasflow workflow diagnostics "$WORKFLOW_ID" --version-id "$VERSION_ID"
kilasflow workflow activate "$WORKFLOW_ID" --yes      # publishes the endpoint
kilasflow workflow activate --all --yes               # every inactive workflow
kilasflow workflow deactivate "$WORKFLOW_ID" --yes
kilasflow workflow deactivate --all --yes             # every active workflow
kilasflow workflow delete "$WORKFLOW_ID" --yes
kilasflow workflow get "$WORKFLOW_ID"                 # exit 4: it is gone
```

- A listing's payload is `{items, count, nextCursor}`. The API is not uniform —
  workflows answer with a bare array and a cursor in `X-Next-Cursor`, revisions
  with an object carrying both — and normalising that here is what lets one
  agent loop page every listing the same way.
- `--name` and `--active` filter the workflow listing here rather than by the
  server: `--name orders` keeps the workflows whose name contains `orders`
  (case is ignored) and `--active true|false` keeps one state, paging through
  as many pages as the filters need. `--limit` caps the matches, not the
  pages. An `--active` value other than `true` or `false` is exit 2.
- Every workflow summary carries `tags`, an array that is empty when the
  workflow has none, and `workflow list --tag <name>` keeps only the workflows
  whose latest revision carries that tag (case is ignored). The tags live in the
  workflow document's `tags` field, so a save that rewrites the document must
  send back the tags it read: a save without `tags` clears them.
- `workflow create --file <path>|-` sends the document. A document
  that is not valid JSON is refused with exit 2 before a request is made.
- **`create`, `update` and `validate` read a document in any shape this CLI
  prints one**: on its own, as the revision `workflow get-version` prints, as
  the workflow `workflow get` prints (the document is under
  `latestVersion.document`), or as the whole `--json` envelope around either.
  The wrapping and the server-owned `id` are dropped, and everything else is
  sent as it was read. The name that is saved is the document's; when the
  outer `name` around it differs, the command says so in a warning.
- `workflow update <id> --file <path>|-` appends the document as the workflow's
  new revision. It is not guarded: the older revisions stay, and an active
  workflow keeps running the revision it was activated at until `activate` or
  `publish` moves it. The file has to hold the whole document, because what it
  leaves out is not in the new revision.
- **An edit of something older is refused, not merged.** When the file says which
  revision it was read at — what `workflow get` and `get-version` print does —
  that revision is sent as `If-Match`, and a workflow saved in the meantime
  answers `409` (exit 5): read it again and re-apply. `--base-version <id>` names
  the revision for a document given on its own, and overrides the file's; without
  either the save is unconditional. `--quiet` prints the new revision's id, which
  is what `run --revision`, `workflow publish` and the next `--base-version`
  take.
- `workflow restore <id> <revisionId>` appends a new revision carrying an older
  one's document, and changes nothing about what an active workflow runs.
  `workflow publish <id> <revisionId>` makes one revision, not only the newest,
  the version production traffic runs — which is how a bad activation is rolled
  back — and activates a workflow that was not active. `--reason` is recorded in
  the publish audit trail by both.
- `workflow webhooks` lists `{nodeId, method, path, url}` for each webhook
  trigger, and `--quiet` prints one address per line. The server mints an address
  the first time it is asked for and answers the same one from then on, so it can
  be given to a sender early; it answers `404` until the workflow is active.
- `workflow import --file <path>|-` sends the n8n export **under the envelope
  the import operation reads** — `{format: "n8n", workflow: …}` — so the file
  n8n wrote needs no editing by hand. `--dir <directory>` imports every `.json`
  in the directory in name order; the first file the server refuses stops the
  run with the file's name in the message, and its exit code is the server's
  own. One file answers with the import's own response — the saved workflow,
  the `unsupported` report, the webhook addresses — and `--quiet` prints the
  new id; a directory answers with `{imported: [{file, id, name, unsupported,
  webhooks}], count}` and `--quiet` prints one id per line. It is guarded,
  unlike `create` and `duplicate`, because it saves a document written outside
  this server.
- `workflow export <id> --out <path>` writes the **bare n8n document** — the
  file n8n's own "Import from File" reads, not this server's export envelope —
  and the lossy report travels in the CLI's envelope. `--out -` streams the
  document to stdout and the report to stderr, so the bytes being piped stay
  pure n8n. `workflow export --all --out-dir <dir>` writes one bare document
  per workflow, named by workflow id, following the listing's pages; files are
  named by id because names repeat and ids do not.
- **`activate` and `deactivate` take `--all`**: one POST per workflow whose
  state would change — activate walks the inactive half of the listing,
  deactivate the active one — under the same `--yes` and the same
  tenant-wide-key rule the single form needs. `data` is
  `{action, changed: [<id>…], count}` and `--quiet` prints one changed id per
  line. A bulk run stops at the first refusal and names the workflow.
- `workflow validate --file <path>|-` sends the same draft document and saves
  nothing. `data` is `{valid, diagnostics}` where each diagnostic is the import
  path's own resource — `{severity, nodeId?, nodeName?, field?, type?,
  typeVersion?, reason}`, with `severity: "blocking"` and the explanation under
  `reason` — carried unchanged, so a client renders the dry run's findings the
  way it renders an import report. **A document that does not validate is an
  answer, not a failure**: the operation is `200` with `valid:false`, so the
  verb exits 0 and `--quiet` prints the verdict (`true`/`false`), which is what
  a pipeline branches on. The exit codes reserved for authority and for absence
  still apply — a `403` exits 3, a `404` exits 4. Beyond the compiler's checks,
  every expression is read without running it: one that does not parse, or
  that names a node the workflow does not have (`$('Nope')`), is a blocking
  diagnostic whose `field` is a JSON pointer into the node's parameters and
  whose reason names the node and the parameter by its label —
  `node "Set": parameter "Fields to Set → x": no node named "Nope" in this workflow`.
- `workflow duplicate <id>` copies a workflow. `--name <name>` names the copy;
  without it the server derives one and the request carries no body. The answer
  is the copy's own resource (`201`), and `--quiet` prints the copy's id, taken
  from the `Location` header the API set. It is not guarded: a copy publishes
  nothing and destroys nothing.
- `--quiet` on a listing prints one id per line; on `workflow create` it prints
  the id the API named in its `Location` header; on `workflow import` the
  imported id — one per file for `--dir`; on `workflow validate` the
  verdict; on `workflow duplicate` the copy's id; on `workflow export --out`
  the path it wrote — one per workflow for `--all`; on `activate`,
  `deactivate` and `delete` the workflow id — one per changed workflow for
  `--all`.
- `workflow diagnostics` wraps an operation the contract page does not list
  (`GET /workflows/{id}/diagnostics`); the generated reference does.
- **`activate`, `deactivate`, `publish`, `delete` and `import` are guarded.** Activating compiles the
  latest revision and pins it as active, which is what publishes a public
  endpoint; deactivating takes it offline; deleting destroys the workflow. Each
  needs `--yes`, and each refuses a scoped agent token outright — see
  [Guardrails](#guardrails). `delete` answers 204, so its `data` is
  `{id, status}` rather than a resource.

### Around the document

```bash
kilasflow workflow run-draft "$WORKFLOW_ID" --file patch.json --wait   # runs it; saves nothing
kilasflow workflow run-draft "$WORKFLOW_ID" --file patch.json --destination-node set --destination-mode exclusive --quiet
kilasflow workflow convert --file n8n.json                             # canonical nodes and the report; saves nothing
kilasflow workflow contract "$WORKFLOW_ID"
kilasflow workflow set-metadata "$WORKFLOW_ID" --metadata '{"folder":"billing"}'
```

- `workflow run-draft` runs the document in `--file` as a manual run of the
  workflow, without a save: no revision is created. It is the way to try an edit
  before making it. The document is checked as a save would check it, its `id`
  is dropped the way `workflow validate` drops it, and the caller needs both the
  write and the run scope. `--input`, `--input-file`, `--trigger`, `--wait` and
  `--poll` are the ones [`run`](#kilasflow-run) takes, with the same exit codes.
  `--destination-node <nodeId>` runs only up to that node, and
  `--destination-mode exclusive` stops before it. `--test` marks the run as a
  test run.
- `workflow convert` translates n8n JSON, nodes copied from its canvas or a whole
  export, with the translator `workflow import` uses, and answers the nodes, the
  connections and the import report. `--workflow n8nId=workflowId` (repeatable)
  replaces an n8n workflow id in Execute Workflow nodes.
- `workflow contract` reads the input schema a workflow's sub-workflow trigger
  declares and the output schema in its settings. A side it does not declare
  says `declared: false`.
- `workflow set-metadata` replaces the host's own labels on a workflow. The
  object is the whole metadata: a key it leaves out is removed, and `{}` clears
  it. No revision is made. The server takes it from a tenant-wide key only.

## `kilasflow run`

Starts a run, and optionally waits for it.

```bash
kilasflow run "$WORKFLOW_ID" --input '{"n":1}' --trigger manual
kilasflow run "$WORKFLOW_ID" --input-file payload.json --wait --quiet   # the execution id
kilasflow run "$WORKFLOW_ID" --revision "$VERSION_ID"                   # a pinned revision
kilasflow run "$WORKFLOW_ID" --idempotency-key order-42                 # safe to repeat
kilasflow run "$WORKFLOW_ID" --idempotency-key order-42 --quiet         # the first run's id again
```

- The body is `{"input": <json>, "triggerNodeId": <node>, "workflowVersionId":
  <revision>}`, and every field may be omitted; a bare `run` starts every
  trigger, with no input, on the workflow's latest saved revision, whether or not
  an older one is active.
- `--revision <versionId>` pins the run to one revision instead of the latest,
  the active one for instance. Read the id from `workflow versions`.
- `--idempotency-key <key>` makes a retry safe: a repeat with the same key and
  the same request answers with the first run and starts nothing, and the same
  key with a different request is a `409` (exit 5). Without a key, a retry is a
  second execution.
- Without `--wait`, `data` is the execution request the server accepted (202).
- With `--wait`, the run is read back every `--poll` (default 500 ms) until it
  reaches a terminal state. The deadline is `--timeout` when the caller passes
  one and **five minutes** when they do not: waiting for a run is the one thing
  this CLI does that is expected to take minutes.
- A run that **succeeded** exits 0 with `data` set to the finished record. A run
  that **failed or was cancelled** exits 1 with
  `error.code = "execution_failed"` and the whole record under
  `error.detail.execution` — a pipeline that asked a question is told "no", and
  the record explains why without a second request. `error.message` names the
  first node that failed and what it said (`execution <id> failed at node
  "call": connection refused`), so a caller that reads only the message learns
  the reason too. `queued`, `running`,
  `cancelling` and `waiting` are not terminal: a cancellation that has been
  requested is not one that happened, and a run waiting on an external resume
  has not finished.
- A run that had not finished when the deadline passed exits 1 with
  `error.code = "timeout"` and a message naming the execution, so the caller can
  keep watching with `exec get`.
- `--quiet` prints the execution id **before** it starts waiting, so a pipeline
  can trap it even when the CLI is interrupted mid-wait.

## `kilasflow exec`

Execution history and the live feed.

```bash
kilasflow exec list --workflow "$WORKFLOW_ID" --status failed --limit 10
kilasflow exec get "$EXECUTION_ID"
kilasflow exec cancel "$EXECUTION_ID"
kilasflow exec retry "$EXECUTION_ID" --quiet            # the new execution id
kilasflow exec trace "$EXECUTION_ID" --json
kilasflow exec tail "$EXECUTION_ID"
kilasflow exec delete "$EXECUTION_ID" --yes
```

- `exec list` takes `--workflow`, `--status` (repeatable), `--trigger`,
  `--started-after`, `--started-before`, `--limit` and `--cursor`. The two
  start bounds are RFC 3339 times and half-open: from `--started-after`, up to
  but not including `--started-before`.
- `exec get` on a terminal prints the run's lines, then for a failed run its
  `error` and the `failed node` with what that node said, then a table of every
  node run: `node`, `run`, `attempt`, `status`, `duration` and `error`. The
  envelope is the record itself, unchanged.
- `exec cancel` is **not** guarded: it stops work rather than publishing or
  destroying anything, and it answers 202 because the server accepted the
  request, not because the run stopped. Read the execution back to see what
  happened.
- `exec retry <executionId>` starts a fresh execution of the same workflow, with
  the same input and the same trigger, from a finished one. It sends **no body**
  — the operation copies the execution it reads — and answers `201` with the new
  execution, whose id `--quiet` prints and whose `retryOf` names the execution
  it retries. It runs the revision the original ran; `--current-revision` runs
  the workflow's newest revision instead, which is the retry to make after
  fixing the workflow. A retry is held to what a run is held to: the run scope,
  the tenant's run rate limit, and a workflow that still exists. A retry of an
  execution that is still running is a `409`, which exits 5 (`conflict`):
  re-read, then decide.
- `exec delete <executionId>` is **guarded**: it removes a finished execution
  for good, with its node-run trace and the binary payloads it stored, so it
  refuses without `--yes` and refuses a scoped agent token. An execution that
  is still queued, running or waiting is a `409` (exit 5): cancel it with
  `exec cancel`, wait for it to stop, then delete.
- `exec trace` collects the feed into one envelope:
  `{executionId, events: [{id, event, data}], terminal, lastEventId, truncated}`.
  It stops at the run's outcome rather than waiting for the server to close the
  stream, and its deadline (`--timeout`, default 30 s) is **not** a failure: a
  run that is still going answers `terminal: false` with the `lastEventId` to
  resume from (`--from <lastEventId>`, sent as the standard `Last-Event-ID`
  header). `truncated: true` means the feed did not hold every event after
  `--from` — the ids skip, or the outcome frame was rebuilt from the execution
  record — and `exec get` has the complete node runs. On a terminal `trace` and
  `tail` print one line per event, and the `execution.failed` line carries the
  run's error (`error="…"`).
- `exec tail` is one of the
  [exceptions to the one-envelope rule](#the-exceptions-to-always-one-envelope): it
  writes one JSON object per line (`{"id","event","data"}`) in JSON mode and one
  line of text otherwise, so events arrive before the run ends. It exits 0 when
  the run reaches an outcome, and **6** when its deadline passes
  (`error.code = "timeout"`) or the feed closes without an outcome
  (`stream_closed`): "still running" and "finished" have to be different exit
  codes, because tail has no envelope to say it in. Without `--timeout` it has
  no deadline and follows the run to its end.
- Both stream verbs are bounded on purpose. A feed for a live run never closes
  on its own, and an agent that cannot set a deadline on it cannot use it.

### What a run left behind

```bash
kilasflow exec document "$EXECUTION_ID"                               # the document it ran
kilasflow exec binary "$EXECUTION_ID" "$BINARY_ID"                    # the file, in the envelope
kilasflow exec binary "$EXECUTION_ID" "$BINARY_ID" --out orders.json  # the file, on disk
kilasflow exec chat-reply "$EXECUTION_ID" --session chat-1 --message "Yes, ship it"   # exit 3: an API key may not answer the editor's chat
```

- `exec document` answers the document the execution ran: its revision's, or the
  draft's for a `workflow run-draft`, which no revision holds.
- `exec binary` reads a file one of the run's items carries. The id is the `id`
  in the item's `binary` data, as `exec get` prints it. Without `--out` the
  envelope carries `{name, contentType, bytes}` and the content: `text` when the
  file is text, `base64` when it is not, so any file survives the JSON around
  it. `--out <path>` writes the file `0600` and reports `{path, bytes,
  contentType}`; `--out -` streams the raw bytes. `node icon` and `datastore
  files download` answer the same way.
- `exec chat-reply` answers a question a Respond to Chat node is waiting on, in a
  run the editor's test chat started. `--session` is the `sessionId` of the
  message that started the run. **The server takes the reply only from someone
  who can use that chat**: a signed-in member, the embedded editor's user who
  started the run, or anyone on an instance that asks nobody to sign in. An API key
  gets `scope_denied`.

## `kilasflow event`

```bash
kilasflow event publish order.paid --payload '{"orderId":"A-1"}'
kilasflow event publish order.paid --payload @payload.json --idempotency-key order-A-1
kilasflow event subscriptions
```

- `event publish <type>` starts every **active** workflow whose event trigger
  lists that type, exactly as written, and answers which ran. An event nobody
  listens for is accepted and matches nothing. It is not guarded, for the reason
  `run` is not: what it can start has already been activated.
- `--payload` is any JSON value, `@<file>`, or `-` for stdin. `--event-id` is
  your own id for the event: the same one published again within five minutes
  reaches each workflow once. `--occurred-at` is an RFC 3339 time and defaults to
  now. `--idempotency-key` makes a retry safe: the same key with the same request
  is answered with the first outcome and starts nothing again.
- `event subscriptions` lists the types at least one active workflow listens
  for. Publishing any other type would start nothing.

## `kilasflow tool`

```bash
kilasflow tool list
kilasflow tool call check_order_status --input '{"receipt":"SRV-0012"}' # exit 4
```

- `tool list` reads the tools active workflows publish with a **Tool Trigger**:
  each one's name, description and the JSON Schema of its input.
- `tool call <name>` runs the workflow behind a tool and prints its answer. The
  input is checked against the schema first, so a wrong one is exit 2 and runs
  nothing. A name no active workflow publishes is exit 4, as in the example. It is not guarded, for the
  reason `run` is not: what it can start has already been activated.
- `--input` is what an agent would fill in and `--context` what the calling
  product knows beside it. Each is a JSON object, `@<file>`, or `-` for stdin.
- An answer with `"status": "running"` is a workflow that has not answered
  within 25 seconds. Repeat the call with the same `--idempotency-key` to wait
  for its answer without running it again.

## `kilasflow debug`

Answering a question about a run without starting another one.

```bash
kilasflow debug eval '$("HTTP Request").first().json.status' --execution "$EXECUTION_ID"
kilasflow debug eval '$json.status' --execution "$EXECUTION_ID" --node set
kilasflow debug eval '$json.status' --execution "$EXECUTION_ID" --node set --run 0 --item 0
kilasflow debug eval '$("Set").first().json.n' --execution "$EXECUTION_ID" --quiet   # the value alone
kilasflow debug eval '$json.status' --execution "$EXECUTION_ID" --node set --run 3   # exit 2: the node ran once
```

- `debug eval <expression> --execution <id>` evaluates one expression against the
  execution's stored context: the node runs the trace view already shows,
  rebuilt by the server with the evaluator the runtime already uses for workflow
  documents. It answers `{value, type}` — one value, not a re-run, and nothing is
  saved or executed.
- `--node <nodeId>` evaluates the expression the way that node's parameters
  were evaluated: `$json` is an item the node **received**, not one it produced,
  `$input` is that run's input, and every earlier node is read as it stood when
  that run started, so `$('X').item` pairs with the item through its lineage.
  `--run <n>` picks the run, counted from 0 as `$runIndex` counts them (a
  delivery the runner pruned is not a run), and defaults to the last run that
  received items; `--item <n>` picks the input item, `$itemIndex`, and defaults
  to 0. A run or an item the node did not have is refused with how many it had.
  To read what a node produced, leave `--node` out and name it:
  `$('Name').all()`.
- **`--execution` is required, and is not defaulted to the newest run.** The
  route makes the execution the context source, so guessing which run the caller
  meant would answer a question nobody asked; the verb refuses with exit 2 and
  names `exec list` for finding an id. `--node`, `--run` and `--item` are the
  optional narrowing, and `--run` or `--item` without `--node` is refused.
- The verb is **not** guarded and carries no guardrail refusal of its own: it
  reads one execution the caller can already read (`exec get`), so its authority
  is exactly the scope the server asks for. A refusal is the server's to make —
  a `403` exits 3 (`scope_denied`), and another tenant's execution is a `404`
  that exits 4, the same as any other execution read.
- `--quiet` prints the value as compact JSON, so
  `kilasflow debug eval '$("Set").first().json.n' --execution "$EXECUTION_ID" --quiet`
  is usable in a pipeline; the type stays in the envelope, because `1` and `"1"`
  are the same question answered two ways.

## `kilasflow node`

The server's node catalogue is the only source of a node's parameter shape, so
these verbs are how an agent finds out what it may put in a document.

```bash
kilasflow node list --json                       # the whole catalogue
kilasflow node describe kilasflow.httpRequest    # one entry, newest version
kilasflow node options kilasflow.executeWorkflow --property workflowId --mode list
kilasflow node options kilasflow.lmChatOpenAi --property model --mode list --param baseUrl=https://gateway.example.test/v1 --credential "$CREDENTIAL_ID"   # exit 1: the egress policy refuses that host, so the loader got the baseUrl
kilasflow node options kilasflow.lmChatOpenAi --property model --mode list --parameters '{"baseUrl":{"mode":"expression","value":"{{ $json.baseUrl }}"}}'   # an expression dependency answers an empty list and says why
kilasflow node describe httpRequest              # a bare name resolves to the one type it names: kilasflow.httpRequest
kilasflow node describe n8n-nodes-base.httpRequest   # an n8n type name resolves the same way
kilasflow node describe htpRequst                # exit 4: nothing by that name; the message names the closest types
kilasflow node grammar                           # the roots and functions an expression may use
kilasflow node icon kilasflow.openAi --theme dark --out icon.svg
kilasflow node schema kilasflow.datastore --property columns --param dataTableId="$DATASTORE_ID"
```

- `node list` and `node describe` drive the same operation. `describe` needs no
  version argument: when a type is registered at several versions it answers with
  the one the server would resolve a document to (the highest), so the definition
  it prints is the definition that would run.
- `describe` takes the full type, its bare name (`httpRequest`, case ignored)
  or the n8n type (`n8n-nodes-base.httpRequest`). A bare name two namespaces
  share exits 2 (`usage`) naming both, so the caller passes the full type.
- An unknown type exits 4 (`not_found`) with the nearest catalogue names, and
  the names containing what was asked, in the message — a type is a name the
  caller has to remember, and a bare "not found" is not something an agent can
  act on. `--quiet` on `node list` prints one type
  per line, which is exactly what `describe` takes.
- `node options` resolves the values a property offers at edit time. When they
  live on the customer's own service (a model list, the tables of a database) the
  call takes `--credential <credentialId>`: the loader runs under the host's
  egress policy with a credential from the caller's own tenant, and the server
  refuses a credential id that is not. A property the server answers itself, such
  as `executeWorkflow`'s `workflowId`, needs none, and a resource locator needs
  `--mode list` to say which of its modes to list. `--property` is required; the
  request body carries `property`, and `version`, `mode`, `parameters` and
  `credentialId` only when they were given. A type that does not have the
  property exits 4.
- A property whose list depends on other parameters (a chat model's models are
  listed from its `baseUrl`; a table list from its `schema`) cannot load until
  those are sent, as the node's `parameters`. `--param name=value` sets one and
  repeats; its value is always a string, and naming the same parameter twice
  exits 2. `--parameters` takes the whole object as JSON, `@file.json`, or `-`
  for stdin, and is the way to send a number, a boolean or a resource locator
  (`--parameters '{"table":{"__rl":true,"mode":"list","value":"orders"}}'`); a
  `--param` of the same name overrides the object's. A dependency that is an
  expression cannot be resolved while editing, so the server answers an empty
  list with a `reason` saying so. `workflowId`, which only bounds an embed
  session's lookup, is the one member of the request left to `kilasflow api
  load-node-property-options`.
- `node schema` is the sibling of `node options` for a resource mapper: it answers
  the columns the mapper maps onto, each with its type and whether it is
  required, and takes the same flags. A property that is not a resource mapper is
  refused with exit 2.
- `node icon` reads the artwork a node ships, answered the way
  [`exec binary`](#what-a-run-left-behind) answers a file. A node whose `icon` in
  the catalogue starts with `builtin:` ships none and exits 4.
- The catalogue is not paged (the operation takes no parameters), so neither
  verb takes `--limit` or `--cursor`.

## `kilasflow credential`

```bash
kilasflow credential list --limit 20
kilasflow credential get "$CREDENTIAL_ID"
kilasflow credential test "$CREDENTIAL_ID" --quiet   # true / false
kilasflow credential create --file credential.json --yes --quiet   # the new id
kilasflow credential update "$CREDENTIAL_ID" --file credential.json --yes
kilasflow credential delete "$CREDENTIAL_ID" --yes
kilasflow credential types                                # each type and the fields it takes
kilasflow credential test-payload httpHeaderAuth --file credential-fields.json   # probes fields; stores nothing
kilasflow credential create --file credential.json        # exit 3: a guarded verb without --yes
kilasflow credential delete "$IN_USE_CREDENTIAL_ID" --yes   # exit 5: a workflow still attaches it
kilasflow credential delete "$IN_USE_CREDENTIAL_ID" --force --yes
```

- No secret value is ever returned: the API's read projections leave it out, and
  the CLI carries them unchanged.
- `credential test` POSTs, but it is neither a write nor guarded: it runs the
  credential type's declared probe and stores nothing. It prints the verdict
  (`ok`, `detail`, `untestable`, and which fields came from storage rather than
  from the request); `--quiet` prints the API's own boolean, so
  `kilasflow credential test "$CREDENTIAL_ID" --quiet && …` is a real branch.
- `create` and `update` take `--file <path>|-` and send the document
  **unchanged**, the way `workflow create` does: the fields a credential type
  declares are the server's, so a body that is not valid JSON is refused with
  exit 2 before a request is made, and the verb never has to know a type's
  shape. A field sent as the redaction placeholder keeps the stored secret.
- **`create`, `update` and `delete` are guarded**: a credential is a secret every
  workflow in the tenant can reach, so storing, replacing and removing one needs
  `--yes` and a tenant-wide key — see [Guardrails](#guardrails). `delete`
  answers 204, so its `data` is `{id, status}`.
- **`delete` refuses a credential in use.** When a workflow's draft or
  published version still attaches it, the server answers `409` and the verb
  exits 5 (`conflict`), with one entry per workflow in the error's detail
  (`location` `workflows/<id>`). `kilasflow credential get` lists the same
  workflows under `usedBy`. `--force` deletes it anyway; it does not replace
  `--yes`, which the guard still asks for.
- `credential types` lists the types this server knows, each with the fields a
  `create` document needs; `--quiet` prints one type per line.
- `credential test-payload <type> --file <path>|-` probes fields that have not
  been stored: `{fields, credentialId?, allowedDomains?}`. A field sent as the
  redaction placeholder resolves against `credentialId`, so an edit is tested
  with the secret that is stored. The verdict reads like `credential test`'s.

## `kilasflow datastore`

```bash
kilasflow datastore list
kilasflow datastore get "$DATASTORE_ID"
kilasflow datastore rows "$DATASTORE_ID" --limit 50
kilasflow datastore rows insert "$DATASTORE_ID" --values '{"sku":"A-1","qty":3,"status":"active"}'
kilasflow datastore rows insert "$DATASTORE_ID" --values '{"sku":"A-9"}' --idempotency-key order-9 --quiet   # the row's id
kilasflow datastore rows get "$DATASTORE_ID" "$ROW_ID"
kilasflow datastore rows "$DATASTORE_ID" --where status=active --sort qty:desc --select sku --select qty
kilasflow datastore rows count "$DATASTORE_ID" --where status=active
kilasflow datastore rows count "$DATASTORE_ID" --filter '{"type":"and","filters":[{"columnName":"qty","condition":"gt","value":2}]}' --quiet
kilasflow datastore rows update "$DATASTORE_ID" --where sku=A-1 --values '{"qty":5}'
kilasflow datastore rows upsert "$DATASTORE_ID" --where sku=B-2 --values '{"qty":1}'
kilasflow datastore rows increment "$DATASTORE_ID" qty --where sku=A-1 --amount 2
kilasflow datastore rows delete "$DATASTORE_ID" --where sku=A-1 --yes
kilasflow datastore rows delete "$DATASTORE_ID" --yes          # exit 2: it does not say which rows
kilasflow datastore rows import "$DATASTORE_ID" --file orders.csv
kilasflow datastore rows import-status "$DATASTORE_ID" "$IMPORT_ID"
kilasflow datastore export "$DATASTORE_ID" > rows.csv
kilasflow datastore export "$DATASTORE_ID" --out rows.csv --json
kilasflow datastore create orders --yes --quiet          # the new id
kilasflow datastore rename "$DATASTORE_ID" orders-2026 --yes
kilasflow datastore columns add "$DATASTORE_ID" note --type string --yes
kilasflow datastore columns rename "$DATASTORE_ID" note memo --yes
kilasflow datastore columns drop "$DATASTORE_ID" memo --yes
kilasflow datastore columns add "$DATASTORE_ID" stage --type options --option open --option closed --default open --yes
kilasflow datastore columns add "$DATASTORE_ID" code --type string --yes
kilasflow datastore columns unique "$DATASTORE_ID" code --unique true --yes
kilasflow datastore endpoint-workflow "$DATASTORE_ID" --resource orders --operations list,get
kilasflow datastore clear "$DATASTORE_ID" --yes                # reports the rows removed
kilasflow datastore delete "$DATASTORE_ID" --yes
kilasflow datastore delete "$DATASTORE_ID"                     # exit 3: a guarded verb without --yes
```

- `datastore rows` reads one page of a datastore's rows. On a terminal it prints
  a table of `id`, every column the rows carry, `createdAt` and `updatedAt`,
  and the `nextCursor` when there is another page. `--sort column:desc`
  (repeatable) orders it and `--select column` (repeatable) cuts its columns; a
  cursor is valid only with the filter and the order it came from.
- **Which rows.** Every verb that takes a condition takes it the same two ways.
  `--where column=value` is equality and repeats: all of them have to match, or
  any of them with `--match any`. The value is read as JSON when it is JSON and
  as text otherwise, so a number held in a text column is quoted
  (`--where 'code="123"'`). Every other operator, and nested groups, is the API's
  own filter in `--filter '{"type":"and","filters":[…]}'`. `rows update`,
  `upsert`, `increment` and `delete` refuse to run with neither (exit 2): leaving
  the condition out never means every row, and `datastore clear` is the verb
  that empties a table.
- **Row writes.** `--values` is the row's columns as a JSON object, `@<file>`, or
  `-` for stdin. `rows insert` answers with the row; `update`, `upsert` and
  `increment` answer with the rows as they are now, and `delete` with the rows it
  removed. `upsert` inserts one row, with the condition's own value in it, when
  nothing matches. `increment` adds in one statement, so two callers never lose
  each other's write; `--amount` defaults to 1 and may be negative. `--quiet`
  prints the ids of the rows written.
- **Retries and races.** `--idempotency-key` on `insert` and `upsert` replays the
  first outcome instead of writing twice. `--if-updated-at <updatedAt>` on
  `update` and `delete` writes only when the one matching row still carries that
  stamp, and answers `409` (exit 5) when it moved.
- `rows import --file <path>|-` takes CSV with a header row, a JSON array of rows
  or one JSON row per line, told apart by the extension (`.csv`, `.json`,
  `.ndjson`, `.jsonl`) or by `--format`; stdin is read as JSON unless `--format`
  says otherwise. Every record is checked before any is written, and one that is
  refused imports nothing. `--upsert-on <column>` updates the row holding the same
  value in a unique column, so a re-run adds nothing twice. `--async` answers with
  a job at once (`--quiet` prints its id) and is required over 5 MiB; `rows
  import-status` reads the job, and `--quiet` prints its state.
- `rows delete` is guarded by consent alone: it needs `--yes`, and a scoped agent
  token that holds `datastore:write` may run it, because the server lets the same
  token delete rows.
- `datastore export` is one of the
  [exceptions to the one-envelope rule](#the-exceptions-to-always-one-envelope), and the
  default is the streaming form: `--out -` is what you get without the flag, so
  `> rows.csv` works, and `--out <path>` writes the file `0600` and reports
  `{path, bytes}`. The path is `GET /datastores/{id}/rows/export`.
- **`create`, `rename`, `delete`, `clear` and the four column verbs are
  guarded.** They are the schema half of the surface, and a data table is what
  every workflow in the tenant reads and writes: each needs `--yes` and a
  tenant-wide key — see [Guardrails](#guardrails).
- `create` takes the name as its argument, because the API's own description of
  the operation is that columns are added afterwards. `columns add` takes the
  column name and `--type`: `string`, `number`, `integer`, `decimal`, `boolean`,
  `date` (an instant), `dateOnly`, `options`, `json`, `reference` or `file`.
  `--unique`, `--required` and `--default <json>` apply to most of them;
  `--option <value>` (repeatable) lists an `options` column's values,
  `--references <datastoreId>` names a `reference` column's table, and
  `--accept <type/subtype>` (repeatable) limits a `file` column. `columns unique`
  changes the rule on a column that exists, and exits 5 when the rows already
  repeat a value. `columns rename` takes
  the datastore, the column and the new name; `columns drop` takes the datastore
  and the column. `delete` and `columns drop` answer 204, so their `data` is
  `{id, status}`; `clear` reports the rows it removed as `{deleted}`.

- `datastore endpoint-workflow` answers a workflow document that serves the table
  as a REST API, under `data.document`, and saves nothing: `workflow create`
  saves it. `--authentication none` answers any caller; the default asks for an
  endpoint key.

### Files in a data table

A `file` column holds one uploaded file per row.

```bash
kilasflow datastore columns add "$DATASTORE_ID" invoice --type file --yes
kilasflow datastore rows insert "$DATASTORE_ID" --values '{}' --quiet   # the new row's id, 1 in an empty table
kilasflow datastore files upload "$DATASTORE_ID" 1 invoice --text "paid" --name note.txt
kilasflow datastore files upload "$DATASTORE_ID" 1 invoice --from payload.json
kilasflow datastore files download "$DATASTORE_ID" 1 invoice --out note.txt
kilasflow datastore files clear "$DATASTORE_ID" 1 invoice --yes
```

- `files upload` takes the file one way: `--from <path>|-`, `--text <content>`, or
  `--base64 <content>` for a caller with no file to name, such as an MCP client
  on another machine. It replaces the file the cell held and answers the row. The
  server's file limit applies (`binary.max_file_bytes`, 10 MiB unless the operator
  changed it).
- `files download` answers the way [`exec binary`](#what-a-run-left-behind) does.
- `files clear` deletes the file. It needs `--yes`, and a scoped token that may
  write rows may do it.

## `kilasflow variable`

The tenant's variables, which every workflow reads as `$vars.KEY`.

```bash
kilasflow variable list
kilasflow variable create REGION --value jakarta --yes --quiet   # the new id
kilasflow variable update "$VARIABLE_ID" --value bandung --yes
kilasflow variable delete "$VARIABLE_ID" --yes
```

- A variable is plain text that `variable list` prints, so a secret belongs in a
  [credential](#kilasflow-credential).
- `create` needs `--value`, which may be empty. `update` changes the `--value`,
  the `--key` or both, and keeps what was left out.
- The three writes need `--yes`: a change reaches every workflow that reads the
  variable from its next run on. A scoped token that holds `workflow:write` may
  make them, as it may through the API.

## `kilasflow schedule`

```bash
kilasflow schedule list --limit 20
kilasflow schedule preview --cron "TZ=Asia/Jakarta 0 9 * * 1-5" --count 5
kilasflow schedule timezones --quiet                    # one zone per line
kilasflow schedule create "$WORKFLOW_ID" --cron "0 9 * * *" --active false --yes --quiet   # the new id
kilasflow schedule update "$SCHEDULE_ID" --cron "0 8 * * *" --yes
kilasflow schedule update "$SCHEDULE_ID" --active true --yes      # resume it, keeping the expression
kilasflow schedule update "$SCHEDULE_ID" --yes                    # exit 2: nothing to change
kilasflow schedule delete "$SCHEDULE_ID" --yes
kilasflow schedule create "$WORKFLOW_ID" --cron "0 9 * * *"       # exit 3: a guarded verb without --yes
```

- **`create`, `update` and `delete` are guarded**: a schedule runs a workflow with
  nobody there, so when one runs is the user's decision and each needs `--yes`. A
  scoped token that holds `workflow:write` may make them, as it may through the
  API. `preview` is not guarded: it reads the
  expression the way the scheduler will and answers with the zone, the expression
  in plain words (`--locale en|id`) and its next run times, storing nothing. Run
  it first, and show the user its answer.
- An expression has five fields, or six with a leading seconds field, and is read
  in UTC unless it starts with a zone: `TZ=Asia/Jakarta 0 9 * * *`. `timezones`
  lists the zones.
- `create` fires as soon as it is due unless `--active false` stores it paused,
  and `--node <nodeId>` starts the run from one trigger instead of every one.
- `update` changes what it is given and keeps the rest: `--active false` alone
  pauses a schedule, `--cron` alone moves it. The operation has no partial form
  and no way to read one schedule, so the verb finds the stored values in the
  listing first. The workflow a schedule runs never changes.
- The schedules a workflow's own Schedule Trigger nodes own are created and
  removed by activating it. Change those in the document.

## `kilasflow tenant`

The operator's view of the deployment. Every verb here needs an **operator
credential** — an API key scoped to the operator tenant.

```bash
kilasflow tenant list
kilasflow tenant get acme
kilasflow tenant users acme
kilasflow tenant usage acme --granularity month
kilasflow tenant create globex --name "Globex" --yes
kilasflow tenant update acme --settings '{"limits":{"maxActiveWorkflows":50}}' --yes
kilasflow tenant create-key acme --label "acme backend" --yes      # the key, once
kilasflow tenant users create acme --file account.json --yes --quiet   # the new account's id
kilasflow tenant users disable acme "$USER_ID" --yes
kilasflow tenant users enable acme "$USER_ID" --yes
kilasflow tenant users set-password acme "$USER_ID" --file password.json --yes
kilasflow tenant create acme                # exit 3: a guarded verb without --yes
kilasflow tenant delete acme --yes          # irreversible, operator only
```

- The server is what enforces the operator requirement: the verb sends the
  credential it was configured with and carries the refusal back as exit 3 with
  `error.code = "scope_denied"`. A customer's key gets the refusal, never a
  quietly filtered listing.
- `tenant users` returns accounts without any password hash; the API's own
  projection has nowhere to put one.
- **`tenant delete` is guarded** on top of the operator requirement: it deletes
  the tenant and everything it owns — executions and their payload files,
  workflows and their revisions, credentials, schedules, datastores and their
  physical tables, accounts and keys — so it needs `--yes`, and a scoped agent
  token is refused before the deletion is attempted. It is idempotent and
  answers with what it removed rather than 204: `data` is
  `{tenantId, tenantRemoved, removed, datastoreTables, binaries}`, and repeating
  the call until every count is zero and `tenantRemoved` is false is how a
  client that lost the first answer confirms the deletion finished.
- **Every other write here is guarded too**: each decides who may get into the
  deployment, or how much of it they may use.
- `tenant create` takes the id as its argument and `--name` for the display name,
  which is the id when left out. A taken id is a `409` (exit 5).
- `tenant update` **merges**: `--settings` takes a JSON object, `@<file>`, or `-`
  for stdin, and the server applies it as a JSON merge patch. A field the patch
  does not name keeps its value, and a section or a field set to `null` is
  removed, so the tenant falls back to the deployment's own setting. A key the
  server does not know is refused with exit 2 and nothing is written.
- `tenant create-key` mints a tenant-wide key on the tenant's behalf, which is
  how a new tenant gets its first one. It is printed once; see
  [`kilasflow api-key`](#kilasflow-api-key) for what `--quiet` does with it.
- `tenant users create` reads `{email, name, password}` from `--file <path>|-`
  and `set-password` reads `{password}`. **There is no `--password` flag**: a
  password on a command line lands in shell history and in the process listing.
  A `--verbose` trace redacts it. `disable` stops the account signing in from the
  next request and keeps what it authored; `enable` lets it back in with the
  password it had; `set-password` ends its sessions.
- `create`, `disable`, `enable` and `set-password` are words of `tenant users`
  now, so listing the accounts of a tenant with one of those ids takes `--`:
  `kilasflow tenant users -- create`.
- `tenant usage` is the same report as `kilasflow usage`, for any tenant. An
  unknown tenant answers zeros.

## `kilasflow api-key`

The calling tenant's own keys: what an agent, a script or a backend sends as its
credential. For a key another tenant will use, see `tenant create-key`; for a key
that calls the workspace's published endpoints, see `endpoint keys`.

```bash
kilasflow api-key list --limit 20
kilasflow api-key create --label agent --scope workflow:read --scope workflow:run --yes   # the key, once
kilasflow api-key create --label "one workflow" --scope workflow:run --workflow "$WORKFLOW_ID" --expires-at 2099-01-01T00:00:00Z --yes --quiet
kilasflow api-key revoke "$KEY_ID" --yes
kilasflow api-key create --label agent                    # exit 3: a guarded verb without --yes
```

- **`create` and `revoke` are guarded.** A key is authority over the tenant, and a
  scoped agent token may not mint or revoke one, whatever the flags.
- **A key with no `--scope` is tenant-wide**: it may do everything the tenant may.
  Give an agent the scopes it needs instead. `--scope` repeats and takes
  `workflow:read`, `workflow:write`, `workflow:run`, `datastore:read` and
  `datastore:write`; publishing and activating are not scopes a key can have.
  `--workflow` narrows a scoped key to one workflow and `--expires-at` retires it.
- **The secret is shown once.** The answer carries it as `token`, the server keeps
  a hash, and no later call returns it. That is why `--quiet` prints the key and
  not its id on the verbs that mint one (`api-key create`, `tenant create-key`,
  `endpoint keys create`, `embed create-session`): printing the id would mint a
  key nobody holds.
- `list` shows each key's label, prefix, scopes, expiry and last use, never the
  key. `revoke` stops a key at once and for good; its row stays, with
  `revokedAt`, so an audit still has something to name.

## `kilasflow endpoint`

The API this workspace publishes from its API Endpoint nodes: what it serves, who
called it, and the keys its callers hold.

```bash
kilasflow endpoint list
kilasflow endpoint openapi
kilasflow endpoint requests --outcome serverError --limit 20
kilasflow endpoint stats --window 24h
kilasflow endpoint keys list
kilasflow endpoint keys create --name partner --endpoint "GET /v1/orders" --rate-limit 60 --yes   # the key, once
kilasflow endpoint keys delete "$ENDPOINT_KEY_ID" --yes
```

- `list` answers `{baseUrl, items}` with every endpoint an **active** workflow
  serves, and `openapi` the document that describes them to their callers.
- `requests` is the log of the last seven days, newest first: the route, the
  status, the time to answer, the key's prefix and the run it started, and no
  body, header or parameter value. `--method`, `--pattern` and `--outcome` narrow
  it. Its `next` is the `--before` of the next page.
  `stats` counts the same requests per route over `--window 1h|24h|7d`.
- **`keys create` and `keys delete` are guarded.** `--endpoint "METHOD /v1/path"`
  repeats and narrows the key; without it the key calls every endpoint. An
  endpoint key cannot call this management API. `delete` refuses its callers from
  the next request, and answers 204, so its `data` is `{id, status}`.

## `kilasflow overview`, `usage` and `notification`

```bash
kilasflow overview
kilasflow usage --granularity total
kilasflow usage --from 2026-11-01 --to 2026-11-30 --granularity month
kilasflow notification deliveries --status dead --limit 20
```

- `overview` is the workspace at a glance: workflows and schedules with how many
  are active, credentials, and the last 24 hours of runs by outcome with the five
  newest failures.
- `usage` is what the tenant used over a range of UTC days, both ends included:
  runs, node runs, run time, model calls and tokens. It reads the metering ledger,
  so deleting a run or a workflow does not change it.
- `notification deliveries` lists the outbound events of the tenant and how their
  delivery went; `--status dead` is what was given up on.

## `kilasflow embed`

```bash
kilasflow embed create-session --file embed-session.json --yes   # the token, once
kilasflow embed create-session --file embed-session.json         # exit 3: a guarded verb without --yes
```

- `create-session` sends the document `--file <path>|-` names, unchanged: exactly
  one of `workflowId`, `datastoreId` and `workspace`, the `scopes`, and the exact
  `origin` of the page that will hold it, which has to be in the server's
  `embed.allowed_origins`. `kilasflow api create-embed-session --schema` prints
  every field.
- It is **guarded** because it mints a credential, and a scoped agent token may
  not. The token lives for minutes and is shown once; `--quiet` prints it alone.
  A host mints sessions from its own backend: this verb is for trying one out.

## `kilasflow pack validate`

A pack is a file on the machine the command runs on, so this verb is **local**:
no server, no credential, no request. It wraps the same loader the server uses,
which is the point — what it accepts is what the server would register.

```bash
kilasflow pack validate ./my-pack                         # a directory: pack.sha256, then pack.json
kilasflow pack validate ./packs/waha/pack-202502.json --json  # or the manifest itself
kilasflow pack validate ./packs/telegram                  # exit 1: that directory has no pack.sha256
kilasflow pack validate ./no-such-pack                    # exit 2: nothing was checked
```

- A directory is checked the way an install reads it: the `pack.sha256` sidecar
  (the hex SHA-256 of `pack.json`) first, then `pack.json`. A **missing path** is
  exit 2, because nothing was checked and "your pack is invalid" would be a lie.
- `data` is `{path, ok, issues}` with every problem the validator found, not just
  the first: an author fixing one problem per run is the failure this exists to
  prevent. Each issue carries `severity` (`error` — everything the validator
  reports blocks an install), `file`, the JSON `path` inside that file, and the
  `message`.
- When there are issues the command exits **1** with
  `error.code = "invalid_pack"`, so a pipeline that installs a pack stops. The
  complete list travels under `error.detail.issues`, because the one-line message
  can only name the first.

## `kilasflow pack install`, `uninstall` and `list`

These three are for the **operator of the machine the server runs on**. A pack is
third-party code and requests, loaded once and served to every tenant, so
nothing installs one over HTTP: there is no operation, no upload and no key that
is enough. The commands call no server. They read and write the packs directory
that server loads at startup, with the rights of whoever runs them.

```bash
kilasflow pack install ./my-pack --dir ./server-packs --dry-run   # what it adds and may reach; changes nothing
kilasflow pack install ./my-pack --dir ./server-packs --yes
kilasflow pack list --dir ./server-packs
kilasflow pack install ./my-pack --dir ./server-packs --yes       # exit 5: that name is taken
kilasflow pack install ./my-pack --dir ./server-packs --replace --yes
kilasflow pack install ./my-pack --dir ./server-packs             # exit 3: no --yes
kilasflow pack install https://example.com/pack.tgz --yes         # exit 2: a local directory only
kilasflow pack uninstall my-pack --dir ./server-packs --yes
kilasflow pack uninstall my-pack --dir ./server-packs --yes       # exit 4: nothing is installed as my-pack
```

- **Restart every process afterwards.** Packs are read at startup only. The API
  and every worker need the same packs directory and a restart each. A workflow
  that uses a node type no pack serves any more cannot be activated or run once
  the server restarts.
- **Which directory.** Without `--dir`, the one the server's own configuration
  names: `packs.dir` in `config.yaml` in the working directory, or in the file
  `--server-config` names, with `KILASFLOW_PACKS_DIR` over it. Run the command
  where the server runs, with the server's environment, because a relative
  `packs.dir` is relative to the working directory. `--config` is this CLI's own
  file and has no say. With no directory configured the command exits 2.
- **The digest is the approval.** What an operator approves is the SHA-256 of
  `pack.json`, which also pins a module's bytes. A directory that brings a
  `pack.sha256` is held to it. That proves the files belong together, not who made
  them, so for a pack from somebody else pass `--sha256` with the digest its author
  published; both have to match. `data.selfAttested` is `true` when the pack's own
  `pack.sha256` was all there was. With neither, the install exits 2 with
  `error.code = "digest_required"` and prints the digest it computed. Bytes that do
  not match exit 1 with `digest_mismatch`.
- **It asks the next startup's question first.** The installed packs plus this one
  go through the server's own loader, beside every node this build ships and
  with `packs.visible_to` applied. A node type that is already served, a native
  operation, a module that imports what its manifest does not declare or a
  credential type declared two ways exits 1 with `invalid_pack`, and the packs
  directory is as it was. An uninstall that would stop the server is refused the
  same way. Only the JavaScript sidecar's packages are not part of the check.
- **Only packs are replaced or deleted.** A directory that holds files and no
  `pack.json` is refused by `--replace` and `pack uninstall`, so a mistyped
  `--dir` deletes nothing.
- **What is copied.** `pack.json`, a fresh `pack.sha256`, the module the manifest
  names, and `README`, `CHANGELOG`, `LICENSE`, `COPYING` and `NOTICE` files.
  `data.skipped` lists what stayed behind. A symbolic link, pipe or device in the
  directory refuses the install, and so does a manifest over 8 MiB, a module over
  64 MiB or a document over 1 MiB.
- **It happens at once or not at all.** The pack is staged beside the live ones,
  read back, and renamed into place. `--replace` keeps the old pack until the new
  one is in; if the process dies between the two, the next install or uninstall
  puts the old one back first. Until then the server runs without that pack:
  `pack list` (`data.warnings`) and the server's startup log name it. The files an install works with start with
  `.kilasflow-pack-`, and the server ignores them. A second install at the same
  time exits 5 with `pack_busy`, and a name that is taken exits 5 with
  `already_installed`, showing both versions and digests.
- `data.pack` says what the pack may do: `nodeType`, `version`, `kind`
  (`requests`, `trigger` or `module`), `hosts` (every address the manifest names,
  or the template that leaves it to a credential), `anyHost` (a module with the
  `http` capability picks its own addresses, within the server's outbound policy),
  `credentialTypes`, `addsCredentialTypes`, `visibleTo` and the module's
  `capabilities`. `--dry-run` prints the same and needs no `--yes`.
- `pack list` is a read. `loads` says whether a server started on the directory
  now would load all of it, `problem` what it would stop with, and `ignored` the
  entries a server passes over, such as a symbolic link.
- **MCP.** `pack_install` and `pack_uninstall` are not tools, over stdio or HTTP:
  what makes an install safe is a person who read the manifest and approved its
  digest, and `confirm: true` is a value a model writes. An agent can prepare the
  command and an operator runs it. `pack_list` is a tool over stdio only.

## `kilasflow skills`

The bundle of agent skills — the always-on router plus one skill per domain —
travels **inside the binary**, embedded at build time the way the SPA is. These
five verbs are therefore local: no server, no credential, no checkout, and no
filesystem access beyond the directory an install writes into. That is what
makes them work from the distroless image, where there is nothing to read but
`/app/kilasflow`.

```bash
kilasflow skills list                      # names, versions, triggers
kilasflow skills show kilasflow-triggers   # the SKILL.md itself
kilasflow skills show kilasflow-triggers --reference WEBHOOK_DELIVERY.md
kilasflow skills install                   # <checkout root>/.agents/skills, project scope
kilasflow skills install --target claude --scope user
kilasflow skills check
kilasflow skills export --format tar --out kilasflow-skills.tar
```

- `install` takes `--target claude|codex|agents|dir:<path>` and `--scope
  project|user`. **Project scope is the default** and resolves under the
  checkout's root — the nearest directory at or above the working directory
  that holds `.git`, the answer `git rev-parse --show-toplevel` gives — so an
  install from `sub/deeper` lands in `<root>/.agents/skills` where the harness
  and the rest of the team read it. Outside any checkout the root is the working
  directory. User scope resolves under `HOME`. A relative `dir:<path>` resolves
  under the scope root as well, and an absolute one is taken as given. The
  default destination is `<root>/.agents/skills`, the generic harness directory
  this repository keeps the pine skill in.
- What an install writes is one directory per skill — `SKILL.md` and its
  `references/*.md` — plus the generated `index.json` at the root: byte for byte
  the files the binary carries, `0644` under `0755` directories, because the
  bundle is published documentation rather than tenant data.
- A file that is already identical counts as installed rather than as work, so
  re-running the verb is idempotent. A file that **differs** stops the install
  with `error.code = "install_conflict"` (exit 5) and the edit left intact: a
  bundle that is half this build's and half yours is the one state nothing can
  describe afterwards. `--force` is what replaces it, and `--dry-run` reports
  where the bundle would go and writes nothing.
- `check` compares an installed bundle with the binary's — every file byte for
  byte, and each installed `SKILL.md`'s `kilasflow_skills_version` stamp — and
  exits **1** with `error.code = "skills_drift"` when they differ, naming the
  file and both versions. Drift is what tells a caller to re-install rather than
  to re-read, so it is a failure with a code and not a warning. The whole list
  travels under `error.detail.issues`, each with a `kind` of `missing`,
  `unreadable`, `version`, `content` or `extra` — the last one for a KilasFlow
  skill directory the binary does not ship, which is the one drift a byte
  comparison cannot see. A directory counts as KilasFlow's when its name starts
  with `kilasflow-` or its `SKILL.md` carries `kilasflow_skills_version`; any
  other skill sharing the harness directory (pine, say) is left alone, so the
  check passes in a project that keeps more than this bundle. Nothing is ever
  repaired: a check that updated silently is a check whose answer nobody can
  trust.
- `export --format json` (the default) writes the index a harness reads without
  parsing markdown, and `--format tar` writes the whole bundle as one
  deterministic archive — path order, no timestamps, no owner — so two exports
  of one binary are byte-identical and a tarball can be cached or checksummed.
  `--out -` (the default) streams it.
- Deliberately absent: a `cursor` target, because naming that directory is that
  harness's business and `dir:<path>` already covers it. Also absent: any verb
  that installs from a checkout or the network, which would be a second source of
  truth for a bundle whose whole point is that the binary is the source.

## `kilasflow mcp serve`

The Model Context Protocol adapter. It publishes this binary's command tree as
MCP **tools** over stdio — or over HTTP with `--http` — so a harness that speaks
MCP drives exactly the verbs a shell drives. It is a verb of this binary rather than a second executable, so the
shipped image carries one command.

```bash
kilasflow mcp serve   # the server comes from KILASFLOW_URL, the credential from KILASFLOW_TOKEN
```

- **One tool per verb**, named after the verb's path with spaces and hyphens
  replaced by underscores (`workflow_get`, `datastore_columns_rename`,
  `workflow_get_version`), so every tool name uses one separator; a call to a
  name from before that rule (`workflow_get-version`) is refused with invalid
  params naming the current one. A tool's
  `inputSchema` is generated from the verb's own metadata, never from a second
  list: the flags its `Flags` function registers become properties — so a flag
  added to a verb appears in the schema without this page being edited — and the
  positional arguments the verb declares (`workflow id`, `revision id`) become
  required properties, each with a sentence saying what it names. A flag whose
  values are a closed set carries them as an `enum` — `exec list`'s `status`,
  `workflow list`'s `active`, `datastore columns add`'s `type`, `skills
  install`'s `target` and `scope` (`target` also takes `dir:<path>`, as a
  pattern) — so a client can offer the choice rather than guess the spelling.
- **A document can travel inline.** Every tool that reads a document from
  `file` (`workflow create`, `update`, `import`, `validate`, `convert` and
  `run-draft`, `credential create`, `update` and `test-payload`, `datastore rows
  import`, `tenant users create` and `set-password`, `embed create-session`)
  also takes `document`: the JSON object itself, or for `datastore rows import`
  the array of rows. It is handed to the verb as its standard
  input in memory — the same path `--file -` takes on a shell — so nothing is
  written to disk, and `file` and `document` together are refused as invalid
  params. `file` is a path on the machine `mcp serve` runs on, which is not
  necessarily the client's. A credential or a password sent inline is in
  the client's transcript, and the tool's description says so; `file` keeps
  it out. A key or token a tool mints comes back in its result, so it is in the
  transcript either way: mint one from a shell when that matters.
- **A call is a CLI invocation.** The arguments are turned back into argv and
  dispatched through the same `Verb` the CLI dispatches, so the same guard, the
  same configuration chain and the same envelope apply. A positional argument
  is always the argument, even when it starts with a dash: a `workflow_id` of
  `--url=…` or `--yes` is looked up as an id, never parsed as a flag. The result is that
  envelope verbatim in one text block, with `isError` set when the command
  failed: a `404` arrives as `error.code = "not_found"`, not as a protocol
  error.
- **Guarded verbs take `confirm: true`** where the CLI takes `--yes`, and only
  there. Without it the call is refused by the same guard — the result carries
  `error.code = "confirmation_required"` and **nothing is sent**, not even the
  identity read. The adapter passes `--yes` only when `confirm` is true, and it
  never infers consent.
- **Local writes take `confirm` too.** `auth logout` (removes the stored token)
  and `skills install` (writes skill files into an agent's directory) change the
  machine the server runs on rather than the server it talks to, so they have no
  `--yes` on a shell; as tools they still refuse to run without `confirm: true`,
  answering `confirmation_required` with nothing changed. `skills install` with
  `dry_run: true` writes nothing and needs no `confirm`.
- **`auth login` is not a tool.** Storing a token belongs in a terminal
  (`kilasflow auth login`) or in `KILASFLOW_TOKEN` before the server starts; a
  tool that wrote a token file would let any prompt that reaches the client
  replace the credential every later call runs as. A call naming it is answered
  with invalid params and that sentence.
- **`api` also takes `confirm`.** It is not itself a guarded tool — most
  operations it reaches need none — but an `operation_id` that a guarded tool
  wraps asks `api`'s own `confirm` for the same consent that tool would need,
  checked once the id is resolved, before `/api/openapi.json` is read.
- **Annotations say what a tool does.** Each tool's `annotations` are derived
  from the verb's operation — its HTTP method — and whether it is guarded, from
  one table in the binary that a test checks against the served OpenAPI
  document. A read (a `GET`, or one of the five `POST`s that only compute an
  answer: `workflow validate`, `workflow convert`, `debug eval`, `node options`,
  `node schema`) carries
  `readOnlyHint: true` and nothing else. Every write states all three hints:
  `destructiveHint` is true for a guarded verb, a `DELETE`, every local write, and
  a write that replaces something the server keeps no copy of (`datastore rows
  update|upsert|import`, `datastore files upload`, `workflow set-metadata`);
  `idempotentHint` is true for a `PUT`, a `DELETE`, the one merge
  patch (`tenant update`), and the `POST`s that set a state rather than add one
  (`workflow activate|deactivate|publish`, `exec cancel`, `datastore clear`, `tenant
  users disable|enable`). A read whose `out` or `out_dir` property writes a
  file (`workflow export`, `datastore export`, `datastore files download`,
  `exec binary`, `node icon`, `skills export`) counts as a local write. `api`
  always carries `destructiveHint: true`, because which operation a call
  reaches is not known until the call is made.
- **The server's configuration is the tool call's configuration.** `--url`,
  `--token`, `--config` and `KILASFLOW_URL`/`KILASFLOW_TOKEN` are resolved once,
  when `mcp serve` starts, and every tool call inherits what was resolved; none
  of them is a tool property, so a credential never travels through a client's
  transcript. `--timeout` is the deadline for one tool call; with `--http` it
  must be above zero, because calls are answered one at a time.
- **stdin belongs to the protocol.** `--file -` and `--body -` read standard
  input, and on `mcp serve` that stream is the transport: a call asking for `-`
  is refused with a message naming the way out rather than swallowing the next
  request.
- **Descriptions come from the bundle.** A tool's description is the verb's own
  summary — with its command-line spelling turned into property names, so it
  says `force: true` where the shell says `--force` — plus its refusal sentence
  when it is guarded, plus the name of the skill in `skills/index.json` that
  teaches it — so the adapter cannot describe a
  capability the CLI does not have, and a renamed skill shows up in the tool list
  without anything here being edited.
- **What it speaks**: the `initialize` handshake and `tools/list`, `tools/call`
  and `ping`, over newline-delimited JSON-RPC on stdin and stdout, or over the
  streamable HTTP transport described below. The protocol
  revisions it supports are the handshake ones — `2025-11-25`, `2025-06-18` and
  `2025-03-26` — which describe tools identically; a client asking for one of
  them has its own version echoed back, and anything else is answered with the
  newest. The modern `initialize`-less revisions (`2026-07-28` and later) are out
  of scope here.
- **Failures** exit 1. `error.code = "mcp_catalogue"` is an ordinary envelope: the
  tool list could not be built from the command tree, before the transport
  started. `mcp_transport` means the stdio transport failed once it was running,
  and so it is reported on stderr, because stdout belongs to the protocol.
- **Deliberately not shipped**: the older HTTP+SSE transport and the optional
  `GET` event stream of the streamable one (this server never speaks first);
  `resources`, `prompts`, sampling and elicitation, which the
  adapter answers with `method not found` rather than declaring capabilities it
  does not implement; and the two verbs that are this process's own server modes
  (`serve` and `mcp serve`), which are not published as tools. `auth login`,
  `pack install` and `pack uninstall` are withheld too: a person runs them.

### Over HTTP: `--http`

A client that cannot start a process — another machine's agent, or KilasFlow's
own MCP Client Tool, which refuses stdio — reaches the same tools over the
streamable HTTP transport:

```bash
export KILASFLOW_MCP_TOKEN="$(openssl rand -hex 32)"
kilasflow mcp serve --http 8765   # serves http://127.0.0.1:8765/mcp until stopped
```

- **A bearer token is required**, and there is no flag to turn it off: every
  tool call runs with the credential this server was started with, so an open
  port would lend that credential to anything that can connect. The token comes
  from `KILASFLOW_MCP_TOKEN` or from the file `--http-token-file` names — never
  from a flag value, which would put it in the process listing — and must be at
  least 32 characters with no whitespace. It is a different variable from
  `KILASFLOW_TOKEN` on purpose: a client of this server does not need, and
  should not hold, the API credential behind it. A request without
  `Authorization: Bearer <token>` is answered `401` before its body is read; the
  token is compared in constant time.
- **Loopback by default.** A bare port, or `:port`, listens on `127.0.0.1`. An
  address another machine could reach is refused unless `--http-allow-remote` is
  passed too; the transport is plain HTTP, so a remote client belongs behind
  something that terminates TLS. A request carrying a browser `Origin` that is
  not a loopback page is refused (`403`), which is what keeps a web page from
  driving a local server through DNS rebinding.
- **One endpoint, `/mcp`, `POST` only.** Each request carries one JSON-RPC
  message as `application/json` and gets its answer as `application/json`; a
  notification gets `202` and no body. `GET` is `405` — there is no event
  stream — and no session id is issued, so every request stands alone. Tool
  calls are answered one at a time, as they are over stdio.
- **Paths are not lent by default.** The arguments that name a path — `file`,
  `dir`, `out`, `out_dir`, `body_file`, `input_file`, `datastore files upload`'s
  `from`, an `@<file>` value of a property that takes JSON (`api`'s `body`, `run`'s
  `input`, `event publish`'s `payload`, `tenant update`'s `settings` and the like),
  a pack directory, `skills install`'s and `skills check`'s target — name paths on the
  machine the server runs on. Over stdio that is the client's own machine; over
  `--http` the caller is whoever holds the token. So over HTTP such an argument
  is refused before the verb runs (`error.code = "usage"`, `isError` set,
  nothing read, sent or written) with a sentence saying what to pass instead —
  `document` for `file`, an inline `body` or `input`, or no `out` (or `"-"`) so
  the content comes back in the result. `tools/list` is honest about it: those
  properties are left out of the schema (an `@<file>` property stays and says
  `@<file>` is unavailable), and `pack_validate`, `skills_install` and
  `skills_check`, which have no use without the server's files, are not listed
  — a call naming one is answered with invalid params saying why. `auth_logout`
  is never a tool over HTTP, opt-in or not: the stored token it deletes is the
  operator's. Neither is `pack_list`, which finds the packs directory through the
  server's configuration. `context` cannot look in the server's skills directories either,
  so over HTTP it reports no installed bundle.
- **`--http-allow-paths <dir>` lends one directory.** With it, every path a
  tool call names is opened through `os.Root` on that directory: a relative path
  is relative to it (not to the server's working directory), an absolute path
  is accepted when it lies inside it, and `..` that climbs out, an absolute path
  elsewhere and a symbolic link that leads out — absolute links included — are
  refused (`could not read …: … outside the directory …` or `… path escapes
  from parent`). `skills install` and `check` take the directory as their
  project scope. The tool list says so on every path property, and the server
  prints the directory on stderr when it starts. The directory must exist; the
  flag is a usage error without `--http`, and so is a directory that holds the
  CLI configuration file (`~/.config/kilasflow/config.toml`, or `--config`),
  the `--token-file` or the `--http-token-file`, which a call could otherwise
  read or overwrite. Tools still run as the user who
  started the server: lend a directory that holds only what clients should
  read and write, and give the token only to clients you would give that
  directory.
- **It runs until stopped.** The address it listens on is printed to stderr
  (`kilasflow: mcp serve listening on http://127.0.0.1:8765/mcp`); `SIGINT` or
  `SIGTERM` lets an in-flight call finish (up to ten seconds) and exits 0.
- **From a KilasFlow workflow**, point an MCP Client Tool's Server URL at that
  address and attach an HTTP Bearer credential holding the token. The outbound
  guard refuses loopback by default, so the server's `outbound` configuration
  needs `allowed_private_endpoints: ["127.0.0.1:8765"]` — the one `host:port`,
  not `allow_private_networks`.

## Output contract

One JSON envelope per invocation, on stdout, when `--json` is passed **or**
stdout is not a terminal. Human-readable text otherwise. The rule is about
where the output is going: a pipeline is read by a program, a terminal by a
person, and an agent can force either.

```json
{ "ok": true,  "data": { }, "meta": { "operation": "run-workflow", "durationMs": 42 } }
{ "ok": false, "error": { "code": "scope_denied", "message": "…", "status": 403,
                          "detail": { "problem": { } } } }
```

A flag the verb does not have is part of the contract too: in JSON mode it is a
`usage` envelope (exit 2) naming the flag and the verb's `--help`, and on a
terminal it is the flag package's own message with the verb's usage line. A
verb's `--help` prints its usage line, one example taken from this page (so
the example is one `make smoke-cli-examples` runs), and its flags. A
`network_error` for nothing listening at the URL, or for a host name that does
not resolve, ends with the step that fixes it.

A real one, from this build against a local server:

```json
{"ok":true,"data":{"status":"ok","version":"0.1.0-dev"},"meta":{"operation":"get-health","durationMs":2}}
```

- `data` is the operation's response body, unmodified. When it is an object,
  the API's own fields are what a caller reads — the CLI does not rename them.
- `error.detail.problem` carries an RFC 9457 problem document as the server
  sent it, the way the JavaScript SDK's `sdk/src/http.ts` already surfaces it,
  less anything that could be a secret. An `errors[]` value at the location
  `body` is dropped, and so is an object or array at `body.<property>`,
  because that is where an older server echoed a refused body back whole: at
  `body` for a missing property or a body that did not parse, and at the
  property's own path for an unexpected one. Any other value is kept, and a
  field named like a credential — `token`, `password`, `fields`, and `value`
  inside an error's own value — reads `[redacted]`. A compile refusal's codes
  (at `body/<pointer>`), an idempotency conflict's and a stale row's stamp
  come through whole. A non-JSON error body (a proxy's HTML page, say) goes
  under `error.detail.body`, truncated to 4 KiB. `error.detail.execution`
  carries the record of a run that failed under `run --wait`, which is the one
  failure that is about the caller's work rather than about the call.
  `error.detail.issues` carries every problem `pack validate` or `pack install` found, because
  its one-line message can only name the first.
- `meta.operation` is the operation id, or the verb path for a local verb, so a
  log line can be traced back to the API call it came from.
- `meta.warnings` lists anything the CLI noticed but did not refuse — today, a
  `--skills-used` name the binary's bundle does not ship. Each one is also
  printed to stderr; the key is absent when there is nothing to say.
- Nothing but the envelope goes to stdout in JSON mode. `--verbose` traces
  requests (`> GET <url>`, `< 200 <n> bytes`) to **stderr**, with
  `Authorization` and any credential field redacted: a request body is traced
  with `fields`, `value` and every field named like a credential reading
  `[redacted]`, so `credential create --verbose` shows the shape of what was
  sent and none of its secrets. A token is never printed: not in a trace, not
  in an error message that quotes a URL, and not in a problem document the
  server sent back — the one place a credential could reach the envelope from
  outside the CLI is redacted before it is carried.

`--quiet` prints only the primary result — an id, a status, or a verb's own
verdict (a validation's `true`/`false`, an evaluated expression's value) — for
shell pipelines. It never turns JSON mode *on*, and `--json` alongside it wins.
A listing prints one id per line, so `kilasflow workflow list --quiet | while
read wf; do …` is a loop over what exists.

```bash
$ kilasflow health --quiet
ok

$ kilasflow workflow create --file wf.json --quiet   # the new workflow id
wf_01a12070-fc70-7d1f-ac07-b630e724fa81
```

## Exit codes

The exit code is the machine-readable half of the contract: it tells an agent
whether to fix the call, stop and ask, wait, or report. The tables below are
generated from the binary's own exit-code table (`make generate-docs-facts`), so
they cannot disagree with it, and every example on this page that exits
non-zero says so in a trailing `# exit N` comment, which
`make smoke-cli-examples` checks against a booted server.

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

Code 3 is the important one, because it is not one condition. Three different refusals share it and are told apart by `error.code`:

| `error.code` | Means |
| --- | --- |
| `scope_denied` | a `403`, or a guarded verb called with a scoped agent token: this credential may not do this, whatever the flags |
| `unauthenticated` | a `401`: no usable credential was presented |
| `confirmation_required` | a guarded verb was called without `--yes` |
<!-- /generated:exit-codes -->

Every failure says what to do next. `error.message`, and the line a terminal
gets on stderr, is the reason followed by the next action: a command to run, a
flag to pass, or "wait" or "report it" where that is the answer. A `401` names
`kilasflow auth login`, a `404` the listing of the noun that was asked for
(`kilasflow workflow list`), a usage error the verb's own `--help`, a refused
connection `kilasflow serve` and `--url`. The server's own sentence is still
carried unchanged in `error.detail.problem`. A test fails when the CLI can raise
an error code that has no next action.

The codes the CLI derives from a status, or raises for a local failure, are
`usage`, `bad_request`, `not_found`, `conflict`, `not_ready`, `rate_limited`,
`server_error`, `network_error` (the request never produced a response),
`http_error` (a status the contract does not name), `config_error` (a
configuration file that could not be read or written), `unexpected_response` (a
response body that is not the shape the call needs), `unexpected_shape` (the
server's OpenAPI document, which `api --schema` reads, is not the shape the CLI
needs), `output_error` (the invocation was right and the write it asked for was
refused: exit 1, as a full disk or a read-only mount is not a mistake in the
call) and `error` (a local failure that is not an HTTP result). That is the
generic vocabulary, not a closed set: a verb that can name a failure only it can
produce raises its own code — `execution_failed`, `invalid_pack`,
`digest_required`, `digest_mismatch`, `already_installed`, `pack_busy`,
`stream_closed`, `timeout`, `skills_drift`, `install_conflict`,
`bundle_unreadable`, `mcp_catalogue` (`mcp serve` could not build its tool list
from the command tree) and `mcp_transport` (its stdio transport failed) — and
documents it in that verb's section above. A test fails when the CLI raises a
code this page never names.

## Configuration and token handling

Precedence, highest first:

1. `--url` / `--token`
2. `KILASFLOW_URL` / `KILASFLOW_TOKEN`
3. `--config <path>` — a TOML file naming the server and the token
4. `~/.config/kilasflow/config.toml`, created `0600`

`--config <path>` **replaces** the default path rather than merging with it, and
`--config ''` means "no configuration file at all". The built-in fallback is
`http://127.0.0.1:8080`, the default installation's address. An explicitly empty
`--url ''` means "no server" — `version` then reports only the binary's own
version, and a verb that needs a server exits 2 with a message naming all four
ways to set one:

```bash
kilasflow version --url ''
kilasflow workflow list --url ''      # exit 2: no server URL
kilasflow health --url http://127.0.0.1:1   # exit 1: nothing is listening, so network_error
```

The file is TOML, holds `url` and `token`, and is written `0600` by
`auth login`, which also tightens the mode of a file it did not create: this
file holds a credential, and a mode that has always been wrong is not made right
by being rewritten. The directory above it is created `0700`.

The token is a secret and is treated as one:

- `auth login --token -` reads it from stdin, so it never lands in shell
  history or a process listing, and `auth login --token <value>` is refused
  outright.
- `--token-file` exists for CI and is refused when the file is group- or
  world-readable, with a message naming the `chmod 600` that fixes it.
- The token is never printed. `auth whoami` prints the tenant, the key and the
  binding — never the credential.
- A `401` from a missing or invalid credential exits 3 with
  `error.code = "unauthenticated"`, which is a different decision from the
  `scope_denied` a `403` produces.

## The exceptions to "always one envelope"

These verbs write bytes rather than an envelope, because buffering them would
defeat the point:

- `kilasflow exec tail` emits **NDJSON**: one event object per line
  (`{"id","event","data"}`), one line per event, until the run reaches an
  outcome or the deadline passes (which exits 6, so a caller can tell "still
  running" from "finished"). `--json` forces it on a terminal; a pipe gets it
  without the flag.
- `kilasflow datastore export` writes **raw CSV** to stdout, because the point is
  to pipe the bytes somewhere else. `--out -` is the default; `--out <path>`
  writes a file and reports `{path, bytes}` in the envelope instead.
- `kilasflow skills export` writes **the index or the tarball**, the same way and
  for the same reason: `--out -` is the default, and `--out <path>` reports
  `{format, path, bytes, skills}` in the envelope.
- `kilasflow api <operation-id> --out -` writes the operation's response body to
  stdout **byte for byte**, whatever its media type: the escape hatch is what an
  agent uses for an operation no verb wraps, and its output has to be as
  unfiltered as the API's own.
- `kilasflow workflow export`, `exec binary`, `node icon` and
  `datastore files download` write **the file's own bytes** when they are given
  `--out -`.
- `kilasflow skills show` writes **the document** — `SKILL.md`, frontmatter
  included, or one reference file — on a pipe as well as on a terminal, so
  `kilasflow skills show kilasflow-triggers > SKILL.md` lifts one file out of the
  binary. `--json` asks for the envelope instead, with the document in
  `data.content`, and `--quiet` prints its path. It is the one streamed verb
  whose stream is silent by default rather than on a flag, and it is here because
  the alternative writes JSON into a file named `.md`.
- `kilasflow mcp serve` writes **JSON-RPC frames**, because stdout is the
  protocol's transport: a client reads one message per line and nothing else
  may appear there. The adapter's own diagnostics go to stderr, and so does a
  failure — a frame stream with an envelope appended to it would be a stream the
  client can no longer parse.

Each is documented here and in the verb's own `--help`. For a streamed
invocation a failure is reported on **stderr** and in the exit code rather than
as an envelope on stdout, because appending one to a byte stream would corrupt
the thing the caller is reading.

## Guardrails

A *guarded* verb does something that reaches beyond the caller: activating a
workflow publishes a public endpoint; deleting one destroys it; storing a
credential hands every workflow in the tenant a secret. Guarded verbs have **two
gates**, and they answer different questions.

**Consent: `--yes`.** A guarded verb refuses to run without it, exiting 3 with
`error.code = "confirmation_required"` and a message naming what the verb does.
Consent is never inferred — not from `--json`, not from `--quiet`, not from
stdout being a pipe rather than a terminal. Automation that means it says so, and
an agent passes `--yes` only on an explicit instruction from the user, never
because the call failed once.

**Authority: a tenant-wide key.** A guarded verb also refuses a **scoped agent
token**, whatever the flags say, exiting 3 with `error.code = "scope_denied"`
and a message naming what the verb would do and what would be allowed to do it.
`--yes` is the caller's consent, not their authority: a key minted for one
workflow cannot publish a public endpoint by being confirmed twice. The check is
the `scopes` list on the caller's own identity (`auth whoami` / `GET
/api/v1/auth/me`) — a tenant-wide key carries none — and it is made **before**
the verb's operation, so a scoped token never reaches a mutation the server
would then have to refuse.

**Consent without authority.** A few verbs ask for `--yes` and take a scoped
token: `datastore rows delete`, `datastore files clear`,
`variable create|update|delete` and `schedule create|update|delete`. The server lets a token with the right scope do
them, so the CLI does not turn it away; the deletion or the change still needs
saying out loud. The command tree marks them *guarded* (`--yes` only).

The order of the two matters in one direction: without `--yes` nothing is sent
at all, not even the identity read, because a refusal about consent costs the
caller nothing. With `--yes` on a scoped token, the answer is
`confirmation_required`'s sibling `scope_denied`: the caller can confirm all it
likes and it will still be refused, so the code it gets back is the one that
means "drop this step".

Every guarded verb carries its refusal sentence in the verb registry, and
`kilasflow help` marks each of them `[requires --yes]`. As of this build they
are: `workflow import|activate|deactivate|publish|delete`, `exec delete`,
`credential create|update|delete`, `datastore create|rename|delete|columns
add|columns rename|columns drop|columns unique|files clear|clear`,
`datastore rows delete`, `variable create|update|delete`, `schedule
create|update|delete`, `tenant create|update|delete|create-key`, `tenant users
create|disable|enable|set-password`, `api-key create|revoke`, `endpoint keys
create|delete`, `embed create-session` and `pack install|uninstall`. The last two
change files on this machine and call no server, so consent is their only gate:
no key is asked about, and `--dry-run` needs no `--yes` because it changes nothing.

### Saying which skills informed a write

Every verb that writes to the server — and only those — takes
`--skills-used <name,name>`: the skills an agent consulted to make the write. It
is sent as `X-KilasFlow-Skills-Used` and recorded beside who made the write, on
whatever trail that write leaves: the revision a save or restore creates, the
publish event an activation, deactivation, publish or unpublish appends
(`actorMeta` on `workflow publish-events`), and the row a credential create,
update, test or delete appends to that credential's audit trail. Reads do not
take the flag, so it cannot be passed where nothing would keep it. A name the
binary's own bundle does not ship is still sent as given — a team may keep its
own skills — and the CLI says so in `meta.warnings` and on stderr, so a typo is
seen rather than silently recorded. The server keeps the first 32 names, each cut to 128
bytes, so a header cannot grow an audit row past what a report needs.

Both gates apply through [the escape hatch](#the-escape-hatch-kilasflow-api-operation-id)
too: an operation id that a guarded verb wraps is guarded whichever name
reaches it, so `kilasflow api delete-workflow` asks for the same `--yes` and
the same tenant-wide key `kilasflow workflow delete` would, and the MCP `api`
tool asks for the same `confirm`.

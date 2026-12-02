---
id: FEAT-fs3pjr
title: 'CLI ergonomics: bare/n8n node names in `node describe`, human output with data and failure reasons, real `--help`, actionable errors, richer `context`'
status: done
priority: medium
labels:
    - cli
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T03:06:00Z"
updated: "2026-12-02T16:31:17Z"
---

# Description

The JSON envelope is solid. The human-facing layer around it is thin: `datastore rows` drops every data column, `run --wait` never shows why a run failed, and `--help` is a bare flag dump.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: cli-skills; finding ids: CLI-6, CLI-8, CLI-10, CLI-14, CLI-13). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## CLI-6: `node describe` needs the `kilasflow.` prefix, the reference's own example fails, and n8n type names aren't resolved

*ux · medium · cli / node-catalog*

**n8n:** n8n tooling accepts `n8n-nodes-base.webhook` and the short name `webhook`.

**Steps to reproduce:**

`kilasflow node describe webhook`, `… httpRequest`, `… n8n-nodes-base.webhook`, `… kilasflow.webhok`.

**Actual:**

The first three exit 4 with `no node type "webhook" in the catalogue` and no suggestion. Only the typo within 2 edits gets `did you mean kilasflow.webhook?`. docs/…/reference/cli.md:424 documents `kilasflow node describe httpRequest # one entry, newest version`, which fails.

**Expected:**

Accept the bare name, map n8n types through the importer's `SupportedMappings`, and fall back to substring matches in the hint.

**Suggested fix:**

Normalise `want` by prefixing `kilasflow.` when there's no dot, look up the n8n mapping table, and suggest substring and suffix matches.

**Evidence:**

cs/cmdlog.txt 09:07:01-07. internal/cli/verbs_node.go:209-240 (`closeTypes` uses an edit distance of at most 2 on the full name).

**Related:**

none


## CLI-8: The human output hides the data and the failure reason

*ux · medium · cli-output*

**n8n:** `n8n execute --id` prints the node error. The executions list shows the error message.

**Steps to reproduce:**

On a terminal (I used `script -q /dev/null …`): 1. `kilasflow datastore rows <ds>`. 2. `kilasflow run <failingWf> --wait`. 3. `kilasflow exec get <failedExec>`. 4. `kilasflow exec trace <failedExec>`. 5. `kilasflow node describe kilasflow.set`, `workflow diagnostics <wf>`.

**Actual:**

1. `rows` prints only `id createdAt updatedAt`; the data columns (sku, qty, note) are dropped, and no `nextCursor` is shown.
2. `run --wait` prints only `kilasflow: execution exec_… failed`. The JSON `error.message` is the same, with no node and no reason.
3. `exec get` prints id, workflow, status, trigger and times, with `duration -`. It shows no error, no failing node and no node runs.
4. `trace` prints `node.failed node=call status=failed` without the message.
5. `describe` and `diagnostics` are pretty-printed JSON dumps.

**Expected:**

The human views show the row data, the failing node and its error message, and a node-run table with durations. `execution_failed` includes the first failed node and its message in `error.message`.

**Suggested fix:**

Render the rows with the datastore's columns. Add an error line and a node-run table to `humanExecution` and `humanTrace`. Build the `execution_failed` message from the record's `error.message`.

**Evidence:**

cs/human.sh output in the transcript. internal/cli/verbs_datastore.go:59 (`humanResourceList("id","createdAt","updatedAt")`), internal/cli/verbs_exec.go:392-440 (`humanExecution`).

**Related:**

none


## CLI-10: `--help` is a flag dump: no arguments, no examples, noun-only help fails, and unknown flags break the envelope

*ux · medium · cli-help*

**n8n:** `n8n --help` lists the commands, and each command's help has examples.

**Steps to reproduce:**

1. `kilasflow <verb> --help` for all 63 verbs. 2. `kilasflow workflow`, `kilasflow workflow --help`, `kilasflow help workflow`. 3. `kilasflow --help`. 4. `kilasflow workflow export x --out y --json`. 5. `kilasflow completion zsh`.

**Actual:**

1. Every verb prints `usage: kilasflow <verb> [flags] [args]` and then about 10 global flags. It doesn't name the positional arguments (`workflow get-version` takes two ids; you only learn that from the error), and there are no examples. `--yes` and `--skills-used` appear on read-only verbs. `run --help` says `-timeout … (default 30s)`, but `--wait` defaults to 5 minutes.
2. `kilasflow workflow` and `workflow --help` → `unknown command "workflow"`. `help workflow` ignores the noun and prints all 63.
3. `kilasflow --help` prints only the *server* flags (`-config`, `-role`, …) with no pointer to `kilasflow help`.
4. An unknown flag writes Go's usage to stderr and nothing to stdout, even with `--json` (exit 2), so an agent parsing stdout gets an empty document.
5. There's no shell completion and no man page.

**Expected:**

Usage lines with named arguments (`kilasflow workflow get <workflowId>`), one example per verb (they already exist in cli.md), per-noun help, a CLI hint in `kilasflow --help`, and a usage envelope for flag errors in JSON mode.

**Suggested fix:**

Add `Args`/`Example` to the Verb metadata and render them. Route `flag.ErrHelp` and parse errors through the envelope writer. Add `kilasflow help <noun>` and `completion bash|zsh|fish`.

**Evidence:**

cs/help/*.txt (all 63), the transcript.

**Related:**

BUG-b4cb1c (LEAD-10, the `--file` "workflow document" wording on credential verbs)


## CLI-14: Error messages stop short of the fix

*ux · low · cli-errors*

**Steps to reproduce:**

1. With a scoped `workflow:read,workflow:run` key, run `datastore list`. 2. With no token, run `workflow list` against the auth-on server. 3. `debug eval '$json.target' --execution <id> --node Prepare`. 4. `workflow get-version <wf> wfv_nope`. 5. `workflow list --url ''`. 6. A network failure.

**Actual:**

1. `"This agent token cannot read."`, which doesn't name the missing `datastore:read` scope.
2. `401 … needs an API key or a signed-in session`, with no hint to run `kilasflow auth login`.
3. `"the execution's trace has no such node: Prepare"`: it wants the node id, and the message lists no valid ids.
4. `"workflow not found"` for a missing *revision*.
5. Exit 1 `network_error … unsupported protocol scheme ""`, where cli.md:803-805 documents exit 2 naming the four ways to set a URL.
6. `dial tcp …: connection refused`, with no mention of `--url`/`KILASFLOW_URL`.

**Expected:**

Each message names the next action.

**Suggested fix:**

Map scope refusals to the required scope. Add CLI-side hints for 401 and network errors. List the node ids in the eval refusal. Handle the empty-URL case before building the client.

**Evidence:**

cs/cmdlog.txt, transcript (authsrv section).

**Related:**

BUG-j7qrp2 (debug eval semantics)


## CLI-13: `context` is a thin first-turn briefing

*ux · low · cli-context*

**n8n:** n/a (n8n's MCP `get_instance_info`-style tools)

**Steps to reproduce:**

`kilasflow context` against :18080 (auth off) and :18097 (scoped key).

**Actual:**

With auth off, identity reads `unauthenticated: this request is not authenticated`, which suggests a login is needed when none exists. `workflows.count` is 20, the page size, and `truncated:true`, not the total (100+). The identity omits `scopes`, though `auth whoami` shows them and an agent needs them to plan. There's no credentials count, no pointer to the skills bundle or its drift status, and the human view lists no names ("20 listed (more available)").

**Expected:**

`identity: {authDisabled:true}` or similar, a total or `approximate` count, `scopes`, `credentials.count`, and `skills: {installed, bundleVersion, drift}`.

**Suggested fix:**

Extend `contextPayload`, reusing `skills check` and `list-credentials?limit=1`.

**Evidence:**

cs/context.json, the transcript (human view and scoped `context`).

**Related:**

BUG-719gaz


# Acceptance Criteria
- [x] `node describe httpRequest` and n8n type names resolve, with substring hints
- [x] Human output shows row data, the failing node and its message, and a node-run table with durations; `execution_failed` carries the first failed node in `error.message`
- [x] `--help` shows usage with named arguments, one example per verb and per-noun help; an unknown flag returns a usage envelope in JSON mode
- [x] Every error message names the next action
- [x] `context` reports whether auth is disabled, scopes, counts and skills drift

# Implementation Plan

See each finding's suggested fix above.

# Notes

Related tickets: BUG-719gaz, BUG-b4cb1c, BUG-j7qrp2

# Related Files

# Attachments

## Progress

2026-11-27 (partial, on `feat/epic-sweep-2026-11-27`):

- AC1 done. `node describe` resolves the exact type, a bare name (`httpRequest`, case ignored) or an n8n type (`n8n-nodes-base.httpRequest`, `@n8n/n8n-nodes-langchain.*`) to the one catalogue type whose last segment matches. A name shared by two namespaces is a usage error naming both. A miss suggests typo-close types (full and bare) plus types whose name contains the query, and names `kilasflow node list`. (internal/cli/verbs_node.go `resolveNodeType`)
- AC3 partly done. `kilasflow <noun>` and `kilasflow <noun> --help|-h|help` list that noun's verbs (envelope in JSON mode, the help table on a terminal); `kilasflow <noun> <unknown>` is a usage error pointing at `kilasflow <noun> --help` (internal/cli/noun.go). The usage line names positional arguments: `usage: kilasflow workflow get <workflow id> [flags]`. An unknown flag in JSON mode is a `usage` envelope (exit 2) naming the flag and the verb's help. **Remaining:** one example per verb in `--help`.
- AC4 partly done. A `network_error` for connection refused names `kilasflow serve` and `--url`/`KILASFLOW_URL`; one for an unresolvable host says to check the URL. **Remaining:** an audit of every other error message.
- AC2 (human execution output, first failed node in `execution_failed`) and AC5 (`context` auth/scopes/counts/skills drift): not started.
- docs/reference/cli.md updated (node describe examples, noun help row, usage envelope).
- Tests: internal/cli/noun_test.go and verbs_node_test.go (resolution, ambiguity, hints); `go test ./internal/cli ./internal/docexamples ./scripts/cli-examples` passes.

2026-11-27 (later, on `feat/epic-sweep-2026-11-27-late`):

- AC3 done. `Verb.Example` holds one invocation per verb (62, `mcp serve` included), and `--help` prints it as `example:` under the usage line. 57 are copied verbatim from docs/reference/cli.md, whose examples `make smoke-cli-examples` executes. `TestEveryVerbHasATestedExample` fails if a verb lacks one, if it does not invoke that verb, or if it is not on the page. Four are exempt, each with its reason: `context`, `auth login` (the page pipes the token in), `ready` and `help`.
- Still open: AC2 (human execution output), AC4 (audit of the remaining error messages), AC5 (`context` auth/scopes/counts/skills drift).
- AC5 partly done. `context` now reports `server.authEnabled`, lifted from the health answer (`null` when it is absent), and a scoped key's `identity.scopes` and `identity.workflowId`. Counts were already there. Still missing: skills drift. `kilasflow skills check` has the comparison, but it needs a resolved install target, so `context` should report it only when one is configured.

2026-12-02 (on `worktree-agent-a94c791336266dffc`):

- AC2 done. `run --wait` builds the `execution_failed` message from the record: `execution <id> failed at node "call": <the node's message>`, falling back to the record's own error when no node run failed (internal/cli/verbs_run.go `executionFailed`, verbs_exec.go `executionRecord.failure`). On a terminal `exec get` prints `error`, `failed node` and a node-run table (`node`, `run`, `attempt`, `status`, `duration`, `error`); `exec trace` and `exec tail` print the run's error on the `execution.failed` line, which is the one event whose data is the error (a `node.failed` event carries the node's output); `datastore rows` prints every column the rows carry between `id` and the timestamps.
- AC4 done. Every failure is reported as the reason and then the next action. The sentence is the failure's own `ExitError.Next` where the site knows something specific, else the row for the verb and code in `verbNextActions`, else the code's row in `nextActions` (internal/cli/next.go); a `404` points at `<noun> list` when the noun has one. `TestEveryErrorCodeHasANextAction` reads the source for every code the CLI raises and fails when one has no row, and `TestNextActionsNameRealCommands` fails when a row quotes a command that is not a verb. Two of CLI-14's suggested fixes are met by a pointer rather than by the value, because the value is the server's to give: a `403` names `kilasflow auth whoami` and not the missing scope (internal/api/middleware/scope.go `refused` does not carry the scope into its sentence), and an unknown `debug eval --node` names `kilasflow exec get <execution id>` and does not list the node ids.
- AC5 done. `context` adds `credentials` (id, name, type), `skills` (`bundleVersion`, `installed`, `drift`, and one entry per harness directory that holds the bundle, with `skills check`'s verdict through the shared `inspectSkills`), and `approximate` on each listing. With `server.authEnabled` false, `identity` is `{"authDisabled": true}` rather than the `401`. The API has no total, so a cut-short listing's `count` stays the page size and `approximate: true` marks it as a lower bound; a true total needs a count from the API.
- docs/reference/cli.md and CHANGELOG.md updated; the router skill's command reference regenerated (the `context` summary changed).
- Verified: `go test ./internal/cli/... ./internal/docexamples/... ./scripts/...`, `make lint` (go vet, svelte-check, web tests), `make generate-skills-command-reference-check generate-skills-index-check generate-docs-facts-check`, `make skills-check`, `make smoke-cli`, `make smoke-cli-examples` (101 executed, 0 failed).

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (7):
  - `d67dea84` — merge: CLI human output, next actions on every error, richer context (FEAT-fs3pjr)
  - `19e80010` — FEAT-fs3pjr: errors name the next action; human output shows data and failure reasons; context reports credentials and skills drift
  - `d1b76d3d` — FEAT-fs3pjr: context reports whether auth is on and the caller's scopes
  - `8e4ee9ae` — FEAT-fs3pjr: every verb's --help shows one tested example
  - `f861f3ba` — close the delivered tickets with their work evidence
  - `163117ae` — FEAT-fs3pjr: node describe resolves bare and n8n names; per-noun help, usage envelope, network next steps
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .env.example                      |    8 +-
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  108 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |    4 +
 .pine/MEMORY.md                   |    2 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    3 +
 .pine/memory/licensing.md         |   15 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    6 +-
 .pine/memory/testing.md           |    4 +-
 .pine/memory/web-editor.md        |    7 +-
 .pine/roadmap.md                  |    8 +-
 .pine/tickets/BUG-0592hz.md       |   62 ++
 .pine/tickets/BUG-0bzsa1.md       |  464 +++++++++++++++
 .pine/tickets/BUG-0grt9g.md       |  427 +++++++++++++
 .pine/tickets/BUG-0xv7bg.md       |   68 +++
 .pine/tickets/BUG-14gp8r.md       |  198 +++++++
 .pine/tickets/BUG-15st2k.md       |  198 +++++++
 .pine/tickets/BUG-1vh6k6.md       |   51 ++
 .pine/tickets/BUG-2d1pdx.md       |   49 ++
 .pine/tickets/BUG-2eryxn.md       |   95 +++
 .pine/tickets/BUG-2mes2k.md       |   83 +++
 .pine/tickets/BUG-2n4rfz.md       |   58 ++
 .pine/tickets/BUG-2vcwjf.md       |  126 ++++
 .pine/tickets/BUG-2xrz6c.md       |   51 ++
 .pine/tickets/BUG-2z8geh.md       |  136 +++++
 .pine/tickets/BUG-3k12ky.md       |  187 ++++++
 .pine/tickets/BUG-3mem9s.md       |  105 ++++
 .pine/tickets/BUG-3qxx0j.md       |   70 +++
 .pine/tickets/BUG-46g75c.md       |  219 +++++++
 .pine/tickets/BUG-49vf3j.md       |  428 ++++++++++++++
 .pine/tickets/BUG-4ch186.md       |   85 +++
 .pine/tickets/BUG-548bk9.md       |  179 ++++++
 .pine/tickets/BUG-56qqgx.md       |   88 +++
 .pine/tickets/BUG-5bgx5c.md       |   81 +++
 .pine/tickets/BUG-5dn8hr.md       |   39 ++
 .pine/tickets/BUG-5fhcx7.md       |   50 ++
 .pine/tickets/BUG-5xkexq.md       |   63 ++
 .pine/tickets/BUG-605n21.md       |  154 +++++
 .pine/tickets/BUG-66fhea.md       |  112 ++++
 .pine/tickets/BUG-6d6wbg.md       |  115 ++++
 .pine/tickets/BUG-6gkd12.md       | 1183 +++++++++++++++++++++++++++++++++++++
 .pine/tickets/BUG-719gaz.md       |  117 ++++
 .pine/tickets/BUG-745mh2.md       |   60 ++
 .pine/tickets/BUG-8xz9t1.md       |  511 ++++++++++++++++
 .pine/tickets/BUG-9296bf.md       |  532 +++++++++++++++++
 .pine/tickets/BUG-9dw5me.md       |   66 +++
 ...
 1695 files changed, 282610 insertions(+), 8278 deletions(-)
```

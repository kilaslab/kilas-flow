---
id: FEAT-t38djq
title: Data-utility nodes (Rename Keys, Compare Datasets, Redis) and a 'deliberately unsupported' reason table
status: done
priority: low
labels:
    - n8n
    - parity
    - node-catalog
parent: EPIC-8rbys7
created: "2026-09-23T01:17:55Z"
updated: "2026-12-02T16:43:10Z"
---

# Description

The server-local nodes (Execute Command, Read/Write Files, Local File Trigger) are probably deliberately absent from a multi-tenant engine, but the diagnostic does not say so.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-22). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** - Read/Write Files appears in 12 templates, Execute Command in 7, Local File Trigger in 3, FTP in 4 and SSH in 3. These server-local nodes appear in 3.9% of templates overall, mostly the most-viewed.
- Redis appears in 9 templates, n8n API node in 7, Compare Datasets in 5, MongoDB in 4 and Execution Data in 3. These data-utility nodes appear in 3.0%.
- n8n Pulse ranks Redis #36 and Execute Command #45.

# Steps to Reproduce

Import Manual → X for each node, using real instances: executeCommand 2334, readWriteFile 2339, localFileTrigger 2335, redis 19669 (`operation`, `key`, `value`, `ttl`), compareDatasets 1964, executionData 2772, plus a docs-derived renameKeys node.

# Expected

Either a tenant-scoped implementation, or a placeholder that states the node is intentionally unavailable and names the alternative. Redis, Rename Keys and Compare Datasets are ordinary gaps.

# Actual

- Every one is a generic blocking placeholder.
- For the server-local nodes, the omission is probably deliberate: shell and disk access are unsafe in a multi-tenant embedded engine. But the diagnostic does not say so or point to Drive, HTTP or the Datastore instead.
- Rename Keys and Compare Datasets are pure transforms that fit alongside Set and Merge.

# Acceptance Criteria
- [x] Rename Keys and Compare Datasets (4 outputs) import and run
- [x] Redis, behind a `redis` credential with the same host guard as SQL
- [x] Placeholders for deliberately unsupported nodes say why, and point to the alternative (Drive, HTTP, Datastore)

# Implementation Plan

Add a "deliberately unsupported" reason table to `placeholderFor`. Implement Rename Keys (a Set subset), Compare Datasets (a Merge variant with 4 outputs) and Redis (behind a `redis` credential with the same host guard as SQL).

# Notes

Related (from the audit): none

# Related Files

`results-extra.json` (Execute Command, Read-Write Files from Disk, Local File Trigger, Rename Keys, Compare Datasets, Execution Data), `probes/Redis.json`

# Attachments

## Progress

2026-11-27. Scope for the day: Rename Keys, Compare Datasets and the reason table. Redis is NOT done and is the one remaining acceptance criterion.

Landed:

- Rename Keys: native `kilasflow.renameKeys` (`nodes/data_utility.go`), n8n's own `keys.key[{currentKey,newKey}]` shape, dot paths on both sides, renames applied in order, a missing field left alone, null renamed like any other value, binary and provenance carried. Importer mapping and export in `internal/interop/n8n/data_utility.go`; the editor's empty default row is dropped; the regex replacement list (`additionalOptions`) is not carried and is reported as a blocking issue.
- Compare Datasets: native `kilasflow.compareDatasets` with inputs `input1`/`input2` and outputs `onlyInA`, `same`, `different`, `onlyInB` in n8n's slot order, matching by `mergeByFields.values[{field1,field2}]` (names may differ per side), one-to-one in-order pairing, `skipFields` and `disableDotNotation` options, `resolve` of `includeBoth` (keys/same/different report), `preferInput1` or `preferInput2`. Importer mapping and export; options the node does not implement (resolve `mix`, `fuzzyCompare`, `multipleMatches` other than first) refuse to the placeholder with a reason, so a workflow never runs with a different comparison than it was written for. The importer wires n8n output index N to the Nth native port through the catalogue; an import test proves all six wires and the export slots.
- Reason table: `deliberatelyUnavailable` (`n8n.go:1209`) for executeCommand, readWriteFile, writeBinaryFile, localFileTrigger, ssh and ftp. The placeholder says the node is deliberately absent in a shared, multi-tenant engine and names the alternative (Google Drive, HTTP Request, Webhook, Google Drive Trigger, Data table, Code). An ordinary gap keeps the plain "no equivalent" sentence, with a test that the table never excuses one.
- Two builtin glyphs (`key-round`, `git-compare`) added to `glyphs.json` and `node-visual.ts`; node catalogue and catalogue-size facts regenerated; n8n migration guide updated; e2e coverage tiers and a run test per node added.

Not verified here: the vitest glyph test and the Playwright e2e tests (no `web/node_modules` or e2e dependencies in this worktree). The Go-side glyph test passes.

Remaining:

- Redis behind a `redis` credential with the same host guard as SQL (acceptance criterion 2). Not started.
- Rename Keys regular-expression replacements, if wanted (currently a blocking import issue).
- Compare Datasets: fuzzy comparison, all matches, and a mix of versions per field (currently refused on import).
- The Same output carries Input A's item as-is; if real n8n workflows read a `keys`/`same`/`different` shape from the Same branch, that needs a check against a live n8n instance.

2026-12-02. Redis landed; acceptance criterion 2 is ticked.

Client decision: a small RESP2 client written here (`internal/redisclient`), not a module. `go.mod` held no Redis client. The node needs about twenty commands over one connection, and a client that owns its only dial keeps the guard airtight: there is no pool, no reconnect and no second dial path for a library to take around it. It follows the precedent of `internal/mail` (SMTP and IMAP on the standard library). No dependency was added, so `.pine/memory/licensing.md` has no new entry.

Host guard: `redisclient.Dial` is the only place a socket is opened. It checks the credential's own domain scope and `outbound.allowed_hosts`, resolves the host once, refuses when any resolved address fails `safehttp.Policy.CheckEndpointAddress` (so a private or loopback address needs its exact `host:port` in `outbound.allowed_private_endpoints`), and dials a checked IP, never the name. The check and the socket use one lookup's answer, and a connection that fails is closed for good, so a "reconnect" is another `Dial` through the same checks. Tests reach the loopback fake through one `allowed_private_endpoints` entry and never turn `allow_private_networks` on; `127.0.0.2`, the allowed address on another port, `localhost`, a name resolving to loopback, a name with one private answer and the metadata address are all refused before the server sees a byte.

Landed:

- Node `kilasflow.redis` (`nodes/redis.go`), n8n's operations and parameter names: delete, get, incr, info, keys, llen, pop, publish, push, set; key types automatic, string, hash, list, sets. An operation outside the list fails with its name, at save and at run, before anything connects.
- Credential type `redis` with n8n's field keys (`password`, `user`, `host`, `port`, `database`, `ssl`, `disableTlsVerification`); the password is the one secret, the type is never sent over HTTP, and its connection test is a dial test: login, select, PING.
- Bounds: each command runs under `outbound.timeout` (30 seconds when unset) and the run's context; one reply is bounded by `outbound.max_response_bytes`; Keys walks with SCAN, returns at most 10,000 names and appends a `$truncated` item; Keys with values bounds the gathered values by the same byte limit.
- Importer mapping `n8n-nodes-base.redis` and export at typeVersion 1; a new `database-zap` glyph; node catalogue, credential types page and catalogue-size facts regenerated; migration guide and changelog updated; e2e coverage tiers list the node as unit-covered.

n8n behaviour this was written from (read as a reference on 2026-12-02, described here in my own words, nothing copied): Info is the default operation and is asked once however many items arrive. Get and Pop start a new item holding only the value under `propertyName`, nested by dot notation unless `options.dotNotation` is false. Delete, Set, Push and Publish pass the input item through. Increment and List Length answer `{<name>: number}`. Keys answers one item: `{keys: [...]}`, or one field per key when `getValues` is on (the default). Automatic key type asks Redis on a read and goes by the value's shape on a write (text, array, object). Set on a list writes by position with LSET; on a set it adds members; on a hash it sets fields, from a JSON object or from space-separated pairs when `valueIsJSON` is off. Pop decodes an element that is JSON. Push goes to the head unless `tail` is on.

Where this node differs from n8n, on purpose: Keys uses SCAN and a cap where n8n sends KEYS; Set on a string with Expire is one `SET … EX`; a value that does not fit its key type (text that is not a JSON array for a list, not a JSON object for a hash) fails with the reason where n8n writes it character by character; Info keeps a value after its first colon whole and leaves a version like `7.2.4` as text.

Not verified here: behaviour against a real Redis server or a live n8n instance (the tests run against the in-process fake in `internal/redisclient/redistest`); the Playwright e2e suites; `make corpus-check` beyond what runs without the fetched corpus. Under continue-on-fail the runner calls the node once per item, so Info then answers once per item instead of once.

Remaining (not in this ticket's criteria): Redis Trigger, and the Redis agent-tool form (`n8n-nodes-base.redisTool`).

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (9):
  - `2f8ac914` — merge: Redis node and redis credential behind the outbound host guard (FEAT-t38djq)
  - `4abeffd3` — FEAT-t38djq: add the Redis node and the redis credential type
  - `ed2059db` — FEAT-t38djq: add a guarded Redis client
  - `a7c3ed34` — merge: Rename Keys and Compare Datasets nodes, importer reason table and legacy hints (FEAT-t38djq, FEAT-xzdn35)
  - `d5a202b5` — FEAT-xzdn35, FEAT-t38djq: record progress, tick the criteria that are met
  - `9d7d9b66` — FEAT-t38djq: regenerate the node catalogue, document the pair and cover it in the e2e matrix
  - `7c487863` — FEAT-t38djq: import Rename Keys and Compare Datasets, and say why server-local nodes are absent
  - `1a51be35` — FEAT-t38djq: add the Rename Keys and Compare Datasets nodes
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .dockerignore                     |    1 +
 .env.example                      |    8 +-
 .gitattributes                    |    1 +
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  125 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |   10 +
 .pine/MEMORY.md                   |    2 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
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
 ...
 1731 files changed, 290656 insertions(+), 8313 deletions(-)
```

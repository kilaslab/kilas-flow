---
id: FEAT-0f87fn
title: Store binary data behind the item contract
status: done
priority: high
labels:
    - nodes
    - waha
    - telegram
    - packs
deps:
    - FEAT-5s1w0t
parent: EPIC-m42s3g
phase: p3
created: "2026-09-05T05:04:07Z"
updated: "2026-09-05T10:07:53Z"
---

## Scope

KilasFlow's item contract already has a binary half, and nothing implements it. `workflow.BinaryRef` in `internal/workflow/document.go` is `{ID, FileName, MediaType, Size}` under a comment saying outright that payload storage is out of scope for the milestone, and `Item.Binary map[string]BinaryRef` sits beside `Item.JSON`. The entire lifecycle of that field today is two clone functions — `cloneItem` in `nodes/executors.go` and its twin in `internal/engine/runner.go` — copying a map that nothing ever fills. Nothing writes a ref, nothing reads a payload, and there is no store for one to live in.

The Code node is worse than empty: it actively discards. `nodes/code.go` hands the sandbox `runcode.Item{JSON: item.JSON}` and rebuilds the results as `workflow.Item{JSON: json}`, so any binary attached upstream is gone the moment an item passes through a Code node, with no error and no diagnostic.

Two features in this phase force the issue, and neither can be finished without it. WhatsApp media is the point of a WAHA integration — an image arrives, a workflow does something with it, a reply goes back — and the Telegram trigger's Download Images/Files option exists to pull a photo or document off an update. A workflow that can only carry JSON can carry a URL to a file, which means the file is fetched twice, is subject to whatever expiry the provider sets, and never survives into the execution record as evidence.

## Acceptance criteria

- [x] A binary store writes a payload and returns a reference, reads it back by reference, and refuses a read from a different tenant, proven by test.
- [x] Payloads are bounded by configuration and a write that would exceed the bound fails cleanly rather than filling the disk.
- [x] A binary payload never enters a workflow document, an execution record, an API response body or a log line; only the reference does.
- [x] Stored payloads are removed when their execution is removed, so a store cannot outgrow the executions it belongs to.
- [x] The Code node carries incoming binary references through to its output instead of dropping them, and a test that passes an item with a binary through a Code node asserts the reference survives.
- [x] The HTTP Request node stores a non-text response as a binary reference under the existing response-size bound, instead of forcing it through JSON or text decoding.
- [ ] WAHA's send-image and send-file operations and Telegram's Send Photo, Send Document and Get File all read and write through the store rather than holding payloads in item JSON. **Deferred to the node tickets** — neither node exists yet; the obligation is written into FEAT-bp0ytb and was already in FEAT-6vfn3s.
- [x] The editor shows an item's binary references as name, type and size, and never attempts to render the payload inline.

## Outcome

`internal/binary` holds the store: a `Store` interface (`Put`/`Get`/`DeleteExecution`), a `FileStore` rooted at a configured directory, and a `Scoped` adapter that is what an executor actually sees. Tenant and execution are part of the key rather than a filter, so a reference travelling in an execution record cannot be resolved from another tenant's scope — that is `TestScopedBindsTheExecutionAnExecutorSees`, and every path segment including the reference id is checked against the same pattern so none of them can become a traversal later.

The bound is enforced while reading, not from a declared length, and an oversized payload is removed rather than truncated: half a media file that reports success is worse than a refusal.

Two decisions worth keeping:

**`engine.Request.Binaries` is left nil when this server has no binary storage**, rather than boxing a nil store in the interface. That makes "can this server store a payload at all?" a question a node can ask. It matters because binary storage is off by default: the HTTP node's `autodetect` diverts a non-text response to the store when there is somewhere to divert it to, and otherwise decodes it exactly as it did before. Only an explicit `responseFormat: file` fails loudly. Without that distinction, this change would have broken every non-text HTTP response on every unconfigured server at once.

**Retention has one function to call.** Nothing in this codebase removes an execution row — workflow deletion is a soft delete that deliberately preserves execution evidence — so `engine.Service.DiscardBinaries(tenantID, executionID)` exists as the single call the pruner makes, and is a no-op when there is no store. FEAT-5fv8gf now carries that as an acceptance criterion rather than leaving a directory tree to reverse-engineer.

The Code node carries binary references **positionally** past the sandbox: user code sees JSON only, so a payload it never receives is one it cannot corrupt, and code that reshapes the batch has no attachment to inherit rather than being given the wrong one.

## Implementation Plan

Add `internal/binary` with a `Store` interface — put, get, delete by execution — and one filesystem-backed implementation rooted at a configured directory, keyed by tenant, execution and reference id. Do not put payloads in the internal database. Multi-megabyte WhatsApp media in SQLite rows would bloat the file this product ships as its default, and under the PostgreSQL tier it would land in a table inside a customer's own shared database, which is exactly the posture that phase is trying to keep narrow. A filesystem root is also the honest shape for the object-storage backend a hosted deployment will eventually want behind the same interface.

Thread the store through `engine.Request`, alongside the credential resolver and for the same reason: an executor must not reach into storage on its own, so the runtime stays the single place where tenant scoping is enforced. Then fix the two clone functions to copy references, fix the Code node's two conversion points, and only then touch the nodes that produce binaries.

Name the configuration section with one word. `internal/config`'s environment override maps the first underscore in a key to the section separator — the `OutboundHTTP` struct carries that warning in its own doc comment, which is why the section is `outbound` and not `outbound_http` — so a section called `binary_store` could never be set by an environment variable. Call it `binary`.

The trap is retention. A binary store with no deletion path is a disk-full incident with a delay fuse, and execution pruning does not exist yet anywhere in this codebase. Do not wait for it: give the store its own delete-by-execution call and wire it to whatever removes an execution today, so that when retention arrives it has one function to call rather than a directory tree to reverse-engineer.

The second trap is redaction. `internal/execution/redact.go` runs on every executions write and walks item JSON; a reference is metadata and must stay readable, so keep file names and media types out of the sensitive-key path, and keep payloads out of the record entirely rather than relying on redaction to hide them.

## References

- Roadmap plan, p3 section, entry V2-p3-8: `.pine/roadmap.md`.
- `internal/workflow/document.go` — `BinaryRef` and `Item`, with the comment declaring payload storage out of scope.
- `nodes/code.go` — `runcode.Item{JSON: item.JSON}` on the way in and `workflow.Item{JSON: json}` on the way out, the two points where binary is dropped.
- `nodes/executors.go` and `internal/engine/runner.go` — the two `cloneItem` implementations that copy `Item.Binary`.
- `internal/config/config.go` — `OutboundHTTP`'s doc comment on why a section name must be one word.
- `internal/safehttp/safehttp.go` — `Policy.ReadBody` and `MaxResponseBytes`, the bound a binary download has to respect.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `71f15dab` — chore(pine): open the V2 n8n-first epic

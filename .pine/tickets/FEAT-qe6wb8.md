---
id: FEAT-qe6wb8
title: Ship the WAHA node pack for both published versions
status: done
priority: high
labels:
    - nodes
    - waha
    - telegram
    - packs
deps:
    - FEAT-znm60y
parent: EPIC-m42s3g
phase: p3
created: "2026-09-05T05:01:00Z"
updated: "2026-09-05T10:48:18Z"
---

## Scope

Run the generator over WAHA's own MIT `openapi.json` and ship the result as a registered node pack, for both versions the n8n package publishes: `202409` and `202502`. This is the ticket where the whole native-first bet becomes visible — a customer's WAHA workflow finds a node with the same resources, the same operations and the same parameter names it was authored against, running in the Go binary with no npm package anywhere.

The pack needs a credential type it cannot have yet. WAHA authenticates with a base URL plus an `X-Api-Key` header, and `internal/credentials` is a closed package-level `map[string]Definition` holding exactly six types — `httpBasicAuth`, `httpHeaderAuth`, `httpBearerAuth`, `postgres`, `mysql`, `sqlite` — with an `Apply` switch that returns `credential type %q cannot authenticate an HTTP request` for anything else. `wahaApi` has to be registerable from outside that map, and the pack has to declare that it requires it. The editor side is closed too: `web/src/lib/workflow-editor/credentials.ts` maps node type to credential types in a hardcoded `BY_NODE_TYPE` table and `credentialTypesFor` returns `[]` for anything absent, so an unlisted node renders with no credential picker at all.

Two hidden defaults decide whether real templates work. The generator that produced the n8n package injects custom defaults that are not in the OpenAPI document: `session` defaults to `={{ $json.session }}` and `chatId` to `={{ $json.payload.from }}`. Official WAHA templates omit both parameters entirely and rely on those defaults, so a pack that treats absent as empty produces workflows that look correct, activate, and send nothing anywhere. Both defaults have to survive generation into KilasFlow's own explicit expression marker.

There is a live defect waiting for the `session` default in particular. `internal/execution/redact.go` lists `session`, `sessionid` and `sessiontoken` among its sensitive keys, and redaction runs at webhook ingest and on every executions write, with the runner rehydrating the trigger item from the redacted record — so `$json.session` resolves to `[redacted]` and every WAHA call goes to a session that does not exist. That is fixed elsewhere in the roadmap; this ticket owns the test that proves it stays fixed.

## Acceptance criteria

- [x] Both `202409` and `202502` are registered as distinct versions of one node type, generated from the vendored spec, and the operation count for each is recorded in the ticket evidence from the spec itself rather than assumed.
- [x] `resource` and `operation` option values are byte-identical to the values in the WAHA workflow JSON fixtures in the import corpus, checked by a test that reads the fixtures rather than a hand-copied list.
- [x] A `wahaApi` credential type exists with a base URL and an API key field, the key is secret and never returned after storage, and it is applied as the `X-Api-Key` header on every request the pack makes.
- [x] The credential's base URL supplies the routing base URL, and the credential's `AllowedDomains` scope is enforced on the resolved host exactly as it is for the HTTP Request node.
- [x] The `session` and `chatId` defaults are present on every operation that takes them, expressed in KilasFlow's explicit expression marker, and an end-to-end test proves `session` reaches the outbound request as the real session name and not `[redacted]`.
- [x] A send-text operation runs against a stub WAHA server through `safehttp` and the credential store, and the recorded execution shows the request and the response without the API key.
- [x] Regenerating both packs from the unchanged spec produces no diff.
- [x] The WAHA node renders on the canvas with a credential picker and its own icon rather than the fallback grey box.
- [x] The `operation` picker narrows to the chosen resource, through an internal options loader with `DependsOn: ["resource"]` — a pack holds one `operation` property, so without it the picker lists every operation in the pack.

## Outcome

Both versions ship, generated from the vendored MIT documents and registered as distinct versions of one node type. The counts are read from the specs by the test, not typed:

| Version | API | Operations in spec | Generated | Resources | Parameters |
| --- | --- | --- | --- | --- | --- |
| `202409` | WAHA 2024.9.2 | 98 | **97** | 12 | 43 |
| `202502` | WAHA 2025.2.5 | 124 | **123** | 13 | 64 |

Each version drops exactly one operation, and `REPORT-<version>.md` names it: `VersionController_get` and `ServerController_get` both reduce to the operation name `Get` inside the resource `Observability`, so the second is refused rather than overwriting the first.

**The claim the epic rests on, checked against real workflows.** `TestEveryResourceAndOperationInTheRealTemplatesExists` reads the 13 WAHA templates in the corpus, pulls the `resource` and `operation` strings out of all 23 WAHA nodes in them, and asserts every pair exists in a generated pack. All 23 match — `Chatting/Send Text`, `Auth/Get QR`, `Observability/Stop` and the rest — with no hand-copied list anywhere in the test. It skips cleanly when the corpus is not materialised.

**A defect the tests found.** A property's declared default that is *itself an expression* was never resolved. `expression.Resolve` only sees parameters the node actually carries, and a default lives on the definition — so `session` reached WAHA as the literal object `{"mode":"expression","value":"{{ $json.session }}"}`. Official templates omit `session` and `chatId` entirely and rely on those defaults, so every one of them would have failed. Defaults are now resolved in the interpreter, and a default that resolves to nothing is treated as an absent parameter rather than a null one: sending `null` to a service that documents a default is worse than sending nothing.

**Deviations from the plan, both deliberate:**

- The node type is `pack.waha`, not `kilasflow.waha`. `node.BuiltinPrefix` reserves that namespace for nodes compiled into this binary and refuses a pack that claims it — a supply-chain rule that postdates this ticket's plan. Recorded in `packs/waha/README.md`.
- The specs are read from `third_party/waha/`, not from a checkout outside the repository. FEAT-w9kqeg vendored them under their own MIT licence, and `internal/guardrails` forbids any build input under the read-only reference checkout, so generating from there was never available.

**The base URL is a non-secret credential field, on purpose.** The pack builds every request from `{{ $credentials.baseUrl }}`, and `$credentials` exposes non-secret fields only — marking it secret would leave the pack with no address to call. The API key is secret, is never returned after storage, and is applied as `X-Api-Key` by the shared credential path, so it reaches the request as a header and never enters an item, an execution record or a log line.

The `session` regression test is the one this ticket owed: `session` was on the redaction sensitive-key list while redaction runs at webhook ingest and on every executions write, so every WAHA call would have gone to a session named `[redacted]`. The test redacts a real envelope, proves a credential-shaped sibling key is still destroyed, and then proves the session reaches the stub server intact.

## Implementation Plan

Vendor nothing into this repository: the spec lives in the reference checkout beside the n8n one, and only the generated pack is committed. Two spec files, two manifests, two pack files, one node type registered at two versions — the registry keys on `{type, version}`, so both coexist without special handling once versions are wider than the current `int`.

Take the credential work in the order that keeps the tree green: open credential registration first, register `wahaApi`, teach `Apply` a header-with-fixed-name form (it is `httpHeaderAuth` with the name pinned to `X-Api-Key`, so reuse rather than duplicate the header path), then generate. The base URL is the piece with no precedent — no existing credential type carries one, and the routing interpreter needs it before it can build a URL. Expose it to routing as a non-secret credential field, never as part of the applied auth.

Decide the node type string deliberately and write the decision down. It must be a KilasFlow type, not `@devlikeapro/n8n-nodes-waha.WAHA`; the importer maps the foreign string onto it. Use `kilasflow.waha`, keeping the namespace rule the rest of the catalogue follows, and leave the original type visible in the import diagnostics rather than in the node type itself.

The trap is the version pair. The two specs are not additive — operations move and parameters change between `202409` and `202502` — so generate both independently and never derive one from the other. A workflow imported at `202409` must keep resolving against the `202409` definition for the life of the process, which is exactly what the registry's immutability rule already guarantees.

## References

- Roadmap plan, p3 section, entry V2-p3-3: `.pine/roadmap.md`.
- `github.com/devlikeapro/n8n-nodes-waha` (MIT), cloned outside this repository — `openapi.json` for both `202409` and `202502`.
- `internal/credentials/credentials.go` — the closed `definitions` map, `Field`, `Definition`, `Apply`'s switch, and `Record.AllowsHost`.
- `internal/execution/redact.go` — `session`, `sessionid` and `sessiontoken` on the sensitive-key list.
- `web/src/lib/workflow-editor/credentials.ts` — `BY_NODE_TYPE` and `credentialTypesFor`.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (2):
  - `f3cb58e9` — feat(nodepack): generate node packs from an OpenAPI document
  - `71f15dab` — chore(pine): open the V2 n8n-first epic

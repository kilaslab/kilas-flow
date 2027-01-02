---
id: FEAT-8r9n21
title: Interpret declarative node routing in Go
status: done
priority: high
labels:
    - nodes
    - waha
    - telegram
    - packs
deps:
    - FEAT-5s1w0t
    - FEAT-pd3p6x
    - FEAT-2f68r8
parent: EPIC-m42s3g
phase: p3
created: "2026-09-05T04:59:38Z"
updated: "2026-09-05T10:22:56Z"
---

## Scope

n8n has two ways to write a node. A programmatic node ships an `execute()` function; a declarative node ships only metadata — `requestDefaults` on the description, and a `routing` object on each property that says how that property becomes part of an HTTP request. `@devlikeapro/n8n-nodes-waha`'s action node is entirely the second kind: it has no `execute()` at all, just 124 OpenAPI-derived operations of `routing: {request: {…}}`. That is the single fact that makes WAHA reachable without a JavaScript runtime, and this ticket is the interpreter that cashes it in.

KilasFlow has no such interpreter today. Every outbound call is hand-written Go against fixed parameter keys: `nodes/http.go`'s `HTTPExecutor` reads `method`, `url`, `sendQuery`, `queryParameters`, `sendHeaders`, `headers`, `sendBody`, `bodyType`, `body`, `responseFormat`, `neverError` and `timeoutSeconds`, and nothing else in the process can describe a request from data. Adding a node therefore means adding Go, which does not scale to 124 operations and does not scale at all to a generated pack.

Implementing the routing model in Go is also what preserves the security posture a JavaScript sidecar would have thrown away. Every request this interpreter makes goes through `internal/safehttp` — `safehttp.NewClient(policy)` re-checks the resolved IP at dial time and on every redirect hop, and `Policy.ReadBody` bounds the response — and through the same credential path `HTTPExecutor.authenticate` uses: resolve via `engine.Request.Credentials.ResolveCredential`, check the declared credential type against `resolved.Type`, check the target host against `credentials.Record{AllowedDomains}.AllowsHost`, then `credentials.Apply`. Third-party JavaScript executing its own `fetch` could not have been held to any of that.

The subset to implement is the subset the generated packs and the Telegram node actually emit: `requestDefaults` (baseURL, headers, `url` suffix), `routing.request` (method, url, qs, body, headers), `routing.send` (property placement into body or query, dot notation, `type`, `value`), `routing.output.postReceive` (`rootProperty`, `setKeyValue`, `limit`) and offset pagination. n8n's `preSend`/`postReceive` function forms are JavaScript closures and have no representation here; a pack that needs one must fail at registration rather than at run time.

## Acceptance criteria

- [x] A node definition can carry request defaults and per-property routing metadata, and one shared executor runs any node so described with no node-specific Go code.
- [x] `routing.request` supports method, URL (including a baseURL from `requestDefaults` and placeholders resolved from the node's own parameters), query string, headers and body; `routing.send` places a parameter into body or query, honouring `property` in dot notation, `type` and a literal `value`.
- [x] `postReceive` supports `rootProperty`, `setKeyValue` and `limit`, and offset pagination walks pages until the page is short or a bound is reached; a `postReceive` or pagination type the interpreter does not implement is rejected when the pack is registered, never ignored at run time.
- [x] Every request the interpreter makes passes the `safehttp` policy: a routed node aimed at a loopback or private address fails with the policy's own error, proven by test.
- [x] A routed node authenticates only with a credential of the type its definition declares, and only when the target host is inside that credential's `AllowedDomains`; both refusals are proven by test.
- [x] A failing routed call reports the node name, the resource and operation values in effect, and the HTTP status, so the error names what a user can actually change.
- [x] Response items are produced deterministically: one item per element of the extracted root property, or one item for a non-array response, with binary responses deferred to the binary-store ticket rather than silently discarded.

## Outcome

`internal/routing` is the interpreter. `Registry` holds a `Node` — request defaults, per-property routing, per-option routing — keyed by `{type, version}`; `Executor` runs any node so described, and there is no node-specific Go anywhere in the path.

**The metadata does not live on `node.Definition`.** That type is served by the node-types API and is a published contract; a `routing` field would put a node's outbound URLs, header names and credential template references into a JSON body handed to every browser that opens the editor, to describe something the editor has no use for. A pack ships two things that travel together instead: a definition, which is what the editor sees, and a routing description, which is what the interpreter sees. The decision is written into the package doc.

**Visibility is read from the definition rather than copied.** The interpreter walks `definition.Parameters` in declaration order and skips anything `property.VisibleProperty` says is hidden. A node keeps the parameters of every resource it has ever been set to, so without that check a node switched from Message to Chat would still send the message body it no longer shows. Copying the rule into routing metadata would have produced a second copy that disagrees with the editor's about whether a field exists.

**Two loops, kept apart.** A declarative node runs once per item and pagination walks pages inside that run. `TestOffsetPaginationWalksPagesPerInputItem` asserts the offsets are `0,2,0,2` — the offset resets for the second input item — because the failure mode here is one list silently counted twice.

**The expression dialect took the second option in the plan.** Routing templates are resolved by `internal/expression` with three extra roots — `$parameter`, `$value` and `$credentials` — rather than by a second private evaluator. A second evaluator over tenant-authored data would have been a second attack surface that drifted from the first within a release. The roots are gated on `AllowRouting` and absent from `Roots()`, so the editor never offers them; a user-authored expression that names one gets an error saying where it is valid. `$credentials` is filled from `credentials.Split`, so it carries the credential type's non-secret fields only, and a type this build does not know yields nothing rather than everything.

Two defects the tests caught while writing them. The effective request's method, base URL and URL were never template-resolved, so `/api/chats/{{ $parameter.chatId }}/messages` was sent literally — fixed, and templates are resolved only on the pack's own strings, never on a value a `routing.send` already placed, because re-evaluating the user's own message text would turn a message containing `{{` into a parse error or into an expression. And the policy is checked before the dial as well as at it: `TestTheURLIsCheckedBeforeTheServerIsContacted` asserts the server is never contacted.

The credential-and-host-scope check moved out of `nodes/http.go` into `engine.Request.Authenticate`, with `ResolveNodeCredential` split off because the interpreter needs the record before it has a request to authenticate — a routing template may read `$credentials.baseUrl`, which decides what URL is built at all. `engine.Request.ExpressionContext` moved for the same reason: one context builder, so a `{{ }}` in an HTTP URL and one in a pack's routing template see the same data.

Deferred deliberately: `postReceive: binaryData`. It is refused at registration, so a pack that needs it fails to load rather than losing bytes at run time. Wiring it to the binary store belongs with the pack generator in FEAT-znm60y, where the metadata that needs it is produced.

## Implementation Plan

Put the model in a new package — `internal/routing` — holding the metadata types and the interpreter, and add a `RoutingExecutorID` registered in `nodes/executors.go`'s `RegisterExecutors` map alongside `HTTPExecutorID`. Keep the metadata types plain data with JSON tags: a generated pack is data on disk, and the same types must survive a round trip through it. Do not put routing metadata on `node.Definition` itself yet if that forces an API change you do not want in this ticket — the executor can read it from a pack-side table keyed by `{type, version}` — but decide once and write the decision into the package doc.

Build the interpreter in the order a request is built: resolve the effective request (defaults merged with `routing.request`), then apply every property's `routing.send`, then execute through `safehttp`, then run `postReceive` over the decoded response, then paginate. Lift the credential block out of `nodes/http.go:299` (`HTTPExecutor.authenticate`) into a shared helper both executors call, rather than copying it — a second copy of that check is a second place for the host-scope test to be forgotten.

The trap is the expression dialect. n8n's routing metadata is full of strings like `={{ $parameter["chatId"] }}` and `={{ $credentials.baseUrl }}`; KilasFlow marks an expression explicitly as `{"mode":"expression","value":"…"}` and its grammar (`internal/expression`) is data access only, over the roots `$json`, `$input`, `$node`, `$env`, `$execution` and `$itemIndex` — there is no `$parameter` and no `$credentials`. Two options: teach the interpreter a second, private evaluator for routing templates, or translate routing strings into KilasFlow's marker at pack-generation time and add `$parameter` and `$credentials` roots to `expression.Context`. Take the second. A second evaluator is a second attack surface over tenant-authored data and would drift from the first within a release; adding two roots to the one evaluator keeps the "parameters can never become code" property that `TestEvaluateRejectsAnythingThatIsNotDataAccess` guards. `$credentials` must expose non-secret fields only — a base URL, never a token — and the test that proves it belongs in this ticket.

The second trap is quieter: a declarative node runs once per item, so an operation with pagination produces items per input item, and the interpreter must keep the two loops distinct or a two-item input silently doubles a paginated list.

## References

- Roadmap plan, p3 section, entry V2-p3-1: `.pine/roadmap.md`.
- n8n 2.34.0 reference checkout, `packages/workflow/src/Interfaces.ts`: `INodePropertyRouting`, `INodeRequestSend`, `INodeRequestOutput`, `PostReceiveAction` and its `IPostReceiveRootProperty` / `IPostReceiveSetKeyValue` / `IPostReceiveLimit` variants, `IN8nRequestOperations` with `IN8nRequestOperationPaginationOffset`, and `requestDefaults` on the node description.
- `nodes/http.go` — the hand-written executor this generalises, and `authenticate` at line 299 for the credential and host-scope path.
- `internal/safehttp/safehttp.go` — `Policy`, `NewClient`, `CheckURL`, `CheckAddress`, `ReadBody`.
- `internal/expression/expression.go` — `Context` and the roots it currently exposes.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `71f15dab` — chore(pine): open the V2 n8n-first epic

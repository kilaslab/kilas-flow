---
id: LRN-fg039w
scope: ticket
ticket: FEAT-7t0xks
source_agent: claude
created: "2026-12-14T17:18:00Z"
---

huma v2 (schema.go getFields) skips an embedded struct whose type is unexported, so its fields vanish from the request schema, and every request then fails 422 "unexpected property" on each of them. The handler compiles, and unit tests that call the handler directly still pass. Embed only exported types in a huma body: workflowDocumentInput became WorkflowDocumentInput (its schema name was already that, so the OpenAPI did not change) for WorkflowCreateInput. Only an API-level test through the router catches it.

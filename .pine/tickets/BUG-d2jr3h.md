---
id: BUG-d2jr3h
title: HTTP Request sends another request when an expression finds nothing
status: done
priority: medium
created: "2027-01-01T17:22:43Z"
updated: "2027-01-01T17:25:49Z"
---

# Description

HTTP Request sent another request than the one its author wrote, and the run succeeded:

- Method as an expression that finds nothing: a GET went out.
- JSON query as an expression that finds nothing: the request went out without it, such as a DELETE without the filter that says what to delete.
- JSON or form body as an expression that finds nothing: an empty body.
- Request timeout as an expression that gives a negative number or a text: ignored.
- A form body written as JSON rounded a number of more than 16 digits, such as a chat ID.

The error of one item among several named neither the item nor that the requests before it had gone out, though Retry on fail sends those again.

Separately, a fixed timeout of 0 or less is refused since this release. It was refused at run time too, so a workflow active since 0.1.0 with one failed every run after the upgrade.

# Expected

The item fails and names the field; nothing is sent. The error says which item, and that earlier ones were sent. An active workflow with an unusable timeout runs on as before; saving or activating it is refused.

# Acceptance Criteria
- [x] Failing tests first: `TestHTTPRequestIsNotSentWithoutWhatAnExpressionWasToGive`, `TestHTTPRequestFormBodyKeepsTheDigitsOfALongNumber`, `TestHTTPRequestErrorSaysWhichItemAndWhatWasSent`, `TestHTTPRequestCompilerValidationRejectsBadFixedConfiguration`
- [x] Steps saved before 0.2.0 still send an empty body and ignore such a timeout; the method and the query fail there too

# Related Files
- nodes/http.go
- nodes/http_body_options.go
- docs/src/content/docs/concepts/execution-model.md
- docs/src/content/docs/operate/upgrades.md

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `6a0e7e7c` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `fa78fd69` — fix(nodes): HTTP Request does not send another request than the one written
- Files changed (base → working tree):

```
 .pine/tickets/BUG-9habkc.md                       |  61 ++++++++++++
 .pine/tickets/BUG-b35f4f.md                       |  56 +++++++++++
 .pine/tickets/BUG-kv7ysg.md                       |  59 ++++++++++++
 docs/src/content/docs/concepts/execution-model.md |   4 +
 docs/src/content/docs/operate/upgrades.md         |   2 +
 internal/credentials/credentials_test.go          |  14 +++
 internal/credentials/registry.go                  |   4 +-
 internal/routing/executor.go                      |   2 +-
 internal/safehttp/path.go                         |  31 +++++-
 internal/webhook/endpoint_idempotency.go          |   3 +-
 internal/webhook/shape.go                         |  35 ++++---
 internal/webhook/shape_test.go                    |  34 +++++++
 internal/webhook/webhook.go                       |  21 +----
 nodes/http.go                                     | 109 +++++++++++++++++++---
 nodes/http_body_options.go                        |  35 +++++++
 nodes/http_body_options_test.go                   |  70 ++++++++++++++
 nodes/http_decode_test.go                         |  23 +++++
 nodes/http_error_test.go                          |  29 ++++++
 nodes/http_test.go                                | 103 +++++++++++++++++++-
 19 files changed, 643 insertions(+), 52 deletions(-)
```

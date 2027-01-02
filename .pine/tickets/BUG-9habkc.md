---
id: BUG-9habkc
title: A query or form part with a semicolon or a lone percent sign is lost
status: done
priority: medium
created: "2027-01-01T17:22:43Z"
updated: "2027-01-01T17:23:00Z"
---

# Description

A query string or an URL-encoded form with a `;` or a lone `%` in one part lost that part without a word, because `net/url` leaves it out.

- Webhook and API Endpoint: `?note=beef;salt&qty=2` reached the workflow as `{"qty":"2"}`.
- A form body with such a part arrived as one text, so `$json.body.note` was empty.
- HTTP Request and every credential that goes into the query: `?ids=1;2` in the URL was not sent once Send query parameters was on or the credential was attached.

# Expected

Every part arrives and is sent. A `;` is text, as it is in a browser.

# Acceptance Criteria
- [x] Failing tests first: `TestEveryBodyTypeN8NAcceptsIsDecoded`, `TestHTTPRequestKeepsTheQueryOfItsURL`, `TestQueryAuthPlacesItsParameter`
- [x] JSON sent with a form's content type is still read as JSON

# Related Files
- internal/safehttp/path.go
- internal/webhook/shape.go
- internal/webhook/webhook.go
- internal/credentials/registry.go
- nodes/http.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `6a0e7e7c` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `53d02528` — fix(webhook): a query, a form and an XML body arrive whole
- Files changed (base → working tree):

```
 .pine/tickets/BUG-b35f4f.md                       |  54 ++++++++++++
 docs/src/content/docs/concepts/execution-model.md |   4 +
 docs/src/content/docs/operate/upgrades.md         |   2 +
 internal/credentials/credentials_test.go          |  14 +++
 internal/credentials/registry.go                  |   4 +-
 internal/routing/executor.go                      |   2 +-
 internal/safehttp/path.go                         |  31 ++++++-
 internal/webhook/endpoint_idempotency.go          |   3 +-
 internal/webhook/shape.go                         |  35 +++++---
 internal/webhook/shape_test.go                    |  34 +++++++
 internal/webhook/webhook.go                       |  21 +----
 nodes/http.go                                     |  78 +++++++++++++---
 nodes/http_body_options.go                        |  70 +++++++++++++++
 nodes/http_body_options_test.go                   |  70 +++++++++++++++
 nodes/http_decode_test.go                         |  23 +++++
 nodes/http_error_test.go                          |  29 ++++++
 nodes/http_test.go                                | 103 +++++++++++++++++++++-
 17 files changed, 525 insertions(+), 52 deletions(-)
```

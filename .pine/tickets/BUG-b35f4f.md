---
id: BUG-b35f4f
title: An XML body in another character set or with text before a child loses data
status: done
priority: medium
created: "2027-01-01T17:22:43Z"
updated: "2027-01-01T17:23:24Z"
---

# Description

Two losses in an XML body of a Webhook or API Endpoint:

- One that declares a character set other than UTF-8 was not decoded at all: it arrived as text, or as base64 if it held a letter outside ASCII.
- Text before a child element was dropped: of `<p>Pay <b>7</b> now</p>` only `now` was left.

# Expected

The body is an object in both cases, with all of its text under `_`.

# Acceptance Criteria
- [x] Failing test first: `TestEveryBodyTypeN8NAcceptsIsDecoded`

# Related Files
- internal/webhook/shape.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `6a0e7e7c` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `5fd5e0e3` — fix(webhook): a query, a form and an XML body arrive whole
- Files changed (base → working tree):

```
 .pine/tickets/BUG-9habkc.md                       |  61 +++++++++++++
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
 nodes/http.go                                     |  81 ++++++++++++++---
 nodes/http_body_options.go                        |  67 ++++++++++++++
 nodes/http_body_options_test.go                   |  70 +++++++++++++++
 nodes/http_decode_test.go                         |  23 +++++
 nodes/http_error_test.go                          |  29 ++++++
 nodes/http_test.go                                | 103 +++++++++++++++++++++-
 18 files changed, 586 insertions(+), 52 deletions(-)
```

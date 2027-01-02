---
id: BUG-kv7ysg
title: HTTP Request loses packed, non-UTF-8 and repeated parts of an answer
status: done
priority: medium
created: "2027-01-01T17:22:43Z"
updated: "2027-01-01T17:25:40Z"
---

# Description

Three ways HTTP Request lost part of an answer while the run succeeded:

- With an `Accept-Encoding` header, which comes along when headers are copied from a browser or a curl command, the packed bytes of the answer became the item.
- A text or JSON answer in ISO-8859-1, Windows-1252, Shift JIS or UTF-16 had one broken sign for each letter outside ASCII.
- With Include response headers and status, only the first `Set-Cookie` was kept, so a log in that sets two cookies lost one. n8n gives a list there, so `headers['set-cookie'][0]` in an imported workflow read one letter.

# Expected

The answer is unpacked and in UTF-8. `set-cookie` is a list and other repeated headers are joined, except in steps saved before 0.2.0.

# Acceptance Criteria
- [x] Failing tests first: `TestHTTPRequestUnpacksAnAnswerThatAHeaderAskedToPack`, `TestHTTPResponseTextIsReadInItsCharacterSet`, `TestHTTPRequestFullResponseMatchesN8NEnvelope`
- [x] An answer that is UTF-8 although its header says otherwise stays as it is

# Related Files
- nodes/http.go
- nodes/http_body_options.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `6a0e7e7c` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `3b376c18` — fix(nodes): HTTP Request reads packed answers, other character sets and every cookie
- Files changed (base → working tree):

```
 .pine/tickets/BUG-9habkc.md                       |  61 ++++++++++++
 .pine/tickets/BUG-b35f4f.md                       |  56 +++++++++++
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
 18 files changed, 584 insertions(+), 52 deletions(-)
```

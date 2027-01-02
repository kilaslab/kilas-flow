---
id: BUG-v1e76j
title: HTTP Request leaves out a Host header without a word
status: done
priority: medium
created: "2027-01-01T17:59:27Z"
updated: "2027-01-01T17:59:28Z"
---

# Description

A `Host` header in HTTP Request is never sent: a request names the host of its URL. One that named another host was saved and left out without a word, so the site at the URL answered in place of the one meant.

# Expected

A new step fails and says to put the host into the URL. The same host as the URL's, as headers copied from a browser have it, is fine. Steps saved before 0.2.0 go on as they did.

# Acceptance Criteria
- [x] Failing test first: `TestHTTPRequestUnpacksAnAnswerThatAHeaderAskedToPack`, which checks the headers that come along from a browser

# Related Files
- nodes/http.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `e8e41250` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `93613a19` — fix(nodes): HTTP Request says that it cannot send another Host
- Files changed (base → working tree):

```
 nodes/http.go      |  6 ++++++
 nodes/http_test.go | 12 ++++++++++++
 2 files changed, 18 insertions(+)
```

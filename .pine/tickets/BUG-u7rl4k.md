---
id: BUG-u7rl4k
title: URL and URLSearchParams in a Code node work as in Node.js
status: done
priority: high
labels:
    - code-node
    - js-runtime
created: "2026-12-26T20:15:00Z"
updated: "2026-12-26T21:00:00Z"
---

# Description

The URL and URLSearchParams of the default engine came from goja_nodejs, over Go's net/url, which reads addresses by other rules. Of 600 ordinary addresses made at random, 526 came out differently than in Node 22. What a user meets:

- `url.searchParams.append(…)` and then `url.href` lost the whole query.
- `new URL('users', 'https://a.test/api/v1/')` was `https://a.test/users`.
- A `+` in a value was written as `+`, which is a space to whoever reads it: a phone number lost its plus sign.
- `/files/a%2Fb` became `/files/a/b`, another file.
- `url.origin` had no port, `url.password` was not encoded, and `searchParams.forEach` gave the name before the value.
- `new URL('https://a.test/100%')` failed.

`internal/jsrun/url.go` is a parser written from the WHATWG standard, and `js/modules/url.js` the two classes over it. goja_nodejs is used for Buffer alone. On the Node.js engine nothing changes: it has Node's own.

# Acceptance Criteria
- [x] Addresses, relative ones, their parts and their changes give what Node 22 gives, on both engines: `internal/jsrun/url_test.go`
- [x] What code can reach is as before: `TestTheScriptSurfaceIsTheReviewedOne`
- [x] A long address or host is read in bounded time: `TestALongAddressIsReadInOneGo`

# Notes

- Of 6,000 ordinary random cases 18 still differ: `new URL('', base)` keeps the lone `?` at the end of a base, as the standard says, and Node drops it.
- One `new URL()` takes about 11 µs instead of 4, one with a changed query about 33 instead of 6, and `new URLSearchParams(…).toString()` about 18 instead of 5.

# Related Files
internal/jsrun/url.go, internal/jsrun/js/modules/url.js, internal/jsrun/engine_nodejs.go, internal/jsrun/engine.go

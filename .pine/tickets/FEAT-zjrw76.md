---
id: FEAT-zjrw76
title: 'JS Code runtime P3: Luxon, IntlLite, require allowlist, crypto, Buffer and web-API shims'
status: done
priority: high
labels:
    - code-node
    - javascript
deps:
    - FEAT-yxhgeh
parent: EPIC-tjnr1z
phase: p3
created: "2026-09-23T01:33:22Z"
updated: "2026-09-23T07:51:41Z"
---

# Description

The libraries and shims that real Code nodes use: Buffer is in 3.6% of them, toLocale*/Intl in about 3%, Luxon in 1.7%.

Child of EPIC-tjnr1z. The full design, including the code shapes, file layout and rationale, is in the epic's *Plan → Phase 3* section. Read it before starting.

# Acceptance Criteria
- [ ] Luxon loads from a precompiled Program, with `DateTime` defaulting to the workflow timezone; every spike Luxon probe plus the DST cases match the committed Node goldens
- [ ] `Intl.DateTimeFormat` (en-US) and `Intl.NumberFormat` (any CLDR locale via x/text); a non-English date locale is a named error, never English output
- [ ] `require()` has an allowlist (crypto, luxon, lodash, util subset); `fs` and other modules are refused with the `unsupportedScript` sentence
- [ ] The crypto subset (hash, hmac, random*, pbkdf2/scrypt, AES CBC/CTR/GCM), `Buffer`, `TextEncoder`/`TextDecoder`, `atob`/`btoa`, `URL`, `structuredClone`, `Object.groupBy` and timers pass their golden tests. CI never runs Node

# Implementation Plan

See EPIC-tjnr1z, *Plan → Phase 3*.

# Notes

# Related Files

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-09-23.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (11):
  - `aefa4ff6` — FEAT-zjrw76: a constructor that calls RegExp() plainly gets a regular expression, so Luxon's DateTime.fromFormat works
  - `2c9dd164` — merge: FEAT-zjrw76 Intl, locale formatting and Luxon lane
  - `3a051e1c` — merge: FEAT-zjrw76 crypto lane (Node's crypto, done by Go)
  - `244a7707` — FEAT-zjrw76: the replaced locale methods keep the name, length and attributes of the built-ins they replace
  - `4371a542` — FEAT-zjrw76: BigInts format exactly however long, and a long numeric string reaches infinity as in Node rather than NaN
  - `3d472e77` — FEAT-zjrw76: Code-node JavaScript gets Intl, locale-aware formatting and Luxon, held to recorded Node 24 goldens
  - `68192e04` — FEAT-zjrw76: Node's crypto for Code-node JavaScript, done by Go
  - `e64136e1` — FEAT-zjrw76: Buffer with every Node encoding, WHATWG URL, the web globals and timers
  - `9c9ca6de` — FEAT-zjrw76: the byte encodings Node names, as natives for Buffer and crypto
  - `f2632a3d` — FEAT-zjrw76: the runtime's own modules, require's allowlist, and libraries that leave no global
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced

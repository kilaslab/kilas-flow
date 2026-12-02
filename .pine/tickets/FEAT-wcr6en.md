---
id: FEAT-wcr6en
title: 'Typed credential inputs: options selects, number fields, multi-line JSON editor'
status: done
priority: medium
labels:
    - credentials
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:34:44Z"
updated: "2026-12-02T17:32:16Z"
---

# Description

JWT key type and algorithm, and Postgres SSL mode, are free text. HTTP Custom Auth JSON is a single-line password box. BUG-esb9sh proposed the fix, and it still reproduces.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-ops; finding ids: OPS-15). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** Credential properties use options dropdowns (JWT Key Type and Algorithm, Postgres SSL), number inputs (port) and a multi-line JSON editor for Custom Auth.

# Steps to Reproduce

1. New credential → JWT Auth. 2. Switch to PostgreSQL. 3. Switch to HTTP Custom Auth.

# Expected

Select, number and textarea or code inputs driven by field metadata.

# Actual

JWT "Key Type" (default "passphrase") and "Algorithm" (default "HS256") are plain text boxes. Postgres "SSL mode" is free text described as "disable, require, verify-ca, or verify-full". HTTP Custom Auth's JSON is `<input type=password>`: one masked line, so you can't check the JSON you're typing. GET /credential-types has no kind, options or multiline metadata to drive better inputs.

# Acceptance Criteria
- [x] Credential field definitions carry `kind` (string, number, options, json, multiline) and `options`
- [x] The credential form renders selects, number inputs and a JSON editor accordingly

# Implementation Plan

Add `kind` (string|number|options|json|multiline) and `options` to credential field definitions and render them in credentials/+page.svelte.

# Notes

Related tickets: BUG-esb9sh

## Progress 2026-12-03 (branch work-credential-form)

- `GET /credential-types` fields carry `kind` (`string`, `number`, `boolean`, `options`, `json`, `multiline`) and `options`, read from the property language the types already use (`credentials.Type.Fields`), so a node pack's fields get them too. `boolean` is a sixth kind beyond the five listed: SMTP, IMAP and Redis already declared boolean fields.
- Built-in types retyped: ports and the Redis database number are numbers; Postgres `sslMode` and MySQL `tls` are options; HTTP Custom Auth `json` is JSON; the JWT public key is multi-line. Values are still strings at rest: sqlnode and the dial tests parse them as before.
- The form (`credential-field.svelte`) renders a select, number input, switch, the CodeMirror JSON editor (loaded on demand) or a text area. A stored value an options list does not name is kept as "(saved value)". A required field left empty and JSON that does not parse are named under the field.
- Not done, outside the criteria: the catalogue does not carry `visibleWhen`, so the JWT form still shows Secret, Public Key and Private Key whatever the key type. The JWT private key stays a masked single line (it is a secret; a multi-line box cannot mask it). Option membership is not enforced on save.

Related (from the audit): BUG-esb9sh (done). Its suggested fix called for "field kind/options/placeholder metadata and … typed inputs (e.g. an SSL mode select, number for port)"; this still reproduces.

# Related Files

agents/ux-ops/55-cred-jwt-freetext.png, agents/ux-ops/56-cred-custom-json.png; GET /api/v1/credential-types.

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (3):
  - `34e4bc6a` — merge: typed credential inputs, OAuth redirect URL and connected state (FEAT-wcr6en, FEAT-fqmh01)
  - `680841c9` — FEAT-wcr6en, FEAT-fqmh01: typed credential inputs, OAuth redirect URL and connected state
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .dockerignore                     |    1 +
 .env.example                      |    8 +-
 .gitattributes                    |    1 +
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  125 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |   10 +
 .pine/MEMORY.md                   |    5 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    7 +-
 .pine/memory/testing.md           |    4 +-
 .pine/memory/web-editor.md        |    7 +-
 .pine/roadmap.md                  |    8 +-
 .pine/tickets/BUG-0592hz.md       |   62 ++
 .pine/tickets/BUG-0bzsa1.md       |  464 +++++++++++++++
 .pine/tickets/BUG-0grt9g.md       |  427 +++++++++++++
 .pine/tickets/BUG-0xv7bg.md       |   68 +++
 .pine/tickets/BUG-14gp8r.md       |  198 +++++++
 .pine/tickets/BUG-15st2k.md       |  198 +++++++
 .pine/tickets/BUG-1vh6k6.md       |   51 ++
 .pine/tickets/BUG-2d1pdx.md       |   49 ++
 .pine/tickets/BUG-2eryxn.md       |   95 +++
 .pine/tickets/BUG-2mes2k.md       |   83 +++
 .pine/tickets/BUG-2n4rfz.md       |   58 ++
 .pine/tickets/BUG-2vcwjf.md       |  126 ++++
 .pine/tickets/BUG-2xrz6c.md       |   51 ++
 .pine/tickets/BUG-2z8geh.md       |  136 +++++
 .pine/tickets/BUG-3k12ky.md       |  187 ++++++
 .pine/tickets/BUG-3mem9s.md       |  105 ++++
 .pine/tickets/BUG-3qxx0j.md       |   70 +++
 .pine/tickets/BUG-46g75c.md       |  219 +++++++
 .pine/tickets/BUG-49vf3j.md       |  428 ++++++++++++++
 .pine/tickets/BUG-4ch186.md       |   85 +++
 .pine/tickets/BUG-548bk9.md       |  179 ++++++
 .pine/tickets/BUG-56qqgx.md       |   88 +++
 .pine/tickets/BUG-5bgx5c.md       |   81 +++
 .pine/tickets/BUG-5dn8hr.md       |   39 ++
 .pine/tickets/BUG-5fhcx7.md       |   50 ++
 .pine/tickets/BUG-5xkexq.md       |   63 ++
 .pine/tickets/BUG-605n21.md       |  154 +++++
 .pine/tickets/BUG-66fhea.md       |  112 ++++
 .pine/tickets/BUG-6d6wbg.md       |  115 ++++
 .pine/tickets/BUG-6gkd12.md       | 1183 +++++++++++++++++++++++++++++++++++++
 .pine/tickets/BUG-719gaz.md       |  117 ++++
 .pine/tickets/BUG-745mh2.md       |   60 ++
 .pine/tickets/BUG-8xz9t1.md       |  511 ++++++++++++++++
 ...
 1776 files changed, 302947 insertions(+), 8764 deletions(-)
```

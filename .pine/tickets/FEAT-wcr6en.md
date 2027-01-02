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

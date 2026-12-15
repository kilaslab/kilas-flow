---
id: FEAT-4e376e
title: Multi-page n8n Form node and Wait-for-form with custom fields
status: done
priority: medium
labels:
    - n8n
    - parity
    - forms
parent: EPIC-8rbys7
created: "2026-09-23T01:17:55Z"
updated: "2026-12-15T06:39:51Z"
---

# Description

`n8n-nodes-base.form` appears in 38 templates and is the #7 unlock. Today a Wait-for-form resumes only on the approval page.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-17). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** `n8n-nodes-base.form` appears in 38 templates (3.8%). It adds pages after a Form Trigger ("Next Form Page") and a "Form Ending" page; per the n8n docs, it "create[s] user-facing forms with multiple steps". The Wait node's `resume: form` shows a custom form.

# Steps to Reproduce

1. Import Manual → n8n Form, using template 2878 (`formFields`, `options`).
2. Import a Wait with `resume: form`.

# Expected

The form trigger continues into subsequent pages and an ending page within one execution, and a Wait `form` renders the fields it declares.

# Actual

- The Form node becomes a blocking placeholder and is the #7 unlock (+15 templates).
- The Wait imports with the lossy note "n8n's form wait resumes on a form the workflow defines; this server resumes on its approval page, where the run is approved or denied. Any fields the n8n form collected are not part of that page."

# Acceptance Criteria
- [x] A Form Trigger continues into Next Form Page and Form Ending pages within one execution
- [x] Wait `resume: form` renders the declared fields and passes the submission on as items
- [x] Template 2878 imports with no blocking issue

# Implementation Plan

Reuse the durable Wait/resume machinery (FEAT-rj17xj) to serve a `kilasflow.form` page per node, keyed by the execution's resume token, plus a completion/ending page type.

# Notes

Related tickets: FEAT-rj17xj

Related (from the audit): none (FEAT-rj17xj done, approval page only)

# Progress (2026-12-15)

- `kilasflow.form` (nodes/form.go) is n8n's Form node: `operation` page or
  completion, `defineForm` fields or JSON, the trigger's field rows, page
  options (`formTitle`, `formDescription`, `buttonLabel`,
  `appendAttribution`) and the ending's `respondWith` text, redirect or
  showText with `completionTitle`, `completionMessage`, `redirectUrl` and
  `responseText`. A page suspends as a `form` wait carrying the page it
  rendered (stored in the checkpoint, no migration); an ending is a
  five-minute timer that is shown once and then passes the run through.
- Pages are served at `/form-waiting/{token}` (internal/webhook/form_waiting.go)
  with the wait's own single-use token, also `$execution.resumeFormUrl`. A
  submission resumes the run and 303s to the next page; the trigger's own POST
  does the same when the workflow has Form pages. A token of any other kind of
  wait reads as 404, a spent page follows to where the run is, an embed
  session is refused.
- Security decisions: Custom HTML fields are rendered as text only (tags
  stripped, script and style contents dropped, then escaped), because a hosted
  page runs on the instance's own origin; custom CSS is dropped; a redirect
  ending follows only an absolute http(s) URL; `returnBinary` is refused.
- Wait `resume: form` with fields serves that form and outputs the
  submission; with no fields it keeps the approval page.
- Template 2878: a hand-authored fixture of its shape
  (internal/interop/n8n/testdata/n8n_form_multipage_2878.json) imports with no
  blocking issue, exports back, and runs end to end over HTTP
  (internal/webhook/form_pages_test.go). `KILASFLOW_TEST_FORM_TEMPLATE` runs
  the import check against the real template when pointed at it.

# Related Files

`probes/n8n_Form_page.json`, `internal/interop/n8n/parameters.go:3051-3060`

# Attachments

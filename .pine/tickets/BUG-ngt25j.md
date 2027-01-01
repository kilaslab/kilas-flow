---
id: BUG-ngt25j
title: 'Code node and sticky content use a single-line input: Enter does nothing, pasted multi-line code collapses'
status: done
priority: high
labels:
    - editor
    - code-node
    - ndv
parent: EPIC-8rbys7
created: "2026-09-23T01:48:14Z"
updated: "2026-09-25T11:23:00Z"
---

# Description

The Go Code node cannot be written in the editor at all: pasted multi-line code becomes one line that fails to compile. This also blocks the JS runtime epic's usability.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-editor; finding ids: UXE-2). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** The Code node opens a full multi-line code editor with line numbers, syntax highlighting and completions.

# Steps to Reproduce

1. Add a Code node and open it. 2. Paste `out := []Item{}\nfor _, it := range items {\n\tout = append(out, it)\n}\nreturn out, nil` into "Go code", or press Enter to start a new line. 3. Save and Execute.

# Expected

A multi-line code editor (at least a monospace textarea) for code parameters and sticky content.

# Actual

The field is `<input type=text>` (28 px high). The paste becomes `out := []Item{} for _, it := range items { \tout = append(out, it) } return out, nil`, and Enter inserts nothing. The run fails: `node "Code": code did not compile: ... ./main.go:32:17: syntax error: unexpected keyword for at end of statement`. The Sticky Note "Content" field has the same problem, so notes cannot be multi-line markdown from the editor.

# Acceptance Criteria
- [x] Code parameters use a multi-line code editor with monospace font, indentation and line numbers (at minimum a textarea)
- [x] Sticky note content is multi-line
- [x] Pasting multi-line code preserves the newlines, and a pasted Go body compiles

# Implementation Plan

Declare `typeOptions.rows` (or an `editor: code` hint) on nodes/code.go `code` and annotation.go `content`, and render a CodeMirror editor for code kinds. As a stopgap, render any string property whose key is code/content as a textarea.

# Notes

Related (from the audit): none

## Fix (2026-09-25)

- `property.TypeOptions` gained `editor: "code"` + `editorLanguage` (javaScript | go | python | json), checked by `property.ValidateEditor` at registration (a language without the editor, an unknown editor or language, or a code editor on a non-string field is refused). Packs get it too: their `typeOptions` decode into the same struct; documented in reference/node-packs.md.
- Declared on `kilasflow.code` `code` (go), `kilasflow.jsCode` `jsCode`, `kilasflow.foreignCode` `jsCode`/`pythonCode`, and the Sort `code` comparator. Sticky note `content` declares `rows: 6` (a textarea: it is markdown, not code).
- Web: CodeMirror 6 (`@codemirror/*`, MIT). `web/src/lib/workflow-editor/code-editor.ts` builds the extensions (line numbers, history, Tab/Enter indentation — a tab for Go, two spaces otherwise — bracket matching and closing, highlighting from new `--code-*` tokens in both palettes, completion of the Code node's runtime roots and upstream `$('Name')`, never a root the runtime refuses). `code-editor.svelte` keeps the view and the prop in step without echoing the sync back as an edit. `property-field.svelte` renders it for a code field, with no expression toggle and the label as the surface's aria-label.
- Found on the way: the editor's `onPaste` took any workflow JSON pasted anywhere, including into a field. A paste into a typing target now stays in that field.
- Tests: `internal/property/editor_test.go`, `nodes/code_test.go` TestSourceFieldsAskForACodeEditor, `code-editor.test.ts`, `property-field.test.ts`, e2e `code-editor.spec.ts` (paste a Go body, Enter, save, run, stored source), `js-code.spec.ts` updated for the editor.

## Review (2026-09-25)

Three rounds of review → fix after the close:
- Round 1: the panel reuses a field across nodes that share a parameter key (Go Code `code` and the Sort comparator `code`), so the editor kept the first node's language and label, and its prop sync sat on the undo stack — Ctrl-Z after switching wrote one node's source into the other. Fixed in b2191fa: remount per node (`ownerKey`), compartment reconfigure by value, prop sync out of history; upstream node names now actually reach the field (they were never passed). Regression e2e proven to fail on the old code.
- Round 2: with names now flowing, the expression assist's `$('Name')` candidate was unescaped. Fixed in f38c933 with one shared `nodeReference` helper; nested fields get the upstream names too.
- Round 3: clean (escaped form confirmed to parse back in internal/expression/parser.go).

# Related Files

SD/27-code-ndv.png, SD/28-after-run.png, SD/codepaste.js output (`INPUT | "out := []Item{} for …"`), SD/42-sticky-click.png. Code: property-field.svelte:1020-1026 picks `<textarea>` only when `needsMultiline(value, typeOptions.rows)`. nodes/code.go:41 (`code`) and nodes/annotation.go:40 (`content`) declare no `rows`/editor typeOption, and their defaults are one line.

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (2):
  - `ba254e0e` — BUG-ngt25j: code parameters open in a code editor, and a sticky note's content is multi-line
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced

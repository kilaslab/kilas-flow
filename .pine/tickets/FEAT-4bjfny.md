---
id: FEAT-4bjfny
title: 'Node picker discoverability: n8n aliases/display names, synonyms, HTTP fallback row, one Triggers group'
status: done
priority: medium
labels:
    - editor
    - node-picker
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:48:14Z"
updated: "2026-12-02T17:32:16Z"
---

# Description

"email", "javascript", "python", "edit fields", "delay", "csv" and "dedupe" find nothing. FEAT-qcm5ec added the alias plumbing, but the catalogue has 0 aliases.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-editor; finding ids: UXE-12, UXE-20). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## UXE-12: Picker search has no synonyms or fallback: "email", "javascript", "python", "edit fields", "delay", "csv" and "dedupe" find nothing

*gap · medium · node picker / node-catalog*

**n8n:** The node creator searches codex aliases (Code ← "javascript", "python", "script"; Wait ← "delay", "sleep"; Edit Fields (Set); Remove Duplicates ← "dedupe"). With no match, it suggests the HTTP Request node and "request a node".

**Steps to reproduce:**

1. Open the picker from a "+" handle. 2. Search each term (search.js / search2.js).

**Actual:**

No results for `email`, `javascript`, `python`, `edit fields`, `edit`, `delay`, `csv`, `dedupe`, `spreadsheet`, `function`, `sheet` or `slack`. Substring matches on descriptions are noisy: `date` → Date & Time, MySQL, PostgreSQL, Data table. `if` → IF, Date & Time. `api` puts Embeddings above HTTP Request. The empty state says only "No registered node matches …" and offers no HTTP Request fallback. The live catalogue has **0 aliases**: only 9 AI nodes carry a `codex`, and none has `aliases`.

**Expected:**

n8n-compatible aliases, including n8n's display names ("Edit Fields"), word-boundary matching, and a "Use HTTP Request" fallback row.

**Suggested fix:**

Populate `codex.aliases` in the node definitions (copy n8n's codex aliases), match on word starts rather than any substring of a description, and add the HTTP Request fallback to the empty state.

**Evidence:**

SD/07-picker-no-match.png. `curl /api/v1/node-types` → "aliases total: 0". catalog.ts:80-92 already ranks aliases (rank 2), but the server sends none.

**Related:**

FEAT-qcm5ec (done; added the codex/alias plumbing, but no data)


## UXE-20: Picker taxonomy and copy: "Trigger" and "Triggers" headings, Error Trigger highlighted first, and developer-facing descriptions

*ux · low · node picker / onboarding*

**n8n:** A new workflow's trigger list opens with "Trigger manually", then app events, schedule, webhook, form and chat. Categories are user-facing (AI, Action in an app, Data transformation, Flow, Core, Human in the loop).

**Steps to reproduce:**

1. Create a workflow and click "Add first workflow step".

**Actual:**

Two headings, "TRIGGER" (holding only Error Trigger, which is highlighted by default) and "TRIGGERS". Gmail is filed under "Communication" but Telegram and WAHA under "Messaging". "Datastore" and "Files" are one-node categories. Descriptions leak internals: "Polls users.messages with a leased cursor so two replicas cannot emit the same email twice", and the footer says "one row per node type, always the latest version".

**Expected:**

One Triggers group led by Manual Trigger, consistent categories, and user-facing copy.

**Suggested fix:**

Recategorise errorTrigger as "Triggers", order Manual first, merge Communication/Messaging, and rewrite the descriptions and footer.

**Evidence:**

SD/04-picker-empty-triggers.png, node-types.json categories (`Trigger` for kilasflow.errorTrigger vs `Triggers` for the rest).

**Related:**

none


# Acceptance Criteria
- [x] Every node carries aliases, including n8n's display names ("Edit Fields" → Set, "Delay" → Wait, "Dedupe" → Remove Duplicates)
- [x] Word-boundary matching, plus a "Use HTTP Request" fallback row when nothing matches
- [x] A single Triggers group led by Manual Trigger, and user-facing descriptions instead of developer copy

# Implementation Plan

See each finding's suggested fix above.

# Notes

## Progress (2026-12-03)

All three criteria are met on branch `work-placement-picker`.

- Aliases live in one table, `internal/node/aliases.go`, and the registry stamps them on every definition as it is registered (compiled nodes, tool forms and the embedded packs), into the existing `codex.aliases` field. The API shape did not change. `TestEveryShippedNodeTypeHasAnAliasDecision` (`internal/shippedcatalogue`) fails for a shipped type with no entry and for an entry that names no shipped type; an empty list has to be written out. A new node type needs one line in that table, not an edit to its own file.
- The picker matches at word starts (`catalog.ts`), prints "Matches “alias”" on a row found by an alias, and shows a "Use HTTP Request" row when a search finds nothing and the list can hold that node.
- Error Trigger moved to the Triggers category; Manual Trigger leads the group. Descriptions that described the implementation were rewritten, and the picker's footer and labels were reworded.
- Left as they are: the Data table description, which `TestDatastoreNodeDescriptionStatesItsConcurrency` pins sentence by sentence; the two vector store descriptions, which sit in files another ticket is changing; and the Communication/Messaging and one-node categories from UXE-20's "consistent categories", which is not an acceptance criterion and needs the pack manifests changed. "python" has no alias: no node here runs Python, so it shows the HTTP Request row.
- Tests: `catalog.test.ts`, `picker-rows.test.ts`, `shippedcatalogue_test.go`, `e2e/tests/editor-placement-picker.spec.ts`.

Related tickets: FEAT-qcm5ec

# Related Files

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (5):
  - `f2fd69f5` — FEAT-4bjfny: alias entries for the Slack, Discord and WhatsApp nodes
  - `bd150536` — merge: node placement, reconnect on delete, picker aliases and fallback (FEAT-w7n7x6, FEAT-4bjfny)
  - `863fbcdc` — FEAT-w7n7x6: connect and place new nodes from the selection, select and reveal them, reconnect on delete
  - `71810d3f` — FEAT-4bjfny: node aliases, word-start picker search, HTTP Request fallback, one Triggers group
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
 1776 files changed, 303079 insertions(+), 8764 deletions(-)
```

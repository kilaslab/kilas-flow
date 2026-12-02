---
id: FEAT-re138f
title: 'File & format utility nodes: Convert to File, HTML, Markdown, XML, Crypto, Compression, Edit Image'
status: done
priority: high
labels:
    - n8n
    - parity
    - node-catalog
    - binary
parent: EPIC-8rbys7
created: "2026-09-23T01:17:54Z"
updated: "2026-12-02T16:45:57Z"
---

# Description

These appear together in 12.1% of templates. They are pure Go with no outbound traffic, which makes them the cheapest gaps in the catalogue.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-9). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** HTML appears in 34 templates, Convert to File in 32, Markdown in 22, XML in 11, Edit Image in 11, Spreadsheet File (legacy) in 9, Crypto in 5, Compression in 3 and Move Binary Data in 6. The cluster appears in 12.1% of templates. Convert to File is n8n Pulse #31.

# Steps to Reproduce

Import Manual → X for each node, using real instances: convertToFile 3954, html 3790, markdown 2281, xml 154, editImage 2418, crypto 18987, plus a docs-derived compression node.

# Expected

Convert to File (csv/xlsx/json/text/base64→binary), HTML extract (CSS selectors) and generate, Markdown↔HTML, XML↔JSON, Crypto (hash/hmac/sign), and Compression (zip/gzip) import and run. These are pure Go with no outbound traffic, so they are the cheapest gaps in the catalogue.

# Actual

Every one is a blocking placeholder. Convert to File is the #6 unlock and HTML the #17. XML is the sole blocker in 2 of the newest templates, and Edit Image in 4 of the most-viewed.

# Acceptance Criteria
- [x] Convert to File (csv/xlsx/json/text/base64) and HTML (extract by CSS selector, generate a table) import and run
- [x] Markdown↔HTML, XML↔JSON, Crypto (hash/hmac/sign/uuid) and Compression (zip/gzip) import and run
- [x] Edit Image resize/crop/text runs through a pure-Go imaging library
- [x] Legacy `spreadsheetFile` / `moveBinaryData` map onto the new nodes

# Implementation Plan

Build them as one "file & format" family over the existing binary store. Suggested order: Convert to File and HTML, then Markdown and XML, then Crypto and Compression, then Edit Image (resize/crop/text through a pure-Go imaging library).

# Notes

Related (from the audit): none

# Related Files

`probes/Convert_to_File.json`, `probes/HTML.json`, `probes/Edit_Image.json`, `results-extra.json`

# Attachments

## Progress

2026-11-27, branch `worktree-agent-ac4ce01b48e7309ca` (from `feat/epic-sweep-2026-11-27`). Landed, each as a native node plus an importer mapping with export back, unit tests for the node and for the import, an e2e run in the coverage and compare specs, and a glyph:

- **Crypto** (`n8n-nodes-base.crypto` / `kilasflow.crypto`): hash (MD5, SHA1, SHA256, SHA384, SHA512, SHA3-224/256/384/512; hex or base64), HMAC over the same digests, sign (RSA PKCS#1 v1.5 and ECDSA over a PEM key, RSA-SHA1/256/384/512, standard library only), generate (UUID v4, random hex, base64 or ASCII string). A signing algorithm outside those four imports as a placeholder.
- **XML** (`n8n-nodes-base.xml` / `kilasflow.xml`): xmlToJson and jsonToxml on `encoding/xml` raw tokens. Options: attrkey, charkey, explicitArray, explicitRoot, ignoreAttrs, mergeAttrs, normalize, normalizeTags, trim, includeWhiteChars, cdata, headless, rootName, renderOpts (pretty, indent, newline); `async` is accepted and dropped. Any other option imports as a placeholder naming it. Elements are written in alphabetical order because items do not keep key order.
- **Markdown** (`n8n-nodes-base.markdown` / `kilasflow.markdown`): markdownToHtml on goldmark and htmlToMarkdown on html-to-markdown v2, behind n8n's option names. The importer writes n8n's own converter defaults out (they differ from the native ones), refuses options the node lacks (emoji, underline and others) and reports that code blocks are written fenced where n8n indents them.
- **Compression** (`n8n-nodes-base.compression` / `kilasflow.compression`): zip and gzip compress, zip and gzip decompress told apart by magic bytes, with entry-count and size bounds.
- **HTML** (`n8n-nodes-base.html` / `kilasflow.html`): extractHtmlContent (CSS selectors via cascadia; text, html, attribute, value; skip selectors; return array; trim and clean-up; from a JSON field or a binary file), convertToHtmlTable (capitalize, caption and the attribute options, validated as attributes), generateHtmlTemplate.
- **Convert to File** (`n8n-nodes-base.convertToFile` / `kilasflow.convertToFile`): csv, xlsx (a stdlib-only workbook that Extract From File reads back), toJson (all items or one file each), toText, toBinary (base64 to file). HTML, iCal, ODS, RTF, XLS and non-UTF-8 encodings import as placeholders with the reason.
- **Legacy Spreadsheet File** (`n8n-nodes-base.spreadsheetFile`): reading maps onto Extract From File and writing onto Convert to File, for csv and xlsx only; autodetect, other formats and unsupported options import as placeholders. Move Binary Data keeps its placeholder, now with a hint naming Extract From File and Convert to File.

Dependencies added (all pure Go, recorded in `.pine/memory/licensing.md`): github.com/yuin/goldmark v1.8.7 (MIT), github.com/JohannesKaufmann/html-to-markdown/v2 v2.5.2 (MIT) with github.com/JohannesKaufmann/dom v0.3.1 (MIT), github.com/andybalholm/cascadia v1.3.4 (BSD-2-Clause); golang.org/x/net is now a direct dependency (it was already indirect).

Remaining: **Edit Image** (not started), and **Move Binary Data** mapping (its two halves have different semantics for defaults and keep-source that were not settled; it still imports as a placeholder). The corpus baseline (`internal/interop/n8n/corpus/baseline.json`) still lists Convert to File as unmapped because its fixtures are not available here; regenerate it with `KILASFLOW_N8N_REFERENCE` set. The acceptance boxes for Edit Image and for `moveBinaryData` stay unticked.

2026-12-02, branch `worktree-agent-a91a8f5a2770e7c40`. The two remaining criteria:

- **Edit Image** (`n8n-nodes-base.editImage` / `kilasflow.editImage`, `nodes/edit_image.go`): resize (all six options), crop, text, rotate, border, blur, composite (Over), create, information and multiStep, with n8n's parameter names and defaults. Built on the standard library plus golang.org/x/image v0.45.0 (BSD-3, recorded in `.pine/memory/licensing.md`); text is drawn in the embedded Go Regular typeface. Reads PNG, JPEG, GIF (first frame), BMP, TIFF and WebP; writes all but WebP.
  - Not supported, and refused by name at import (placeholder), at validation and at run time: draw, shear, transparent, composite operators other than Over, and WebP output.
  - Limits: 32 MiB per file and 40 million pixels per picture or result. The pixel count is read with `image.DecodeConfig` before anything is decoded.
  - Three things were written from n8n's documented behaviour and not checked against a running n8n: an eight-digit colour's last pair is read as transparency (00 solid, ff invisible), which is what n8n's own defaults imply; information replaces the item's JSON and reports `format`, `Geometry` and `size` only; text position is the baseline of the first line.
  - The import reports as lossy that text is drawn in Go Regular (a named font is dropped) and that information reports fewer fields.
- **Move Binary Data** (`internal/interop/n8n/move_binary_data.go`), settled as follows:
  - binaryToJson with Set All Data off maps onto Extract From File (`text`, or `json` with JSON Parse), with `destinationKey` written out because the two defaults differ.
  - binaryToJson with Set All Data on, the legacy default, now maps too (follow-up below).
  - jsonToBinary maps onto Convert to File: the whole item as `toJson` in `each` mode, one field as `toText` when Use Raw Data is on, or as `toBinary` when Data Is Base64 is on (the legacy default media type `application/json` is written out).
  - Keep Source: the legacy node removed what it moved unless it was on, and the native nodes always keep it. The moved data is the same, so this imports and is reported as lossy, as are the `text/plain` label on a text file, a byte order mark that is not stripped, and a non-text field failing where the legacy node wrote JSON.
  - No equivalent, so the placeholder with the reason: one field written without Use Raw Data (the legacy node wrote it as JSON text, a string inside quotes), Keep As Base64, encodings other than UTF-8, a nested destination key, a source or destination key or a switch set by an expression, and a media type other than `application/json` on the whole-item file.
- **Spreadsheet File** was already mapped; its import tests now also compile the imported document.
- Not regenerated: `internal/interop/n8n/corpus/baseline.json` still lists `n8n-nodes-base.editImage` as unmapped, because the corpus is not materialised here (`make corpus-check` skips). Regenerate with `KILASFLOW_N8N_REFERENCE` set.

2026-12-02, follow-up on the same branch:

- **The Move Binary Data default mode now maps.** Extract From File has a new boolean, `replaceJson` ("Replace item data", off by default, JSON operation only). When on, the JSON object in the file becomes the item's whole data, `destinationKey` is not used, and a leading byte order mark is skipped. A file that holds an array, a string, a number, true, false or null fails the node and names what it held, because an item's data is an object; validation refuses `replaceJson` with any other operation. binaryToJson with Set All Data on imports as `{operation: json, replaceJson: true}`.
- **Behaviour checked against the legacy node's source at n8n 2.0.0**, read as a behaviour reference under the 2026-09-24 licensing entry and written here in my own words; no code or strings were copied:
  - Set All Data assigns whatever the file parses to as the item's JSON, with nothing special for an array or a scalar. KilasFlow cannot hold a non-object as an item, so that case fails loudly and the import reports it as lossy.
  - One field written to a file is JSON text unless Use Raw Data is on, so a string lands in the file inside quotes. The first pass had this the wrong way round (it mapped the quoted default onto `toText` and refused Use Raw Data); it is corrected: Use Raw Data maps onto `toText`, and the quoted default is a placeholder.
  - An item with no file in the source field is dropped by the legacy node; the native nodes fail on it.
- **golang.org/x/image is now v0.48.0**, the latest release, which raised golang.org/x/text to v0.44.0, golang.org/x/sys to v0.50.0 and golang.org/x/sync to v0.25.0.

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (17):
  - `0e466274` — merge: Move Binary Data default mode maps onto Extract From File; x/image v0.48.0 (FEAT-re138f)
  - `8ae0e664` — FEAT-re138f: Move Binary Data's default mode maps onto Extract From File, and x/image at v0.48.0
  - `5363644a` — merge: Edit Image node and legacy Move Binary Data import (FEAT-re138f)
  - `3ccaaee1` — FEAT-re138f: Edit Image node and the Move Binary Data import mapping
  - `f861f3ba` — close the delivered tickets with their work evidence
  - `b191dd65` — merge: file and format nodes, legacy Spreadsheet File mapping (FEAT-re138f)
  - `11dffd6d` — FEAT-re138f: gzip a file whose name is not Latin-1
  - `0a26ffc5` — chore(pine): FEAT-re138f progress and the dependencies' licence record
  - `b53c8210` — FEAT-re138f: regenerate the node catalogue, cover the nodes in the e2e matrix and document the pairs
  - `3b0b8ae4` — FEAT-re138f: map the legacy Spreadsheet File node onto Extract From File and Convert to File
  - `7ffd8efa` — FEAT-re138f: add the Convert to File node
  - `df75bc79` — FEAT-re138f: add the HTML node
  - `f567d83a` — FEAT-re138f: add the Compression node
  - `ff11fd61` — FEAT-re138f: add the Markdown node
  - `d0463c55` — FEAT-re138f: add the XML node
  - `c6072112` — FEAT-re138f: add the Crypto node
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
 .pine/MEMORY.md                   |    2 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    6 +-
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
 1731 files changed, 290885 insertions(+), 8321 deletions(-)
```

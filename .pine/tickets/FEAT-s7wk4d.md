---
id: FEAT-s7wk4d
title: 'Website: a new home page and look, and docs a newcomer can follow'
status: done
priority: high
labels:
    - docs
    - website
created: "2026-12-22T14:35:00Z"
updated: "2026-12-22T14:35:00Z"
---

# Description

The site at kilaslab.github.io/kilas-flow looked dated beside the product (the old jade palette, the system font, dark forced on everyone), showed no picture of the editor, and opened every sidebar group at once. The product is announced on 25 December 2026, so the site has to say in seconds what KilasFlow is and lead a developer to a first workflow.

# Expected

- A home page built around the real editor: a recorded run, the install commands, the embedding code beside its result for two customers, the measured comparison with n8n with the row it loses, and what is missing.
- The editor's own colours, typefaces and mark, in light and dark, following the reader's system.
- A sidebar that opens only the group being read, with short labels, and the four pages to read in order first. Every page keeps its URL.
- The pages a newcomer meets first are short, plain and checked against the code.
- Works on a phone, by keyboard, with reduced motion; no broken link in the built pages.

# Notes

- PR 435: foundation and home page. The second PR: the newcomer pages, then the rest of the docs.
- `docs/src/lib/release.mjs` says whether the framework components are on npm; flip it when they are.
- The recordings and pictures are of the product on demo data; the chat answer in one picture is scripted, and the page says so.

---
id: FEAT-q4vx8m
title: 'Embed example apps: a Next.js and a SvelteKit SaaS host, an embed guide, and the wrapper gaps they hit'
status: done
priority: high
labels:
    - embed
    - sdk
    - docs
    - adoption
parent: EPIC-bkj6yf
created: "2026-12-21T16:25:00Z"
updated: "2026-12-21T18:10:00Z"
---

# Description

A SaaS team decides whether to adopt KilasFlow by seeing it run in their own stack. The repository has a
plain-Node reference host (`sdk/examples/reference-host`) and a static host page, but nothing a Next.js or
SvelteKit team can clone and run, and the React and Svelte wrappers had never been used in a real app.

Two example host apps under `examples/`: a fake SaaS with two tenants, each mounting the embedded editor,
run history and data table grid through `@kilaslab/flow-react` and `@kilaslab/flow-svelte`, with embed
sessions minted server-side only. Plus a short guide, "Embed KilasFlow in your SaaS", whose code is quoted
from the examples and checked against them.

# Acceptance Criteria
- [x] The wrappers have a data table grid component (`<KilasFlowDatastore>`) in React, Vue and Svelte, tested
- [x] `allow.nodeTypes` is typed in the SDK's `EmbedAllowSet`
- [x] `@kilaslab/flow-react` is a client module, so a Next.js App Router page imports it directly
- [x] `examples/nextjs`: two tenants, server-side minting (scoped, origin-bound), editor, run history,
      data table grid, workspace sessions via host metadata, white-label branding and locale, host events
      into workflows, usage per tenant
- [x] `examples/sveltekit`: the same app with `@kilaslab/flow-svelte`
- [x] Both run from the workspace packages today; switching to the published packages is one command
- [x] One command brings up a local KilasFlow (Docker Compose) and provisions both tenants
- [x] CI builds both examples and runs a Playwright smoke test per example against the built binary:
      sessions minted, editor loads, a run appears in history, tenant A cannot reach tenant B
- [x] Guide page with snippets compared against the example sources, linked from README

# Notes

The chat widget (Chat Trigger parity work) may become another embed surface; the guide keeps a section for it.

The guide is `docs/src/content/docs/guides/embed-in-your-saas.md`, a verified page in
`docs/scripts/check-snippets.mjs`: every block is an excerpt compared with the example's file.
The orders page needs `<KilasFlowDatastore>`, which is newer than the 0.2.0 wrappers, so the apps
stay on `file:` paths until the next wrapper release; the switch command is in examples/README.md.

Done: #344 (SDK and wrapper gaps) and #351 (examples, CI job "Embed example apps", guide) merged on
2026-12-21. The CI job passed 8 of 8 browser tests on both apps before the merge.

# Related Files
- sdk-react/src, sdk-vue/src, sdk-svelte/src, sdk/src/server.ts, sdk/scripts/check-wrapper-package.mjs
- examples/, docs/src/content/docs/guides/

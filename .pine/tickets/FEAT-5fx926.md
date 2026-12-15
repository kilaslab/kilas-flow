---
id: FEAT-5fx926
title: WASM module pack tutorial and community-nodes guide rewrite
status: done
priority: low
labels:
    - docs
    - wasm
    - community-nodes
parent: EPIC-62zt4j
created: "2026-09-23T02:04:35Z"
updated: "2026-12-15T08:30:00Z"
---

# Description

The community-nodes guide contradicts the node-pack reference on WASM module packs and uses the legacy `sdk.Main` API.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: docs-saas; finding ids: DOC-13). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-62zt4j/`.

**n8n:** n/a

# Steps to Reproduce

1. `guides/community-nodes.md` frontmatter: "Neither host half ships yet". Line 16: "no host loads packs yet". Lines 22-24: "The host half … is not built". Lines 47-53: "A pack therefore cannot call an API, read a credential". Line 125: "an author-side contract today, not an operator path". Lines 131-137: "The WASM pack path is not wired … it has no `.wasm` story".
2. The same page at line 55 says "The **host side ships now**". `reference/node-packs.md:175-231` documents loading, auditing and the `http`/`binary.*` capabilities for module packs.
3. The guide's sample is `func run(items []sdk.Item) …; sdk.Main(run)`, which is the legacy batch contract with no parameters and no capabilities. The capable API is `sdk.MainCall(func(sdk.Call) …)` (`pkg/sdk/call.go:47`). `pkg/sdk/example/fetch/main.go:9-10` says "Its pack.json beside this file is a template", but no pack.json exists there.

# Expected

A single accurate "Build a WASM module pack" tutorial that covers building a module with `MainCall`, writing the manifest, the sha256, installing, capabilities and credentials, and testing with `SetHost`.

# Actual

A node author cannot tell whether WASM packs work. (They do; the reference page is the accurate one.)

# Acceptance Criteria
- [x] A tutorial takes a WASM pack from MainCall, capabilities, credentials and manifest to install and SetHost testing; the pack makes an HTTP call through a credential
- [x] No page says WASM packs are unbuilt
- [x] The `example/fetch/pack.json` manifest exists
- [x] The JS sidecar page moves under Build nodes

# Implementation Plan

Rewrite the page, and add `pack.json` to `pkg/sdk/example/fetch`.

# Progress (2026-12-15)

- New guide `guides/wasm-module-pack.md` ("Build a WASM module pack", listed
  under Build nodes): `sdk.MainCall`, `sdk.HTTP` with `HTTPRequest.Credential`,
  `sdk.CredentialField`, the manifest's capabilities/credentials/limits, the
  build + seal (module sha256, then `nodepackgen pack`), install via
  `packs.dir`, and a `SetHost` test. Its Go and JSON blocks are
  `snippet: source` blocks of the real example files, so
  `make docs-snippets-check` fails if they drift.
- `pkg/sdk/example/fetch/pack.json` added (template; module.sha256 is 64 zeros
  until sealed) with `main_test.go` (fake host, `!wasip1`).
  `internal/nodepack/example_fetch_test.go` validates the template, builds the
  module for wasip1, checks the unsealed template is refused on its digest,
  seals it and loads it into the real pack runtime. Also booted a real server
  with the sealed pack in `KILASFLOW_PACKS_DIR`: `example.fetch` was listed by
  `/api/v1/node-types`.
- Found and fixed while doing it: `nodepackgen validate` refused every module
  pack ("declares neither resources, a trigger nor a module") although the
  loader accepts them (validate.go now skips that check when `module` is set).
- `guides/community-nodes.md` rewritten: no "not built"/"not wired" claims,
  `MainCall` instead of `sdk.Main`, links to the tutorial. No other page said
  module packs are unbuilt (grepped docs for wasm/WebAssembly/module pack).
- The JavaScript sidecar page was already under "Build nodes for your API" in
  docs/astro.config.mjs; verified, nothing to move.

# Notes

Related tickets: FEAT-48hreg

Related (from the audit): FEAT-48hreg (done)

# Related Files

the file and line references above.

# Attachments

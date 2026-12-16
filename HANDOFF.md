# Handoff: remaining work after 0.2.0 (Dec 16, 2026)

This file and the diagnostics in `e2e/tests/motion.spec.ts` exist only to
hand the open work to the next agent. Delete this file, and the diagnostic
blocks marked `// Diagnostic:`, before this branch merges.

Main at the time of the handoff: `b30dbbd4` (#329). Everything up to #329 is
merged; nothing listed here is on main yet.

## 1. Inspector-open frame budget on 300 nodes (FEAT-zhdxc4 AC2, FEAT-ys734v AC2)

**Target:** opening the node inspector on a 300-node canvas has at most 2
frames over 33 ms. **Now:** 5 of 24 on CI (idle: 0 of 40). The test
`opening the inspector on a 300-node canvas keeps frames under 33 ms` in
`e2e/tests/motion.spec.ts` guards at 6 and logs the count, so it passes but
the AC is not met.

**What is known (CI run 1, long-animation-frame entries over 50 ms):** each
open costs two long frames.
1. The click: about 26 ms of selection script, 9 ms ResizeObserver, 13 ms
   layout.
2. The first animation frame: about 20 ms of rAF script (the xyflow viewport
   pan that reveals the node) plus 26 to 41 ms of style and layout.

**On this branch:** the 300-node test logs `[motion] ...` lines splitting the
cost into four phases: A pan+open (the current case), B zoom-out only (pure
viewport animation, inspector closed), C open on n0 with no pan, D swap from
n0 to n2 with the inspector open (no grid resize). Read them from the CI log
of the E2E job (search for `[motion]`). The phase that dominates says where to
cut:
- B high: the cost is xyflow re-rendering 300 nodes per viewport frame. Try
  skipping the reveal-pan animation above a node count, or `transform`-only
  viewport updates.
- C high, B low: the cost is the inspector mount plus the canvas grid resize.
  Try mounting the inspector body after the first frame (skeleton first), or
  reserving the column so the canvas does not re-measure.
- D high: properties-panel render cost itself (field components).

Relevant code: `web/src/lib/components/workflow-editor/` (canvas, inspector,
properties-panel), `web/src/lib/design-system/motion.ts` (`afterExit`), motion
tokens in `web/src/app.css` (`--kf-dur-*`, `--kf-dur-canvas` 280 ms).

**Done when:** the test's guard is lowered to 2 and it passes on CI three
runs in a row, with the diagnostics removed.

## 2. Styled selects in the workflow editor and embed (FEAT-f3hx3a)

The dashboard is done (#324, #325) with `OptionSelect`
(`web/src/lib/components/dashboard/option-select.svelte`, bits-ui; it carries
`data-value` for tests). Native `<select>` is still used in:
- `web/src/lib/components/workflow-editor/workflow-settings-dialog.svelte`
- `web/src/lib/components/workflow-editor/run-data-pane.svelte`
- `web/src/lib/components/workflow-editor/property-field.svelte`
- `web/src/lib/components/workflow-editor/properties-panel.svelte`
- `web/src/lib/components/workflow-editor/attach-credential.svelte`
- `web/src/lib/embed/embed-executions.svelte`
- `web/src/lib/components/dashboard/search-select.svelte` (check whether it still wraps a native select)

Notes: the unit tests next to these files select options through the native
element, so they need updating with the component. Layering: the import
report's credential dialog sits at `z-[60]` and the credential editor's
fields at `z-[70]`; any popover opened inside them needs a layer above
that. Add an e2e like `e2e/tests/dashboard-styled-controls.spec.ts` for the
editor.

## 3. Smaller follow-ups

- **Credential host move:** credentials whose host comes from a field
  (`DefaultDomainsFrom`) can still move a stored secret to a new host on
  Update. Apply the same rule #273 added for OAuth2 (secret must be retyped
  when the origin changes).
- **Template coverage baseline:** it can't be regenerated without access to
  api.n8n.io. CI reports 6 templates newly ready (3123, 3393, 3900, 5449,
  5993, 6137) for the next baseline run.
- **Skipped nodes:** Zoom Connect and Brightdata (need paid accounts), Twitter
  import (paid X API).

## 4. For the repository owner, not for an agent

Tags `v0.2.0`, `sdk-v0.2.0`, and the React, Vue, and Svelte wrappers'
`v0.2.0` tags; the npm publish; the repo description and topics; deleting
stale branches; closing the superseded Dependabot PRs and #182, #190.

## How to test

```sh
make test           # Go tests
cd web && pnpm check && pnpm test
make test-e2e       # Playwright; the motion spec is e2e/tests/motion.spec.ts
cd e2e && pnpm exec playwright test tests/motion.spec.ts -g "300-node"
```

The 300-node frame numbers only mean something on CI's runner. Read them from
the E2E job log there.

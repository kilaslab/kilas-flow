# Changelog

Every entry states whether it is **additive** (new surface, existing callers
unaffected), a **fix** (behavior brought in line with what was documented), or
**breaking** (an existing caller must change). The package follows
`@kilaslab/flow-sdk` on `0.x`; its `peerDependencies` name the SDK range it
was built and tested against.

## Unreleased

## 0.2.0

- **Additive**: `allowPopups` lets links in the frame open in a tab of their own.
  Off by default, as before.

- **Additive**: `<KilasFlowDatastore>` mounts the embedded data table grid with
  `mountDatastore`, from a datastore session: typed props for every mount
  option, `onRowsChanged` and the other grid events as callbacks (the grid's
  own `error` event is `onGridError`), `refreshSession` as on the editor, and
  `refresh()` on its `ref`.
- **Additive**: the package entry is a client module (`'use client'`), so a
  Next.js App Router page, a React Server Component, can import and render
  the components. Callbacks, a `refreshSession` that is not a Server Action
  and a `ref` still need a client component around them.

- **Additive**: `<KilasFlowEditor>` mounts the embedded workflow editor with
  `mountWorkflowEditor` from `@kilaslab/flow-sdk/browser`, with a typed prop
  for every mount option and a callback for every editor event.
- **Additive**: `<KilasFlowExecutions>` mounts the embedded run history with
  `mountExecutions`, taking the same session and filters.
- **Additive**: `refreshSession` swaps a new embed token into a mounted frame
  before the old one expires, deduplicating concurrent refreshes; a change of
  workflow, base URL or locale remounts the frame.
- **Additive**: unmounts cleanly under React StrictMode's double mount.
- **Fix**: the session is handed to the frame as a plain copy, so one held in
  a proxy (a MobX observable, say) no longer makes `postMessage` throw
  `DataCloneError` inside the SDK's message listener. A plain object, the
  usual case, was never affected.

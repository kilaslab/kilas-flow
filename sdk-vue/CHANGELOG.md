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
  `mountDatastore`, from a datastore session. It emits `ready`,
  `rows-changed`, `session-expiring`, `unauthorized`, `grid-error` (the grid's
  own `error` event), `event` and `error`, takes `refreshSession`, and exposes
  `refresh()` on a template ref.

- **Additive**: `<KilasFlowEditor>` mounts the embedded workflow editor with
  `mountWorkflowEditor` from `@kilaslab/flow-sdk/browser`, with a typed prop
  for every mount option and a callback for every editor event.
- **Additive**: `<KilasFlowExecutions>` mounts the embedded run history with
  `mountExecutions`, taking the same session and filters.
- **Additive**: `refreshSession` swaps a new embed token into a mounted frame
  before the old one expires, deduplicating concurrent refreshes; a change of
  workflow, base URL or locale remounts the frame.
- **Fix**: a session kept in `reactive()` or a `ref()` (a Vue proxy) is handed
  to the frame as a plain copy. `postMessage` cannot clone a proxy, so the
  handshake threw `DataCloneError` inside the SDK's message listener: no
  token reached the frame and `error` was never emitted.

# Changelog

Every entry states whether it is **additive** (new surface, existing callers
unaffected), a **fix** (behavior brought in line with what was documented), or
**breaking** (an existing caller must change). The package follows
`@kilaslab/flow-sdk` on `0.x`; its `peerDependencies` name the SDK range it
was built and tested against.

## Unreleased

## 0.2.0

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

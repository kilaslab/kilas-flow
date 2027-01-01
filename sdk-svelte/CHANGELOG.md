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
  `mountDatastore`, from a datastore session: `onRowsChanged` and the other
  grid events as callback props (the grid's own `error` event is
  `onGridError`), `refreshSession`, and `refresh()` through `bind:this`.

- **Additive**: `<KilasFlowEditor>` is a Svelte 5 component that mounts the
  embedded workflow editor with `mountWorkflowEditor` from
  `@kilaslab/flow-sdk/browser`, with a typed prop for every mount option and a
  callback prop for every editor event (`onReady`, `onWorkflowSaved`, ...,
  `onEditorError`, `onEvent`, and `onError` for the component's own failures).
- **Additive**: `<KilasFlowExecutions>` mounts the embedded run history with
  `mountExecutions`, taking the same session and `filters`.
- **Additive**: `refreshSession` swaps a new embed token into a mounted frame
  before the old one expires, deduplicating concurrent refreshes; a new
  `session` prop for the same workflow is handed over without a reload, and a
  change of workflow, base URL, locale or another frame option remounts it.
- **Additive**: `bind:this` on `<KilasFlowEditor>` reaches `getIframe()`,
  `save()`, `run()` and `focusNode(id)`; on `<KilasFlowExecutions>`,
  `getIframe()`.
- **Additive**: a session kept in `$state` is read through `$state.snapshot`
  and handed to the frame as a plain copy, so a write into it in place
  (`session.token = fresh`) is handed over like a new session object.

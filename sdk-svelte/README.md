# @kilaslab/flow-svelte

Svelte 5 components for embedding the KilasFlow workflow editor, run history
and data table grid in a host application. They wrap `mountWorkflowEditor`,
`mountExecutions` and `mountDatastore` from
[`@kilaslab/flow-sdk/browser`](https://github.com/kilaslab/kilas-flow/tree/main/sdk#readme).

```sh
npm install @kilaslab/flow-svelte @kilaslab/flow-sdk svelte
```

`npm view @kilaslab/flow-svelte versions` lists the released versions. For a change
that no release carries, build the SDK and this package in a checkout of the
[repository](https://github.com/kilaslab/kilas-flow) (`pnpm install && pnpm build`
in `sdk/`, then in `sdk-svelte/`) and install both from there, in your app:

```sh
npm install --install-links ../kilas-flow/sdk ../kilas-flow/sdk-svelte
```

`@kilaslab/flow-sdk` and `svelte` are peer dependencies, so the host keeps one
copy of each. The SDK range in `peerDependencies` is the one this package was
built and tested against. The components use runes, so they need Svelte 5; the
package ships `.svelte` sources under the `svelte` export condition, which
SvelteKit and `@sveltejs/vite-plugin-svelte` compile with the host's own
Svelte.

```svelte
<script lang="ts">
  import { KilasFlowEditor, type EmbedSessionHandle } from '@kilaslab/flow-svelte';

  let { baseUrl, session }: { baseUrl: string; session: EmbedSessionHandle } = $props();
  let editor: KilasFlowEditor | undefined = $state();
  const refresh = () => fetch('/api/embed-session', { method: 'POST' }).then((r) => r.json());
</script>

<button onclick={() => editor?.save()}>Save</button>
<KilasFlowEditor
  bind:this={editor}
  {baseUrl}
  {session}
  refreshSession={refresh}
  onWorkflowSaved={(event) => console.log('saved', event.revision)}
  onError={(error) => console.error(error)}
  style="height: 640px"
/>
```

## Props and callbacks

Props: `baseUrl` and `session` (required), `workflowId`, `locale`, `title`,
`frameClass` (the iframe's class; `class` and `style` go on the wrapper
element), `refreshSession`, `handshakeTimeoutMs`; on the editor `executionId`
and `commandTimeoutMs`, on `<KilasFlowExecutions>` `filters`.

`allowPopups` lets links in the frame open in a tab of their own, outside the
sandbox. It is off by default, and a click on a link then does nothing.

Events arrive as callback props, named as in `@kilaslab/flow-react`:
`onReady`, `onWorkflowSaved`, `onWorkflowPublished`, `onExecutionStarted`,
`onExecutionFinished`, `onDirtyChange`, `onSessionExpiring`, `onUnauthorized`,
`onExecutionSelected`, and `onEditorError` for the frame's own `error` event;
`onEvent` receives all of them first. `onError` is the component's own
failure: a refused mount, a handshake timeout, or a `refreshSession` that
threw. A new callback is read on the next event and never remounts the frame.

`refreshSession` is called on `session-expiring` and `unauthorized`, one at a
time, and its session is handed to the open frame without a reload. So is a new
`session` prop for the same workflow, even one that arrives while the frame
loads, and so is a write into a `$state` session in place
(`session.token = fresh`): the component reads the session deeply, through
`$state.snapshot`, and hands the frame a plain copy, so a session kept in
`$state` works. (The React and Vue components hand over only a new session
object.) Anything that names a different frame (`baseUrl`, the workflow,
`executionId`, `locale`, `title`, `frameClass`, `allowPopups`, `filters`, the timeouts)
remounts it; `filters` is compared by value, so a new object with the same
status and trigger keeps the frame. Unmounting the component removes the
iframe and its message listener, and a refresh still in flight is dropped.

`bind:this` on `<KilasFlowEditor>` reaches `getIframe()`, `save()`, `run()`
and `focusNode(id)`; on `<KilasFlowExecutions>`, `getIframe()`. The types
`KilasFlowEditorHandle` and `KilasFlowExecutionsHandle` describe them.

## The data table grid

`<KilasFlowDatastore>` takes a datastore session (`datastoreId` with
`datastore:read` or `datastore:write`) and mounts the grid with
`mountDatastore`. Props: `baseUrl` and `session` (required), `datastoreId`,
`locale`, `title`, `frameClass`, `allowPopups`, `class`, `style`, `refreshSession`,
`handshakeTimeoutMs`, `commandTimeoutMs`. Callbacks: `onEvent`, then
`onReady`, `onRowsChanged`, `onSessionExpiring`, `onUnauthorized` and
`onGridError` (the grid's own `error` event), and `onError` for the
component's own failures. `bind:this` reaches `getIframe()` and `refresh()`
(`KilasFlowDatastoreHandle`).

The shared logic lives in `src/core.ts`, which `@kilaslab/flow-react` and
`@kilaslab/flow-vue` carry byte for byte; `make wrappers-core-check` keeps the
copies equal.

Licensed under Apache-2.0, as the rest of KilasFlow.

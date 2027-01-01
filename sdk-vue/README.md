# @kilaslab/flow-vue

Vue 3 components for embedding the KilasFlow workflow editor, run history and
data table grid in a host application. They wrap `mountWorkflowEditor`,
`mountExecutions` and `mountDatastore` from [`@kilaslab/flow-sdk/browser`](https://github.com/kilaslab/kilas-flow/tree/main/sdk#readme).

```sh
npm install @kilaslab/flow-vue @kilaslab/flow-sdk vue
```

`npm view @kilaslab/flow-vue versions` lists the released versions. For a change
that no release carries, build the SDK and this package in a checkout of the
[repository](https://github.com/kilaslab/kilas-flow) (`pnpm install && pnpm build`
in `sdk/`, then in `sdk-vue/`) and install both from there, in your app:

```sh
npm install --install-links ../kilas-flow/sdk ../kilas-flow/sdk-vue
```

`@kilaslab/flow-sdk` and `vue` are peer dependencies, so the host keeps one
copy of each. The SDK range in `peerDependencies` is the one this package was
built and tested against.

```vue
<script setup lang="ts">
import { ref } from 'vue';
import { KilasFlowEditor, type EmbedSessionHandle, type KilasFlowEditorExposed } from '@kilaslab/flow-vue';

const props = defineProps<{ baseUrl: string; session: EmbedSessionHandle }>();
const editor = ref<KilasFlowEditorExposed | null>(null);
const refresh = () => fetch('/api/embed-session', { method: 'POST' }).then((r) => r.json());
</script>

<template>
  <button @click="editor?.save()">Save</button>
  <KilasFlowEditor
    ref="editor"
    :base-url="props.baseUrl"
    :session="props.session"
    :refresh-session="refresh"
    @workflow-saved="(event) => console.log('saved', event.revision)"
    @error="(error) => console.error(error)"
    style="height: 640px"
  />
</template>
```

## Props and events

Props: `baseUrl` and `session` (required), `workflowId`, `locale`, `title`,
`frameClass` (the iframe's class; `class` and `style` go on the wrapper),
`refreshSession`, `handshakeTimeoutMs`; on the editor `executionId` and
`commandTimeoutMs`, on `<KilasFlowExecutions>` `filters`.

`allowPopups` lets links in the frame open in a tab of their own, outside the
sandbox. It is off by default, and a click on a link then does nothing.

Events carry the SDK's names: `ready`, `workflow-saved`, `workflow-published`,
`execution-started`, `execution-finished`, `dirty-changed`, `session-expiring`,
`unauthorized`, `execution-selected`, and `editor-error` for the frame's own
`error` event; `event` receives all of them. `error` is the component's own
failure: a refused mount, a handshake timeout, or a `refreshSession` that threw.

`refreshSession` is called on `session-expiring` and `unauthorized`, one at a
time, and its session is handed to the open frame without a reload. So is a new
`session` prop for the same workflow, even one that arrives while the frame
loads. A session kept in `reactive()` or a `ref()` is fine: the frame is handed
a plain copy, since `postMessage` cannot clone a reactive proxy. A write into
the session in place is not watched; pass a new session object instead.
Anything that names a different frame (`baseUrl`, the workflow,
`executionId`, `locale`, `title`, `frameClass`, `allowPopups`, `filters`, the timeouts)
remounts it.

A template ref on `<KilasFlowEditor>` reaches `iframe`, `save()`, `run()` and
`focusNode(id)`.

## The data table grid

`<KilasFlowDatastore>` takes a datastore session (`datastoreId` with
`datastore:read` or `datastore:write`) and mounts the grid with
`mountDatastore`. Props: `baseUrl` and `session` (required), `datastoreId`,
`locale`, `title`, `frameClass`, `allowPopups`, `refreshSession`, `handshakeTimeoutMs`,
`commandTimeoutMs`. Events: `ready`, `rows-changed`, `session-expiring`,
`unauthorized`, `grid-error` (the grid's own `error` event), `event` for all of
them, and `error` for the component's own failures. A template ref reaches
`iframe` and `refresh()`.

The shared logic lives in `src/core.ts`, which `@kilaslab/flow-react` carries
byte for byte; `make wrappers-core-check` keeps the two copies equal.

Licensed under Apache-2.0, as the rest of KilasFlow.

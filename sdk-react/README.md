# @kilaslab/flow-react

React components for embedding the KilasFlow workflow editor, run history and
data table grid in a host application. They wrap `mountWorkflowEditor`,
`mountExecutions` and `mountDatastore` from [`@kilaslab/flow-sdk/browser`](https://github.com/kilaslab/kilas-flow/tree/main/sdk#readme).

```sh
npm install @kilaslab/flow-react @kilaslab/flow-sdk react
```

`npm view @kilaslab/flow-react versions` lists the released versions. For a change
that no release carries, build the SDK and this package in a checkout of the
[repository](https://github.com/kilaslab/kilas-flow) (`pnpm install && pnpm build`
in `sdk/`, then in `sdk-react/`) and install both from there, in your app:

```sh
npm install --install-links ../kilas-flow/sdk ../kilas-flow/sdk-react
```

`@kilaslab/flow-sdk` and `react` are peer dependencies, so the host keeps one
copy of each. The SDK range in `peerDependencies` is the one this package was
built and tested against.

```tsx
import { useRef } from 'react';
import { KilasFlowDatastore, KilasFlowEditor, KilasFlowExecutions, type KilasFlowEditorHandle } from '@kilaslab/flow-react';

function Editor({ session, baseUrl }) {
  const editor = useRef<KilasFlowEditorHandle>(null);
  return (
    <KilasFlowEditor
      ref={editor}
      baseUrl={baseUrl}
      session={session}
      refreshSession={() => fetch('/api/embed-session', { method: 'POST' }).then((r) => r.json())}
      onWorkflowSaved={(event) => console.log('saved revision', event.revision)}
      onError={(error) => console.error(error)}
      style={{ height: 640 }}
    />
  );
}

function Runs({ session, baseUrl }) {
  return <KilasFlowExecutions baseUrl={baseUrl} session={session} filters={{ status: 'failed' }} onExecutionSelected={(e) => console.log(e.executionId)} />;
}

// A datastore session (datastoreId + datastore:read or datastore:write).
function Table({ tableSession, baseUrl }) {
  return <KilasFlowDatastore baseUrl={baseUrl} session={tableSession} onRowsChanged={(e) => console.log(e.change, e.count)} />;
}
```

The package entry is a client module (`'use client'`), so a Next.js App Router
page or another React Server Component can import and render the components.
Props that are functions (the callbacks, `refreshSession`) and a `ref` still
need a client component of your own around them, unless the function is a
Server Action.

## Props

| Prop | What it does |
| --- | --- |
| `baseUrl`, `session` | Required. The deployment and the session your backend minted. |
| `workflowId`, `locale`, `title`, `handshakeTimeoutMs` | As in `mountWorkflowEditor`. |
| `allowPopups` | Lets links in the frame open in a tab of their own, outside the sandbox. Off by default: a click on one then does nothing. |
| `executionId`, `commandTimeoutMs` | Editor only: open a run's trace; command timeout. |
| `filters` | Run list only: `{ status, trigger }` it opens with. |
| `refreshSession` | Called on `session-expiring` and `unauthorized`; its session is handed to the open frame. One refresh at a time. |
| `className`, `style` | The wrapper element. `frameClassName` is the iframe's class. |
| `onEvent` | Every event. Then one typed callback each: `onReady`, `onWorkflowSaved`, `onWorkflowPublished`, `onExecutionStarted`, `onExecutionFinished`, `onDirtyChange`, `onSessionExpiring`, `onUnauthorized`, `onExecutionSelected`, `onEditorError`. |
| `onError` | The component's own failure: refused mount, handshake timeout, a refresh that threw. Logged to the console when absent. |

A new `session` for the same workflow is handed to the open frame without a
reload, even one that arrives while the frame is still loading. A change to
anything that names a different frame (`baseUrl`, the workflow, `executionId`,
`locale`, `title`, `frameClassName`, `allowPopups`, `filters`, the timeouts)
remounts it.
Callbacks may change on every render; they never remount.

A `ref` on `<KilasFlowEditor>` reaches `iframe`, `save()`, `run()` and
`focusNode(id)`, which behave as on `MountedEditor`.

## The data table grid

`<KilasFlowDatastore>` takes a datastore session and mounts the grid with
`mountDatastore`. Its props are `baseUrl` and `session` (required),
`datastoreId`, `locale`, `title`, `frameClassName`, `allowPopups`, `className`,
`style`, `refreshSession`, `handshakeTimeoutMs` and `commandTimeoutMs`. Its callbacks are
`onEvent`, then `onReady`, `onRowsChanged`, `onSessionExpiring`,
`onUnauthorized` and `onGridError` (the grid's own `error` event), and `onError`
for the component's own failures, such as a workflow session it refused. A new
session for the same table is handed over without a reload; another table
remounts it. Its `ref` reaches `iframe` and `refresh()`, which rereads the table
after your backend changed rows.

Licensed under Apache-2.0, as the rest of KilasFlow.

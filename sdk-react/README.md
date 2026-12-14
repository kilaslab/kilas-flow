# @kilaslab/flow-react

React components for embedding the KilasFlow workflow editor and run history
in a host application. They wrap `mountWorkflowEditor` and `mountExecutions`
from [`@kilaslab/flow-sdk/browser`](../sdk/README.md).

> Not published to npm yet. Build it from this repository until the first
> release: `cd sdk && pnpm install && pnpm build`, then
> `cd sdk-react && pnpm install && pnpm build`.

```tsx
import { useRef } from 'react';
import { KilasFlowEditor, KilasFlowExecutions, type KilasFlowEditorHandle } from '@kilaslab/flow-react';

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
```

## Props

| Prop | What it does |
| --- | --- |
| `baseUrl`, `session` | Required. The deployment and the session your backend minted. |
| `workflowId`, `locale`, `title`, `handshakeTimeoutMs` | As in `mountWorkflowEditor`. |
| `executionId`, `commandTimeoutMs` | Editor only: open a run's trace; command timeout. |
| `filters` | Run list only: `{ status, trigger }` it opens with. |
| `refreshSession` | Called on `session-expiring` and `unauthorized`; its session is handed to the open frame. One refresh at a time. |
| `className`, `style` | The wrapper element. `frameClassName` is the iframe's class. |
| `onEvent` | Every event. Then one typed callback each: `onReady`, `onWorkflowSaved`, `onWorkflowPublished`, `onExecutionStarted`, `onExecutionFinished`, `onDirtyChange`, `onSessionExpiring`, `onUnauthorized`, `onExecutionSelected`, `onEditorError`. |
| `onError` | The component's own failure: refused mount, handshake timeout, a refresh that threw. Logged to the console when absent. |

A new `session` for the same workflow is handed to the open frame without a
reload, even one that arrives while the frame is still loading. A change to
anything that names a different frame (`baseUrl`, the workflow, `executionId`,
`locale`, `title`, `frameClassName`, `filters`, the timeouts) remounts it.
Callbacks may change on every render; they never remount.

A `ref` on `<KilasFlowEditor>` reaches `iframe`, `save()`, `run()` and
`focusNode(id)`, which behave as on `MountedEditor`.

Licensed under Apache-2.0, as the rest of KilasFlow.

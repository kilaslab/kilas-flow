# Orderly on Next.js

KilasFlow embedded in a Next.js 16 App Router app with `@kilaslab/flow-react`.
Start with [`../README.md`](../README.md): `node examples/setup.mjs` once, then

```sh
pnpm install
pnpm dev    # http://localhost:3000
```

Where things are:

| File | What it does |
| --- | --- |
| `lib/orderly/host.ts` | Every KilasFlow call: provisioning, the role-to-scope map, minting, host events, usage. Shared with the SvelteKit app. |
| `lib/server.ts` | One Orderly per process from the environment; the signed-in user from the cookie. |
| `app/actions.ts` | Server Functions: sign in and out, the session refreshers, the test order. |
| `app/(app)/automations/[id]/page.tsx` | Mints an editor session and renders `<KilasFlowEditor>` from a Server Component. |
| `app/(app)/automations/[id]/runs/page.tsx` | `<KilasFlowExecutions>` with the same kind of session. |
| `app/(app)/orders/page.tsx` | A datastore session and `<KilasFlowDatastore>`. |
| `components/automations.tsx` | The folder list and "New automation", called from the browser with a workspace session (`lib/orderly/workspace.ts`). |

`@kilaslab/flow-react` is a client module, so a Server Component renders the
components directly. The session is plain data, and `refreshSession` is a
Server Function bound to the workflow id, so the token refresh runs the same
authorization check as the first mint.

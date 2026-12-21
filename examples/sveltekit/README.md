# Orderly on SvelteKit

KilasFlow embedded in a SvelteKit 3 app with `@kilaslab/flow-svelte`.
Start with [`../README.md`](../README.md): `node examples/setup.mjs` once, then

```sh
pnpm install
pnpm dev    # http://localhost:3001
```

For a production build: `pnpm build`, then `node --env-file=.env build` with
`PORT=3001` and `ORIGIN=http://localhost:3001`.

Where things are:

| File | What it does |
| --- | --- |
| `src/lib/orderly/host.ts` | Every KilasFlow call: provisioning, the role-to-scope map, minting, host events, usage. Shared with the Next.js app. |
| `src/lib/server/orderly.ts` | One Orderly per process from the environment (declared in `src/env.ts`). |
| `src/hooks.server.ts` | The signed-in user from the cookie, on every request. |
| `src/routes/(app)/automations/[id]/+page.server.ts` | Mints an editor session after the host's own check; the page renders `<KilasFlowEditor>`. |
| `src/routes/api/sessions/+server.ts` | Mints a fresh session when a frame's token is about to expire. |
| `src/routes/(app)/orders/+page.svelte` | `<KilasFlowDatastore>` on a datastore session. |
| `src/routes/(app)/automations/+page.svelte` | The folder list and "New automation", called from the browser with a workspace session (`src/lib/orderly/workspace.ts`). |

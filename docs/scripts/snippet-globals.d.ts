// The names the type-checked documentation pages leave free, with the types a
// host would give them. `check-snippets.mjs` compiles every `js`/`ts` block of
// those pages against the SDK's sources with these in scope.
//
// Keep the types exact. A name declared as `any` would let a block that no
// longer matches the SDK pass.

type KilasFlowClient = import('@kilaslab/flow-sdk/server').KilasFlowClient;

/** A backend's environment. The SDK never reads it; the host passes values in. */
declare const process: { env: Record<string, string> };

// guides/saas-playbook.md
/** A client built with the operator key. */
declare const operator: KilasFlowClient;
/** A client built with one tenant's key. */
declare const client: KilasFlowClient;
declare const forTenant: (tenantApiKey: string) => KilasFlowClient;
/** The host's own secret manager. */
declare const secrets: { tenantKey(organisationId: string): Promise<string> };
declare const organisationId: string;
/** The host's signed-in user. */
declare const user: { id: string; name: string; organisationId: string };
declare const workflowId: string;
declare const versionId: string;
/** A secret the host is about to store as a credential. */
declare const token: string;
/** A domain object of the host, published as an event. */
declare const message: { id: string; [field: string]: unknown };
declare const KILASFLOW_URL: string;
/** The address `GET /workflows/{id}/webhooks` reported for the tool's trigger. */
declare const toolRoute: string;
declare const toolSecret: string;
declare const toolCallId: string;
declare const toolArguments: Record<string, unknown>;

/**
 * The SvelteKit side of host.ts: one Orderly per server process, configured
 * from the environment (declared in src/env.ts). Under src/lib/server, so
 * SvelteKit refuses to bundle it, or the API keys it reads, into the browser.
 */
import { ACME_API_KEY, APP_ORIGIN, BIRCH_API_KEY, KILASFLOW_PUBLIC_URL, KILASFLOW_URL, SESSION_SECRET } from '$app/env/private';
import { createOrderly, type Orderly } from '#lib/orderly/host.ts';

export const SESSION_COOKIE = 'orderly_session';

let instance: Orderly | undefined;

/** Built on first use, so a page that needs no KilasFlow call never builds it. */
export function orderly(): Orderly {
	instance ??= createOrderly({
		kilasflowUrl: KILASFLOW_URL,
		publicUrl: KILASFLOW_PUBLIC_URL ?? KILASFLOW_URL,
		appOrigin: APP_ORIGIN,
		sessionSecret: SESSION_SECRET,
		tenantKeys: { acme: ACME_API_KEY, birch: BIRCH_API_KEY }
	});
	return instance;
}

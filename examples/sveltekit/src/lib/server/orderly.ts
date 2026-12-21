/**
 * The SvelteKit side of host.ts: one Orderly per server process, configured
 * from the environment (declared in src/env.ts). Under src/lib/server, so
 * SvelteKit refuses to bundle it, or the API keys it reads, into the browser.
 */
import { ACME_API_KEY, APP_ORIGIN, BIRCH_API_KEY, KILASFLOW_PUBLIC_URL, KILASFLOW_URL, SESSION_SECRET } from '$app/env/private';
import { createOrderly, type Orderly } from '#lib/orderly/host.ts';

export const SESSION_COOKIE = 'orderly_session';

let instance: Orderly | undefined;

/**
 * Built on the first request (hooks.server.ts reads the signed-in user on
 * every request), so a build needs no secrets and a missing one fails the
 * first request with a message that names it.
 */
export function orderly(): Orderly {
	instance ??= createOrderly({
		kilasflowUrl: required('KILASFLOW_URL', KILASFLOW_URL),
		publicUrl: KILASFLOW_PUBLIC_URL ?? required('KILASFLOW_URL', KILASFLOW_URL),
		appOrigin: required('APP_ORIGIN', APP_ORIGIN),
		sessionSecret: required('SESSION_SECRET', SESSION_SECRET),
		tenantKeys: { acme: ACME_API_KEY, birch: BIRCH_API_KEY }
	});
	return instance;
}

function required(name: string, value: string | undefined): string {
	if (!value) throw new Error(`${name} is not set: run examples/setup.mjs, or copy .env.example to .env and fill it in`);
	return value;
}

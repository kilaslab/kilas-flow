/**
 * The control-plane half of the examples: create the two customers as
 * KilasFlow tenants and mint one API key for each, with the operator key.
 *
 * This is what a SaaS does in its own provisioning job when a customer signs
 * up. It runs with the operator key, which only the control plane holds; the
 * example apps themselves hold the tenant keys it returns, never the operator
 * key. No dependencies: the calls are plain HTTP, so the wire is visible.
 *
 * Used by setup.mjs and by e2e/examples/embed-examples.spec.ts.
 */

/** The customers both example apps serve. host.ts knows the same two slugs. */
export const TENANTS = [
	{ id: 'acme', name: 'Acme Coffee' },
	{ id: 'birch', name: 'Birch Books' }
];

/**
 * Makes sure every tenant exists and has a working key, reusing the keys in
 * `known` (from an earlier run) while they still work. Safe to run again: a
 * tenant that exists answers 409, and a key is minted only when the one on
 * file is missing or refused.
 *
 * @param {{ baseUrl: string, operatorKey: string, known?: Record<string, string>, label?: string }} options
 * @returns {Promise<Record<string, string>>} tenant id to API key
 */
export async function provisionTenants({ baseUrl, operatorKey, known = {}, label = 'orderly example' }) {
	const operator = (method, path, body) =>
		fetch(`${baseUrl}/api/v1${path}`, {
			method,
			headers: { Authorization: `Bearer ${operatorKey}`, 'Content-Type': 'application/json' },
			body: body === undefined ? undefined : JSON.stringify(body)
		});

	const keys = {};
	for (const tenant of TENANTS) {
		const created = await operator('POST', '/tenants', tenant);
		if (created.status !== 201 && created.status !== 409) {
			throw new Error(`creating tenant ${tenant.id} answered ${created.status}: ${await created.text()}`);
		}

		const existing = known[tenant.id];
		if (existing && (await keyWorks(baseUrl, existing))) {
			keys[tenant.id] = existing;
			continue;
		}
		// The token is shown once: whoever calls this stores it.
		const minted = await operator('POST', `/tenants/${tenant.id}/api-keys`, { label });
		if (minted.status !== 201) {
			throw new Error(`minting a key for ${tenant.id} answered ${minted.status}: ${await minted.text()}`);
		}
		keys[tenant.id] = (await minted.json()).token;
	}
	return keys;
}

async function keyWorks(baseUrl, key) {
	const response = await fetch(`${baseUrl}/api/v1/workflows`, { headers: { Authorization: `Bearer ${key}` } });
	return response.ok;
}

/** Waits until KilasFlow answers /api/v1/ready, up to `timeoutMs`. */
export async function waitForReady(baseUrl, timeoutMs = 120_000) {
	const deadline = Date.now() + timeoutMs;
	for (;;) {
		try {
			const response = await fetch(`${baseUrl}/api/v1/ready`, { signal: AbortSignal.timeout(2_000) });
			if (response.ok) return;
		} catch {
			// Not listening yet.
		}
		if (Date.now() > deadline) throw new Error(`KilasFlow at ${baseUrl} was not ready after ${timeoutMs / 1000}s`);
		await new Promise((resolve) => setTimeout(resolve, 1_000));
	}
}

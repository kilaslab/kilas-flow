import { ApiError } from '#lib/api/http.js';

/**
 * Reads the domain a workspace names for its API, with the rules the server
 * applies (endpointaddr.CheckHost), so a typo is caught under the field rather
 * than after a round trip. The server still decides: it also refuses the
 * instance's own hosts and a domain another workspace holds.
 */
export type HostProblem = 'invalid' | 'own';

export type HostCheck = { ok: true; host: string } | { ok: false; problem: HostProblem };

const LABEL = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
/** What a browser reads as an address ends in a number, as in 127.1 and 0x7f.1; no name does. */
const ADDRESS = /(?:^|\.)(?:0x[0-9a-f]*|\d[0-9a-f]*)$/;

/**
 * `raw` is what was typed; `pageHost` is the host this page was opened at,
 * which serves the dashboard and so cannot serve the API as well.
 */
export function checkHost(raw: string, pageHost: string): HostCheck {
	const host = raw.trim().toLowerCase().replace(/\.$/, '');
	const labels = host.split('.');
	if (host.length === 0 || host.length > 253 || host === 'localhost' || ADDRESS.test(host) || labels.length < 2 || !labels.every((label) => LABEL.test(label))) {
		return { ok: false, problem: 'invalid' };
	}
	if (host === pageHost.toLowerCase()) return { ok: false, problem: 'own' };
	return { ok: true, host };
}

/** The DNS record that shows a domain is the workspace's own. */
export interface HostProof {
	type: string;
	name: string;
	value: string;
}

/**
 * The record the server asks for when it refuses a domain that is not proven
 * yet, or null for every other answer.
 */
export function proofAsked(error: unknown): HostProof | null {
	const value = error instanceof ApiError ? error.problem?.errors?.[0]?.value : undefined;
	if (typeof value !== 'object' || value === null) return null;
	const { type, name, value: content } = value as Record<string, unknown>;
	return typeof type === 'string' && typeof name === 'string' && typeof content === 'string' ? { type, name, value: content } : null;
}

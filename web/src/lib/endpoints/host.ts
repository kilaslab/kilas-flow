/**
 * Reads the domain a workspace names for its API, with the rules the server
 * applies (endpointaddr.CheckHost), so a typo is caught under the field rather
 * than after a round trip. The server still decides: it also refuses the
 * instance's own hosts and a domain another workspace holds.
 */
export type HostProblem = 'invalid' | 'own';

export type HostCheck = { ok: true; host: string } | { ok: false; problem: HostProblem };

const LABEL = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const IPV4 = /^\d+(?:\.\d+){3}$/;

/**
 * `raw` is what was typed; `pageHost` is the host this page was opened at,
 * which serves the dashboard and so cannot serve the API as well.
 */
export function checkHost(raw: string, pageHost: string): HostCheck {
	const host = raw.trim().toLowerCase().replace(/\.$/, '');
	const labels = host.split('.');
	if (host.length === 0 || host.length > 253 || host === 'localhost' || IPV4.test(host) || labels.length < 2 || !labels.every((label) => LABEL.test(label))) {
		return { ok: false, problem: 'invalid' };
	}
	if (host === pageHost.toLowerCase()) return { ok: false, problem: 'own' };
	return { ok: true, host };
}

import type { CredentialResource, Field, PropertyOption } from '$lib/api/generated/models';

/**
 * The control one credential field is edited with.
 *
 * The catalogue names a kind per field; this is that kind read together with
 * masking, which only a single-line text field can honour. A JSON template or
 * a PEM key has to be seen to be checked, so those are never masked: a secret
 * one is simply not sent back once it is stored.
 */
export type FieldControl = 'text' | 'password' | 'number' | 'select' | 'switch' | 'json' | 'textarea';

export function fieldControl(field: Pick<Field, 'kind' | 'secret' | 'masked'>): FieldControl {
	switch (field.kind) {
		case 'number':
			return 'number';
		case 'boolean':
			return 'switch';
		case 'options':
			return 'select';
		case 'json':
			return 'json';
		case 'multiline':
			return 'textarea';
		default:
			return field.secret || field.masked ? 'password' : 'text';
	}
}

/**
 * The choices a select offers: the declared ones, plus the value the
 * credential already holds when that is not among them.
 *
 * These fields were free text before they had options, so a stored credential
 * can hold a value the list does not name. Offering it keeps the select from
 * showing, and then saving, a different value than the one stored.
 */
export function selectOptions(
	field: Pick<Field, 'options'>,
	current: string
): { options: PropertyOption[]; unlisted: string | null } {
	const options = field.options ?? [];
	if (current === '' || options.some((option) => option.value === current)) return { options, unlisted: null };
	return { options, unlisted: current };
}

/**
 * A stored boolean field read the way the server reads it (dialtest.go's
 * boolField), so the switch shows what a connection will actually do.
 */
export function booleanValue(value: string | undefined): boolean {
	return ['true', '1', 'yes', 'on'].includes((value ?? '').trim().toLowerCase());
}

/** Why a JSON field's text does not parse, or null when it does or is empty. */
export function jsonProblem(text: string): string | null {
	if (text.trim() === '') return null;
	try {
		JSON.parse(text);
		return null;
	} catch (cause) {
		return cause instanceof Error ? cause.message : String(cause);
	}
}

/**
 * What a form cannot be saved with, per field key: a required field left
 * empty, or a JSON field that does not parse. A stored secret left untouched
 * is not empty: it keeps its stored value.
 */
export type FieldProblem = { kind: 'required' } | { kind: 'json'; detail: string };

export function fieldProblems(
	fields: readonly Pick<Field, 'key' | 'kind' | 'required'>[],
	values: Record<string, string>,
	keepsStored: (key: string) => boolean
): Record<string, FieldProblem> {
	const problems: Record<string, FieldProblem> = {};
	for (const field of fields) {
		const value = values[field.key] ?? '';
		if (keepsStored(field.key)) continue;
		if (field.required && value.trim() === '') {
			problems[field.key] = { kind: 'required' };
			continue;
		}
		if (field.kind === 'json') {
			const detail = jsonProblem(value);
			if (detail !== null) problems[field.key] = { kind: 'json', detail };
		}
	}
	return problems;
}

/**
 * Who can reach an OAuth redirect URL.
 *
 * The URL is built from the address the dashboard was opened at when no
 * public URL is configured, so on a laptop or a LAN it names a place the
 * provider's sign-in cannot return to from anywhere else. `loopback` works
 * only in a browser on the server's own machine; `private` is an address
 * Google refuses as a redirect URI outright.
 */
export type RedirectReach = 'public' | 'loopback' | 'private';

export function redirectReach(redirectUrl: string): RedirectReach {
	let host: string;
	try {
		host = new URL(redirectUrl).hostname.toLowerCase();
	} catch {
		return 'public';
	}
	host = host.replace(/^\[|\]$/g, '');
	if (host === 'localhost' || host.endsWith('.localhost') || host === '::1' || /^127(\.\d{1,3}){3}$/.test(host)) {
		return 'loopback';
	}
	const octets = /^(\d{1,3})\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(host);
	if (octets) {
		const [first, second] = [Number(octets[1]), Number(octets[2])];
		const privateRange =
			first === 10 || (first === 172 && second >= 16 && second <= 31) || (first === 192 && second === 168) || (first === 169 && second === 254);
		return privateRange ? 'private' : 'public';
	}
	// Unique-local and link-local IPv6, and the names that only resolve
	// inside a network.
	if (/^f[cd][0-9a-f]{2}:/.test(host) || /^fe[89ab][0-9a-f]:/.test(host)) return 'private';
	const bareName = !host.includes('.') && !host.includes(':');
	if (host.endsWith('.local') || host.endsWith('.internal') || host.endsWith('.lan') || bareName) return 'private';
	return 'public';
}

/**
 * Whether an OAuth credential has an account signed in, or null for a type
 * that does not sign in through OAuth (the server leaves the flag out).
 */
export function connectionState(credential: Pick<CredentialResource, 'connected'> | null | undefined): 'connected' | 'not-connected' | null {
	if (!credential || credential.connected === undefined) return null;
	return credential.connected ? 'connected' : 'not-connected';
}

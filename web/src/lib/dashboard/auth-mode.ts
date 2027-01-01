import { getMe, getSetup } from '#lib/api/generated/auth/auth.js';
import type { PrincipalResource, SetupOutputBody } from '#lib/api/generated/models/index.js';
import { getHealth } from '#lib/api/generated/system/system.js';
import { isRecord } from '#lib/type-guards.js';

/**
 * Whether this instance requires a credential, and who is signed in.
 *
 * The SPA used to learn "auth is off" by calling /auth/me and reading the 401,
 * so every page of a default install logged a failed request (BUG-719gaz). The
 * public health probe now says it outright (`authEnabled`), and /auth/me is
 * only asked once the probe says there is someone to ask about.
 */

/** The part of a generated-client response this module reads. */
type Answer = { status: number; data: unknown };

export interface AuthModeDeps {
	health: () => Promise<Answer>;
	me: () => Promise<Answer>;
}

export interface AuthMode {
	/**
	 * Read once per page load. The server starts asking for a sign-in when its
	 * owner account is created; the page that does it loads the app anew, and
	 * any other open one is sent to /login by its next request.
	 */
	authEnabled(): Promise<boolean>;
	/** The signed-in principal, or null when auth is off or nobody is signed in. */
	principal(): Promise<PrincipalResource | null>;
	/**
	 * Whose the things a page keeps in this browser are: the signed-in person's
	 * id, '' on a server without a sign-in, and null when it is not known, where
	 * nothing may be kept.
	 */
	callerId(): Promise<string | null>;
}

export function createAuthMode(deps: AuthModeDeps): AuthMode {
	let known: Promise<boolean> | null = null;

	async function probe(): Promise<boolean> {
		try {
			const response = await deps.health();
			const body = response.data;
			if (response.status === 200 && isRecord(body) && typeof body.authEnabled === 'boolean') {
				return body.authEnabled;
			}
		} catch {
			// Falls through to the conservative answer below.
		}
		// An unreadable probe answers "on": the sign-in flow stays reachable,
		// and the next call asks again instead of keeping the guess.
		known = null;
		return true;
	}

	function authEnabled(): Promise<boolean> {
		known ??= probe();
		return known;
	}

	async function principal(): Promise<PrincipalResource | null> {
		if (!(await authEnabled())) return null;
		try {
			const response = await deps.me();
			return response.status === 200 && isRecord(response.data)
				? (response.data as unknown as PrincipalResource)
				: null;
		} catch {
			return null;
		}
	}

	async function callerId(): Promise<string | null> {
		if (!(await authEnabled())) return '';
		const signedIn = await principal();
		return signedIn?.userId ?? signedIn?.keyId ?? null;
	}

	return { authEnabled, principal, callerId };
}

/** The app-wide instance, backed by the generated client. */
export const authMode = createAuthMode({ health: () => getHealth(), me: () => getMe() });

/**
 * Where a sign-in, or a skipped one, lands: the `next` path when it stays
 * inside the app, the workflows list otherwise. A protocol-relative `//host`
 * would leave the app, so it is refused like an absolute URL.
 */
export function safeNext(next: string | null): string {
	const home = '/app/workflows';
	if (!next?.startsWith('/')) return home;
	// Read as a browser reads it: it takes "/\host" and "/<tab>/host" for "//host".
	const inside = 'http://inside.invalid';
	try {
		const target = new URL(next, inside);
		// "/.//host" stays inside here and has a path that leaves when it is read again.
		return target.origin === inside && !target.pathname.startsWith('//') ? target.pathname + target.search + target.hash : home;
	} catch {
		return home;
	}
}

/**
 * What this server still needs before it has an owner: a new one waits for the
 * account, one that runs without a sign-in invites it. Null when the server
 * did not say.
 */
export async function readSetup(): Promise<SetupOutputBody | null> {
	try {
		const response = await getSetup();
		return response.status === 200 ? response.data : null;
	} catch {
		return null;
	}
}

/**
 * The setup code a link from the server's log carries in its fragment. The
 * fragment is taken out of the address at once: it never reaches a server, and
 * this keeps it out of the history entry and of anything the person copies.
 */
export function takeSetupCode(location: Location, history: History): string {
	const code = location.hash.replace(/^#/, '');
	if (code) history.replaceState(history.state, '', location.pathname + location.search);
	return code;
}

/** A plain HTTP page that is not on this computer: what is typed can be read on the way. */
export function isExposedPage(): boolean {
	return typeof window !== 'undefined' && !window.isSecureContext;
}

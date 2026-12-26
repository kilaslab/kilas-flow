/**
 * Embed session handshake.
 *
 * Third-party cookies are unreliable, so the host page mints a session on its
 * backend and hands the token to this iframe over `postMessage`. Every message
 * is checked against `event.origin` before it is read, and every reply names
 * an exact target origin — `'*'` is never used, because it would broadcast the
 * frame's state to whatever page happened to embed it.
 */

import { setEmbedToken } from '#lib/api/http.js';
import * as m from '#lib/paraglide/messages.js';
import { baseLocale, isLocale, type Locale } from '#lib/paraglide/runtime.js';
import { setLocale } from '#lib/i18n/locale.svelte.js';

export type EmbedTheme = 'light' | 'dark' | 'system';
export type EmbedFontFamily = 'default' | 'system' | 'serif';

export type EmbedBranding = {
	name?: string;
	logoUrl?: string;
	accent?: string;
	hideRun?: boolean;
	hideSave?: boolean;
	/** light, dark, or system to follow the viewer's colour-scheme preference. */
	theme?: EmbedTheme;
	/** A family from a fixed list; fonts are never loaded from elsewhere. */
	fontFamily?: EmbedFontFamily;
	/** Corner radius of surfaces in pixels, 0 to 16. */
	radius?: number;
};

/** The largest radius a session may ask for, matching the server's bound. */
export const EMBED_RADIUS_MAX = 16;

/**
 * What a frame is open on. The editor, the trace and the run list are open on
 * a workflow; the data table grid (FEAT-9ep5pw) is open on one datastore. A
 * bare string is a workflow id, which is how every workflow surface names it.
 */
export type EmbedSubject = { kind: 'workflow'; id: string } | { kind: 'datastore'; id: string };

/** Reads a frame's subject, where a bare string is a workflow id. */
export function embedSubject(subject: string | EmbedSubject): EmbedSubject {
	return typeof subject === 'string' ? { kind: 'workflow', id: subject } : subject;
}

/** The subject as the protocol messages carry it: `{ workflowId }` or `{ datastoreId }`. */
export function subjectFields(subject: string | EmbedSubject): { workflowId: string } | { datastoreId: string } {
	const resolved = embedSubject(subject);
	return resolved.kind === 'workflow' ? { workflowId: resolved.id } : { datastoreId: resolved.id };
}

/** The scopes a datastore session is minted with, mirroring internal/embed. */
export const SCOPE_DATASTORE_READ = 'datastore:read';
export const SCOPE_DATASTORE_WRITE = 'datastore:write';

export type EmbedSession = {
	token: string;
	/** The workflow the frame is open on; empty on a datastore session. */
	workflowId: string;
	/** The table the data table grid is open on; absent on a workflow session. */
	datastoreId?: string;
	scopes: string[];
	branding: EmbedBranding;
	/**
	 * The language the host asked its editor to speak, already checked against
	 * the catalogs this build carries. It is a preference rather than an
	 * authorization, so an absent or unsupported tag resolves to the base
	 * locale instead of failing the handshake.
	 */
	locale: Locale;
	origin: string;
	/**
	 * When this token stops working, as epoch milliseconds. Null when the host
	 * did not say — a session message without `expiresAt` cannot be warned
	 * about, only refused once the server has refused it.
	 */
	expiresAt: number | null;
	/** Every run this session starts is a test run; the server holds it to that. */
	testRuns?: boolean;
};

/**
 * The postMessage protocol this frame speaks.
 *
 * 1 is the original handshake: `embed-ready` answered by one
 * `embed-session`, then editor events only. 2 adds the token refresh without
 * reload (`expiresAt`, a repeat `embed-session`), the `session-expiring`,
 * `unauthorized`, `dirty-changed` and `error` events, and the host commands
 * with their `command-result` replies. The frame announces its version with
 * `embed-ready` and ignores unknown fields on every message it reads, so an
 * older host keeps working against a newer frame.
 */
export const EMBED_PROTOCOL_VERSION = 2;

/** How long before expiry the host is told to refresh, in milliseconds. */
export const EXPIRY_NOTICE_MS = 60_000;

/** The soonest a session that replaced another is warned about. */
export const RENEWED_NOTICE_MIN_MS = 5_000;

/**
 * When to warn the host that this session is running out.
 *
 * Pure on purpose: the effect that owns the timer only posts the message, so
 * the arithmetic is testable without a component tree. A session already
 * inside the warning window (or past its expiry) warns immediately — the host
 * still has a refresh to do, whenever it starts.
 *
 * Not so one the host has just handed over in answer to a warning (`renewed`):
 * warned about at once, it would be answered with the next, as fast as the host
 * can make them. A host may mint sessions of less than a minute, whose half is
 * then the time to ask. A reader's clock may be so far ahead that every session
 * looks over: the host is asked once a minute, since when it is over can't be
 * told from here.
 */
export function expiryNoticePlan(expiresAt: number, now: number, renewed = false): { delayMs: number } | null {
	if (!Number.isFinite(expiresAt)) return null;
	const left = expiresAt - now;
	if (left > EXPIRY_NOTICE_MS) return { delayMs: left - EXPIRY_NOTICE_MS };
	if (!renewed) return { delayMs: 0 };
	return { delayMs: left > 0 ? Math.max(RENEWED_NOTICE_MIN_MS, left / 2) : EXPIRY_NOTICE_MS };
}

/** Reads the host's `expiresAt` (an ISO timestamp) as epoch milliseconds. */
export function parseExpiry(value: unknown): number | null {
	if (typeof value !== 'string' || value === '') return null;
	const parsed = Date.parse(value);
	return Number.isNaN(parsed) ? null : parsed;
}

const MESSAGE_TYPE = 'kilasflow:embed-session';
const READY_TYPE = 'kilasflow:embed-ready';
const EXPIRING_TYPE = 'kilasflow:session-expiring';
const ERROR_TYPE = 'kilasflow:error';

/**
 * The parent's origin, taken from `document.referrer`.
 *
 * `window.parent.origin` is unreadable cross-origin, so the referrer is the
 * only origin the frame can learn before the first message. It is treated as a
 * candidate to compare against, never as proof of anything: a message is
 * accepted only when its own `event.origin` matches.
 */
export function parentOrigin(): string {
	try {
		if (!document.referrer) return '';
		return new URL(document.referrer).origin;
	} catch {
		return '';
	}
}

/** True when this document is framed by another page. */
export function isFramed(): boolean {
	try {
		return window.self !== window.top;
	} catch {
		// A cross-origin frame throws on the comparison, which is itself the
		// answer: something is framing us.
		return true;
	}
}

/**
 * Publishing from inside an embedded editor.
 *
 * Publishing pins a revision as the version production traffic runs, so it is
 * not part of `workflow:write`: a white-label host that wants its own
 * customers to publish mints this scope on purpose, and the server refuses a
 * publish from any session without it (`permits` in the embed middleware).
 */
export const SCOPE_PUBLISH = 'workflow:publish';

/**
 * Activating and deactivating from inside an embedded editor.
 *
 * Activation registers the workflow's triggers — a webhook endpoint for the
 * whole deployment among them — so it is an owner action unless the host mints
 * this scope. With it, the request reaches the same handler the dashboard's
 * does and meets the same compiler. Neither this nor publish implies the
 * other.
 */
export const SCOPE_ACTIVATE = 'workflow:activate';

/**
 * The scopes that carry `workflow:read` with them, mirroring `impliesRead` in
 * internal/embed/embed.go so the two halves agree on what a session can load.
 */
const IMPLIES_READ = ['workflow:write', 'workflow:run', SCOPE_PUBLISH, SCOPE_ACTIVATE];

export function scopeAllows(session: EmbedSession | null, scope: string): boolean {
	if (!session) return false;
	if (session.scopes.includes(scope)) return true;
	if (scope === 'workflow:read') {
		return IMPLIES_READ.some((held) => session.scopes.includes(held));
	}
	// datastore:write implies datastore:read and nothing else, as on the server.
	if (scope === SCOPE_DATASTORE_READ) return session.scopes.includes(SCOPE_DATASTORE_WRITE);
	return false;
}

/** Which of the editor's controls a session can use. */
export type EmbedControls = {
	canRead: boolean;
	canWrite: boolean;
	canRun: boolean;
	canPublish: boolean;
	canActivate: boolean;
};

/**
 * The editor's controls, each on its own scope.
 *
 * These decide only what is worth showing. The server's embed middleware
 * draws the same lines and is what actually refuses a request, so a control
 * shown by mistake costs a refusal rather than an authority.
 */
export function embedControls(session: EmbedSession | null): EmbedControls {
	return {
		canRead: scopeAllows(session, 'workflow:read'),
		canWrite: scopeAllows(session, 'workflow:write'),
		canRun: scopeAllows(session, 'workflow:run'),
		canPublish: scopeAllows(session, SCOPE_PUBLISH),
		canActivate: scopeAllows(session, SCOPE_ACTIVATE)
	};
}

/**
 * Why a session message was refused.
 *
 * `notSessionMessage` marks a message that was not ours at all — a host page
 * may post anything — so the handshake keeps waiting for the real one instead
 * of failing. The rest are genuine refusals of our own message, and `error` is
 * what the frame shows for them.
 */
export type EmbedSessionRefusal = { error: string; notSessionMessage?: true };

/**
 * Accepts the host's session message, or says why it cannot.
 *
 * The token is attached *before* the session is handed back, and that order is
 * the whole point: the editor mounts on the render the session appears in and
 * fires its first three queries from that mount's effects, which run after
 * this function has returned. A page-level `$effect` that called
 * `setEmbedToken` looked equivalent and was not — it ran after its children's,
 * so the workflow, node-catalogue and credential requests all went out without
 * the header and the frame answered 401 to every one of them.
 *
 * The locale is resolved here rather than trusted: `isLocale` is the generated
 * runtime's own check against the catalog list, so the frame has one locale
 * list and no second regex. A host that sends a tag this build does not carry,
 * or sends something that is not a string at all, gets the base locale — its
 * language is a preference, not something worth refusing an editor over.
 */
export function acceptEmbedSession(
	data: Record<string, unknown> | null,
	expected: string | EmbedSubject,
	origin: string,
	attachToken: (token: string | null, parent: string | null) => void = setEmbedToken
): { session: EmbedSession } | EmbedSessionRefusal {
	if (!data || data.type !== MESSAGE_TYPE) return { error: m.embed_not_session_message(), notSessionMessage: true };

	const token = typeof data.token === 'string' ? data.token : '';
	const scopes = Array.isArray(data.scopes) ? data.scopes.filter((scope): scope is string => typeof scope === 'string') : [];
	if (!token || scopes.length === 0) return { error: m.embed_session_incomplete() };

	const subject = embedSubject(expected);
	const namedWorkflow = typeof data.workflowId === 'string' && data.workflowId !== '' ? data.workflowId : null;
	const namedDatastore = typeof data.datastoreId === 'string' && data.datastoreId !== '' ? data.datastoreId : null;
	const datastoreScoped = scopes.some((scope) => scope === SCOPE_DATASTORE_READ || scope === SCOPE_DATASTORE_WRITE);
	if (subject.kind === 'workflow') {
		// The frame is loaded at /embed/:workflowID, so a token for another
		// workflow is a host mistake worth naming rather than silently letting
		// the server reject every call. A datastore session has no business on
		// a workflow surface at all, whatever workflow the message names: the
		// host SDK puts the frame's own workflowId on every session message,
		// a setSession swap included, and the server never mints datastore
		// scopes onto a workflow session, so a datastore scope is enough to
		// tell.
		if (namedDatastore !== null || datastoreScoped) return { error: m.embed_session_other_subject() };
		const tokenWorkflow = namedWorkflow ?? subject.id;
		if (tokenWorkflow !== subject.id) return { error: m.embed_session_other_workflow() };
	} else {
		// The grid at /embed/datastores/:id opens exactly the table its URL
		// names, for a session that says it is for that table and carries a
		// datastore scope. A workflow session, a session for another table, or
		// one that names no table is refused here rather than left to fail on
		// every request: the server's confinement is the authority, this is
		// the frame naming the mistake (FEAT-9ep5pw).
		if (namedWorkflow !== null || !datastoreScoped) return { error: m.embed_session_other_subject() };
		if (namedDatastore !== subject.id) return { error: m.embed_session_other_datastore() };
	}

	const locale = isLocale(typeof data.locale === 'string' ? data.locale : '') ? (data.locale as Locale) : baseLocale;

	// The parent goes with it: the frame's writes carry KilasFlow's origin, and
	// the server accepts that only alongside the host this frame verified.
	attachToken(token, origin);
	return {
		session: {
			token,
			workflowId: subject.kind === 'workflow' ? subject.id : '',
			...(subject.kind === 'datastore' ? { datastoreId: subject.id } : {}),
			scopes,
			branding: sanitizeBranding(data.branding),
			locale,
			origin,
			expiresAt: parseExpiry(data.expiresAt),
			...(data.testRuns === true ? { testRuns: true } : {})
		}
	};
}

/**
 * Listens for the host's session message.
 *
 * Returns reactive state rather than a promise so the page can render a
 * waiting state, then a denial, then the editor.
 *
 * The listener stays up for the frame's whole life, so a second session
 * message — a host refreshing an expiring token over protocol v2 — swaps the
 * token in place: `session` changes identity, the token is re-attached, and
 * the editor (which is not keyed on the session object) keeps its canvas,
 * selection and viewport. Only the host can mint a replacement, which is why
 * the frame warns it with `kilasflow:session-expiring` instead of reloading.
 */
export function embedSession(subjectOf: () => string | EmbedSubject) {
	let session = $state<EmbedSession | null>(null);
	let error = $state<string | null>(null);
	let waiting = $state(true);

	$effect(() => {
		const expected = embedSubject(subjectOf());
		const expectedOrigin = parentOrigin();

		if (!isFramed()) {
			error = m.embed_host_only();
			waiting = false;
			return;
		}
		if (!expectedOrigin) {
			error = m.embed_page_unidentified();
			waiting = false;
			return;
		}

		function onMessage(event: MessageEvent) {
			// The origin check comes first, before the payload is inspected at
			// all: an attacker-framed page must not be able to reach any of the
			// parsing below.
			if (event.origin !== expectedOrigin) return;

			const accepted = acceptEmbedSession(event.data as Record<string, unknown> | null, expected, expectedOrigin);
			if ('error' in accepted) {
				// A message that is not ours leaves the handshake still waiting
				// for the real one.
				if (accepted.notSessionMessage) return;
				if (session) {
					// A renewal that cannot be used says so to the host and leaves the
					// frame as it is: what the reader has not saved is in there.
					window.parent.postMessage({ type: ERROR_TYPE, ...subjectFields(expected), code: 'session-refused', message: accepted.error }, expectedOrigin);
					return;
				}
				error = accepted.error;
				waiting = false;
				return;
			}

			// Before the session is published, for the same reason the token is
			// attached inside `acceptEmbedSession`: the editor mounts on the
			// render this session appears in, so a locale applied afterwards
			// would paint one language and then swap it.
			setLocale(accepted.session.locale);
			session = accepted.session;
			error = null;
			waiting = false;
		}

		window.addEventListener('message', onMessage);
		// The target origin is explicit. '*' would announce readiness to
		// whatever page framed this one. The protocol version rides along so
		// the host knows which half of the vocabulary it may use.
		window.parent.postMessage({ type: READY_TYPE, ...subjectFields(expected), protocol: EMBED_PROTOCOL_VERSION }, expectedOrigin);

		const timeout = setTimeout(() => {
			if (!session) {
				error = m.embed_no_session_from_host();
				waiting = false;
			}
		}, 10_000);

		return () => {
			window.removeEventListener('message', onMessage);
			clearTimeout(timeout);
			// The frame is gone: nothing may answer with the token afterwards.
			setEmbedToken(null);
		};
	});

	// Warns the host while it can still do something about it: sixty seconds
	// before the token expires, the frame posts `session-expiring` so the host
	// can mint a replacement and `setSession` it over the same channel. A
	// session that arrives already inside the window warns at once, and a
	// refresh reschedules the timer for the new expiry.
	let first: EmbedSession | null = null;
	$effect(() => {
		const current = session;
		first ??= current;
		const expiresAt = current?.expiresAt;
		if (!current || expiresAt === null || expiresAt === undefined) return;
		const plan = expiryNoticePlan(expiresAt, Date.now(), current !== first);
		if (!plan) return;
		const origin = current.origin;
		const subject = sessionSubject(current);
		const timer = setTimeout(() => {
			window.parent.postMessage(
				{ type: EXPIRING_TYPE, protocol: EMBED_PROTOCOL_VERSION, ...subjectFields(subject), expiresAt: new Date(expiresAt).toISOString() },
				origin
			);
		}, plan.delayMs);
		return () => clearTimeout(timer);
	});

	return {
		get session() {
			return session;
		},
		get error() {
			return error;
		},
		get waiting() {
			return waiting;
		}
	};
}

/** The subject an accepted session is open on. */
export function sessionSubject(session: EmbedSession): EmbedSubject {
	return session.datastoreId ? { kind: 'datastore', id: session.datastoreId } : { kind: 'workflow', id: session.workflowId };
}

/**
 * Keeps only the branding shapes the frame knows how to render.
 *
 * The server already validates these, but the token arrives through the host's
 * browser, so the frame re-checks rather than trusting whatever the parent
 * chose to send.
 */
export function sanitizeBranding(value: unknown): EmbedBranding {
	if (!value || typeof value !== 'object') return {};
	const raw = value as Record<string, unknown>;
	const branding: EmbedBranding = {};

	if (typeof raw.name === 'string' && /^[\p{L}\p{N} .,'&()\-_]{1,60}$/u.test(raw.name)) {
		branding.name = raw.name;
	}
	if (typeof raw.logoUrl === 'string') {
		try {
			const url = new URL(raw.logoUrl);
			// Only https. A javascript: or data: URL in an img src is the
			// classic way markup injection arrives through a "safe" field.
			if (url.protocol === 'https:') branding.logoUrl = url.toString();
		} catch {
			// Not a URL; drop it.
		}
	}
	if (typeof raw.accent === 'string' && /^(#[0-9a-fA-F]{3,8}|oklch\([0-9a-zA-Z%.\s/]+\)|rgb\([0-9,\s%.]+\)|[a-zA-Z]{3,20})$/.test(raw.accent)) {
		branding.accent = raw.accent;
	}
	branding.hideRun = raw.hideRun === true;
	branding.hideSave = raw.hideSave === true;
	if (raw.theme === 'light' || raw.theme === 'dark' || raw.theme === 'system') {
		branding.theme = raw.theme;
	}
	if (raw.fontFamily === 'default' || raw.fontFamily === 'system' || raw.fontFamily === 'serif') {
		branding.fontFamily = raw.fontFamily;
	}
	if (typeof raw.radius === 'number' && Number.isInteger(raw.radius) && raw.radius >= 0 && raw.radius <= EMBED_RADIUS_MAX) {
		branding.radius = raw.radius;
	}
	return branding;
}

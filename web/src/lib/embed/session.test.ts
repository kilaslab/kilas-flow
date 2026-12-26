import { afterEach, describe, expect, it, vi } from 'vitest';

import { apiDownload, apiFetch, setEmbedToken } from '#lib/api/http.js';
import {
	SCOPE_ACTIVATE,
	SCOPE_PUBLISH,
	EMBED_PROTOCOL_VERSION,
	acceptEmbedSession,
	embedControls,
	expiryNoticePlan,
	parseExpiry,
	sanitizeBranding,
	scopeAllows,
	type EmbedSession
} from './session.svelte';

function session(scopes: string[]): EmbedSession {
	return { token: 't', workflowId: 'wf-1', scopes, branding: {}, locale: 'en', origin: 'https://host.example', expiresAt: null };
}

describe('scopeAllows', () => {
	it('mirrors the server rule that write and run imply read', () => {
		expect(scopeAllows(session(['workflow:read']), 'workflow:read')).toBe(true);
		expect(scopeAllows(session(['workflow:write']), 'workflow:read')).toBe(true);
		expect(scopeAllows(session(['workflow:run']), 'workflow:read')).toBe(true);
	});

	it('does not let read imply anything else', () => {
		expect(scopeAllows(session(['workflow:read']), 'workflow:write')).toBe(false);
		expect(scopeAllows(session(['workflow:read']), 'workflow:run')).toBe(false);
		// Write must not imply run: saving and executing are separate grants.
		expect(scopeAllows(session(['workflow:write']), 'workflow:run')).toBe(false);
	});

	it('allows nothing without a session', () => {
		expect(scopeAllows(null, 'workflow:read')).toBe(false);
	});

	it('lets an ordinary session browse and diff history on its read scope', () => {
		expect(scopeAllows(session(['workflow:read']), 'workflow:read')).toBe(true);
	});

	it('needs the write scope to restore a revision', () => {
		expect(scopeAllows(session(['workflow:read']), 'workflow:write')).toBe(false);
		expect(scopeAllows(session(['workflow:write']), 'workflow:write')).toBe(true);
	});

	it('refuses publishing and activation to the everyday editor scopes', () => {
		// Publishing pins the revision production traffic runs and activation
		// turns the workflow on, so each is a grant of its own: no combination
		// of read, write and run adds up to either, exactly as on the server.
		for (const scopes of [['workflow:read'], ['workflow:write'], ['workflow:run'], ['workflow:read', 'workflow:write', 'workflow:run']]) {
			expect(scopeAllows(session(scopes), SCOPE_PUBLISH)).toBe(false);
			expect(scopeAllows(session(scopes), SCOPE_ACTIVATE)).toBe(false);
		}
	});

	it('names the scopes the server mints', () => {
		expect(SCOPE_PUBLISH).toBe('workflow:publish');
		expect(SCOPE_ACTIVATE).toBe('workflow:activate');
	});

	it('permits publishing only to a session minted with the publish scope', () => {
		expect(scopeAllows(session([SCOPE_PUBLISH]), SCOPE_PUBLISH)).toBe(true);
		expect(scopeAllows(session([SCOPE_ACTIVATE]), SCOPE_PUBLISH)).toBe(false);
	});

	it('permits activation only to a session minted with the activate scope', () => {
		expect(scopeAllows(session([SCOPE_ACTIVATE]), SCOPE_ACTIVATE)).toBe(true);
		expect(scopeAllows(session([SCOPE_PUBLISH]), SCOPE_ACTIVATE)).toBe(false);
	});

	it('lets publish and activate imply read, the way write and run already do', () => {
		expect(scopeAllows(session([SCOPE_PUBLISH]), 'workflow:read')).toBe(true);
		expect(scopeAllows(session([SCOPE_ACTIVATE]), 'workflow:read')).toBe(true);
	});

	it('does not let publish or activate imply write or run', () => {
		// Publishing an existing revision and rewriting the canvas are separate
		// grants: a host may want the first without the second.
		for (const scope of [SCOPE_PUBLISH, SCOPE_ACTIVATE]) {
			expect(scopeAllows(session([scope]), 'workflow:write')).toBe(false);
			expect(scopeAllows(session([scope]), 'workflow:run')).toBe(false);
		}
	});
});

describe('embedControls', () => {
	it('keeps publish and activation hidden from an ordinary editor session', () => {
		expect(embedControls(session(['workflow:read', 'workflow:write', 'workflow:run']))).toEqual({
			canRead: true,
			canWrite: true,
			canRun: true,
			canPublish: false,
			canActivate: false
		});
	});

	it('shows the publish controls on the publish scope alone', () => {
		expect(embedControls(session(['workflow:write', SCOPE_PUBLISH]))).toEqual({
			canRead: true,
			canWrite: true,
			canRun: false,
			canPublish: true,
			canActivate: false
		});
	});

	it('shows the activation controls on the activate scope alone', () => {
		expect(embedControls(session([SCOPE_ACTIVATE]))).toEqual({
			canRead: true,
			canWrite: false,
			canRun: false,
			canPublish: false,
			canActivate: true
		});
	});

	it('shows both when the host grants both', () => {
		const controls = embedControls(session(['workflow:read', SCOPE_PUBLISH, SCOPE_ACTIVATE]));
		expect(controls.canPublish).toBe(true);
		expect(controls.canActivate).toBe(true);
	});
});

describe('sanitizeBranding', () => {
	it('keeps values the frame knows how to render', () => {
		expect(
			sanitizeBranding({ name: 'Acme Flows', logoUrl: 'https://cdn.example/logo.png', accent: '#0ea5e9', hideRun: true })
		).toEqual({
			name: 'Acme Flows',
			logoUrl: 'https://cdn.example/logo.png',
			accent: '#0ea5e9',
			hideRun: true,
			hideSave: false
		});
	});

	it('drops a logo that is not an absolute https URL', () => {
		// A javascript: or data: URL in an img src is the classic way markup
		// injection arrives through a "safe" string field.
		for (const logoUrl of ['javascript:alert(1)', 'data:image/svg+xml,<svg/>', 'http://host.example/l.png', '/l.png', 'not a url']) {
			expect(sanitizeBranding({ logoUrl }).logoUrl).toBeUndefined();
		}
	});

	it('drops a name or accent that could escape its element', () => {
		expect(sanitizeBranding({ name: '<script>alert(1)</script>' }).name).toBeUndefined();
		expect(sanitizeBranding({ accent: 'red; background: url(javascript:alert(1))' }).accent).toBeUndefined();
		expect(sanitizeBranding({ accent: 'expression(alert(1))' }).accent).toBeUndefined();
	});

	it('keeps a theme, font and radius only from the fixed vocabulary', () => {
		expect(sanitizeBranding({ theme: 'light', fontFamily: 'serif', radius: 4 })).toMatchObject({ theme: 'light', fontFamily: 'serif', radius: 4 });
		expect(sanitizeBranding({ theme: 'system' }).theme).toBe('system');
		expect(sanitizeBranding({ radius: 0 }).radius).toBe(0);
		// A free-form font family is how a remote font would arrive; a radius
		// outside 0..16 or a CSS string is not a number the frame should trust.
		const dropped = sanitizeBranding({ theme: 'sepia', fontFamily: 'Comic Sans MS', radius: 17 });
		expect(dropped.theme).toBeUndefined();
		expect(dropped.fontFamily).toBeUndefined();
		expect(dropped.radius).toBeUndefined();
		expect(sanitizeBranding({ radius: '4px' }).radius).toBeUndefined();
		expect(sanitizeBranding({ radius: 2.5 }).radius).toBeUndefined();
		expect(sanitizeBranding({ radius: -1 }).radius).toBeUndefined();
	});

	it('treats a missing or malformed payload as no branding', () => {
		expect(sanitizeBranding(null)).toEqual({});
		expect(sanitizeBranding('nope')).toEqual({});
		expect(sanitizeBranding(undefined)).toEqual({});
	});

	it('coerces the visibility flags rather than trusting truthiness', () => {
		// A host sending "false" or 0 must not accidentally hide a control.
		expect(sanitizeBranding({ hideRun: 'true' }).hideRun).toBe(false);
		expect(sanitizeBranding({ hideSave: 1 }).hideSave).toBe(false);
		expect(sanitizeBranding({ hideSave: true }).hideSave).toBe(true);
	});
});

describe('accepting the host session', () => {
	afterEach(() => {
		setEmbedToken(null);
		vi.unstubAllGlobals();
	});

	const message = { type: 'kilasflow:embed-session', token: 'tok-123', workflowId: 'wf-1', scopes: ['workflow:read'] };

	// The regression this covers: the editor mounted on the render the session
	// appears in and fired its first three queries from that mount, which ran
	// before the page-level effect that attached the token — so every one of
	// them answered 401. Attaching the token is therefore part of accepting the
	// message, not something that happens after it.
	it('has the token on the wire by the time the first request is made', async () => {
		const sent: Headers[] = [];
		vi.stubGlobal(
			'fetch',
			vi.fn(async (_url: string, init?: RequestInit) => {
				sent.push(new Headers(init?.headers));
				return new Response('{}', { status: 200, headers: { 'content-type': 'application/json' } });
			})
		);

		const accepted = acceptEmbedSession(message, 'wf-1', 'https://host.example');
		expect('session' in accepted).toBe(true);

		await apiFetch('/api/v1/workflows/wf-1');

		expect(sent[0]?.get('X-KilasFlow-Embed')).toBe('tok-123');
	});

	// The frame is served by KilasFlow, so its writes carry KilasFlow's origin
	// rather than the host's, and the server needs to know which host the frame
	// is working for before it lets them spend a token minted for one. The
	// frame is the only party that knows: the origin it passes here is the
	// browser-verified `event.origin` of the session message.
	it('names the verified parent beside the token, on requests and downloads alike', async () => {
		const sent: Headers[] = [];
		vi.stubGlobal(
			'fetch',
			vi.fn(async (_url: string, init?: RequestInit) => {
				sent.push(new Headers(init?.headers));
				return new Response('{}', { status: 200, headers: { 'content-type': 'application/json' } });
			})
		);

		acceptEmbedSession(message, 'wf-1', 'https://host.example');
		await apiFetch('/api/v1/workflows/wf-1', { method: 'PUT', body: {} });
		await apiDownload('/api/v1/datastores/ds-1/rows/export');

		for (const headers of sent) {
			expect(headers.get('X-KilasFlow-Embed')).toBe('tok-123');
			expect(headers.get('X-KilasFlow-Embed-Parent')).toBe('https://host.example');
		}
		expect(sent).toHaveLength(2);
	});

	it('forgets the parent with the token when the frame goes away', async () => {
		const sent: Headers[] = [];
		vi.stubGlobal(
			'fetch',
			vi.fn(async (_url: string, init?: RequestInit) => {
				sent.push(new Headers(init?.headers));
				return new Response('{}', { status: 200, headers: { 'content-type': 'application/json' } });
			})
		);

		acceptEmbedSession(message, 'wf-1', 'https://host.example');
		setEmbedToken(null);
		await apiFetch('/api/v1/workflows/wf-1');

		expect(sent[0]?.has('X-KilasFlow-Embed')).toBe(false);
		expect(sent[0]?.has('X-KilasFlow-Embed-Parent')).toBe(false);
	});

	it('accepts a session that names no workflow of its own', () => {
		const accepted = acceptEmbedSession({ type: 'kilasflow:embed-session', token: 'tok', scopes: ['workflow:run'] }, 'wf-9', 'https://host.example');

		expect('session' in accepted && accepted.session.workflowId).toBe('wf-9');
	});

	it('keeps the locale the host declared', () => {
		const accepted = acceptEmbedSession({ ...message, locale: 'id' }, 'wf-1', 'https://host.example');

		expect('session' in accepted && accepted.session.locale).toBe('id');
	});

	it('keeps test mode only when the host said so', () => {
		for (const [testRuns, want] of [[true, true], [false, undefined], ['true', undefined], [undefined, undefined]] as const) {
			const accepted = acceptEmbedSession({ ...message, testRuns }, 'wf-1', 'https://host.example');
			expect('session' in accepted && accepted.session.testRuns).toBe(want);
		}
	});

	describe('expiresAt (protocol v2)', () => {
		it('reads the expiry the host declared, as epoch milliseconds', () => {
			const expiresAt = new Date(Date.now() + 600_000).toISOString();
			const accepted = acceptEmbedSession({ ...message, expiresAt }, 'wf-1', 'https://host.example');

			expect('session' in accepted && accepted.session.expiresAt).toBe(Date.parse(expiresAt));
		});

		it('treats an absent or malformed expiry as unknown rather than refusing the session', () => {
			// The expiry only drives a warning; a host backend that predates
			// protocol v2 (or one whose clock string is off) still gets an
			// editor — it just cannot be warned about in advance.
			for (const expiresAt of [undefined, '', 'not a date', 42, null]) {
				const accepted = acceptEmbedSession({ ...message, expiresAt }, 'wf-1', 'https://host.example');
				expect('session' in accepted && accepted.session.expiresAt).toBeNull();
			}
		});

		it('schedules the warning sixty seconds before expiry', () => {
			const now = Date.parse('2026-10-25T16:00:00.000Z');
			const expiresAt = Date.parse('2026-10-25T16:15:00.000Z');
			expect(expiryNoticePlan(expiresAt, now)).toEqual({ delayMs: 14 * 60_000 });
		});

		it('warns immediately for a session already inside the window, and never for a nonsense expiry', () => {
			const now = Date.parse('2026-10-25T16:00:00.000Z');
			// Inside the window: the host still has a refresh to do.
			expect(expiryNoticePlan(now + 30_000, now)).toEqual({ delayMs: 0 });
			// Already past: say so now rather than never.
			expect(expiryNoticePlan(now - 5_000, now)).toEqual({ delayMs: 0 });
			expect(expiryNoticePlan(Number.NaN, now)).toBeNull();
		});

		// Warned about at once, a renewed session was renewed again, as fast as
		// the host could make them.
		it('never asks at once for the next of a session the host has just renewed', () => {
			const now = Date.parse('2026-10-25T16:00:00.000Z');
			expect(expiryNoticePlan(now + 15 * 60_000, now, true)).toEqual({ delayMs: 14 * 60_000 });
			// Sessions of half a minute, as the host mints them.
			expect(expiryNoticePlan(now + 30_000, now, true)).toEqual({ delayMs: 15_000 });
			expect(expiryNoticePlan(now + 1_000, now, true)).toEqual({ delayMs: 5_000 });
			// A clock that runs ahead by more than a session lasts.
			expect(expiryNoticePlan(now - 45 * 60_000, now, true)).toEqual({ delayMs: 60_000 });
		});

		it('names the protocol the frame speaks', () => {
			// The version is what tells a host which half of the vocabulary it
			// may use; bumping it is a protocol event, not a refactor.
			expect(EMBED_PROTOCOL_VERSION).toBe(2);
			expect(parseExpiry('2026-10-25T16:15:00.000Z')).toBe(Date.parse('2026-10-25T16:15:00.000Z'));
		});
	});

	it('falls back to the base locale for a locale its catalogs do not carry', () => {
		// The host's locale is a preference, not an authorization: a tag this
		// build does not ship, or one of the wrong type, must leave the frame
		// in the base locale rather than refuse the handshake and show the
		// host's user an error instead of the editor.
		for (const declared of [undefined, 'fr', 42, null, {}]) {
			const accepted = acceptEmbedSession({ ...message, locale: declared }, 'wf-1', 'https://host.example');

			expect('session' in accepted && accepted.session.locale).toBe('en');
		}
	});

	it('attaches nothing when the message is refused', () => {
		const refused = [
			acceptEmbedSession(message, 'wf-2', 'https://host.example'),
			acceptEmbedSession({ ...message, token: '' }, 'wf-1', 'https://host.example'),
			acceptEmbedSession({ ...message, scopes: [] }, 'wf-1', 'https://host.example'),
			acceptEmbedSession({ type: 'kilasflow:other', token: 'tok-123' }, 'wf-1', 'https://host.example')
		];

		for (const answer of refused) expect('error' in answer).toBe(true);

		const sent: Headers[] = [];
		vi.stubGlobal(
			'fetch',
			vi.fn(async (_url: string, init?: RequestInit) => {
				sent.push(new Headers(init?.headers));
				return new Response('{}', { status: 200, headers: { 'content-type': 'application/json' } });
			})
		);
		return apiFetch('/api/v1/workflows/wf-1').then(() => {
			expect(sent[0]?.has('X-KilasFlow-Embed')).toBe(false);
			expect(sent[0]?.has('X-KilasFlow-Embed-Parent')).toBe(false);
		});
	});
});

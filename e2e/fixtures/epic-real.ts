// FEAT-5fhj6p stage 3: the capstone's real third-party sides.
//
// realTelegramSide() and realWahaSide() implement the TelegramSide and WahaSide
// contracts of epic-proofs.ts against the third parties' public HTTP APIs: the
// Telegram Bot API, an OpenAI-compatible model provider (OpenRouter by
// default) and a WAHA server. They forge nothing on the third party's behalf:
// - Telegram: the trigger registers its own webhook on a public HTTPS address
//   (a tunnel), getWebhookInfo is read back from the Bot API, the reply is the
//   Bot API's own sendMessage answer, and deactivation is read back as an empty
//   webhook.
// - WAHA: each tenant's trigger installs its own webhook into its own session
//   (autoRegister), and the two paired sessions message each other, so each
//   tenant's inbound delivery is WAHA's own, HMAC-signed over the raw body.
//
// The same two functions run in two arrangements, chosen by
// KILASFLOW_CAPSTONE_SIDES (see epic-config.ts):
// - real: the internet, operator credentials and a cloudflared quick tunnel;
// - emulated: epic-emulators.ts on the runner, which behaves like the three
//   APIs (including delivering to the registered webhook), so this file runs on
//   every scheduled rehearsal instead of only on the day a token exists.
// The arrangements differ in base URLs, tunnel and one inbound strategy; no
// assertion below branches on which one it is.
import { spawn, type ChildProcess } from 'node:child_process';
import { createHash } from 'node:crypto';
import { lookup } from 'node:dns/promises';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:net';
import { isIP } from 'node:net';
import { setTimeout as delay } from 'node:timers/promises';

import { expect } from '@playwright/test';

import type { CapstoneConfig } from './epic-config';
import {
	EMULATED_BOT_TOKEN,
	EMULATED_CHAT_ID,
	EMULATED_MODEL,
	EMULATED_MODEL_KEY,
	EMULATED_SESSIONS,
	EMULATED_WAHA_KEY,
	type Emulators
} from './epic-emulators';
import type { EpicServer, HostStartOptions, ProofContext, TelegramSide, WahaSide } from './epic-proofs';
import { deliverTelegramUpdate, epicUpdate, telegramSecret } from './epic-telegram';
import type { WorkflowNode } from './waha-migration';

// --- Tunnels ---------------------------------------------------------------

export interface PublicTunnel {
	/** The HTTPS address a third party is told to deliver to. */
	publicUrl: string;
	/** Where the runner reaches the same server along the public path. */
	runnerUrl: string;
	close(): Promise<void>;
}

export type TunnelFactory = (label: string, hostPort: number) => Promise<PublicTunnel>;

/** A free loopback port, so the tunnel can target the server before it starts. */
export async function freePort(): Promise<number> {
	const server = createServer();
	await new Promise<void>((resolve, reject) => {
		server.once('error', reject);
		server.listen(0, '127.0.0.1', () => resolve());
	});
	const address = server.address();
	const port = typeof address === 'object' && address ? address.port : 0;
	await new Promise<void>((resolve) => server.close(() => resolve()));
	if (!port) throw new Error('could not reserve a free loopback port');
	return port;
}

// `api.trycloudflare.com` is the service cloudflared asks for a tunnel, and it
// appears in cloudflared's own error lines; it is never a tunnel's address.
const QUICK_TUNNEL_URL = /https:\/\/(?!api\.)[a-z0-9-]+\.trycloudflare\.com(?![a-z0-9.-])/;

/** The quick-tunnel address cloudflared prints, or null. Pure, for the machinery tests. */
export function parseQuickTunnelUrl(text: string): string | null {
	const match = QUICK_TUNNEL_URL.exec(text);
	return match ? match[0] : null;
}

/**
 * cloudflared quick tunnels: no account, no DNS, one https://*.trycloudflare.com
 * address per server, which is the README's documented tunnel workflow. The
 * address is resolvable before it is returned, because Telegram's setWebhook
 * refuses a host it cannot resolve.
 */
export function cloudflaredTunnels(binary: string): TunnelFactory {
	return async (label: string, hostPort: number): Promise<PublicTunnel> => {
		const child: ChildProcess = spawn(binary, ['tunnel', '--no-autoupdate', '--url', `http://127.0.0.1:${hostPort}`], {
			stdio: ['ignore', 'pipe', 'pipe']
		});
		let output = '';
		const publicUrl = await new Promise<string>((resolve, reject) => {
			const fail = (message: string) => {
				clearTimeout(timer);
				if (child.exitCode === null) child.kill('SIGTERM');
				reject(new SideUnavailable(message));
			};
			const timer = setTimeout(() => fail(`cloudflared printed no quick-tunnel address for ${label} within 60s:\n${output.slice(-2000)}`), 60_000);
			const read = (chunk: Buffer) => {
				output += chunk.toString('utf-8');
				const found = parseQuickTunnelUrl(output);
				if (found) {
					clearTimeout(timer);
					resolve(found);
				}
			};
			child.stdout?.on('data', read);
			child.stderr?.on('data', read);
			child.once('error', (error) => fail(`could not start ${binary}: ${error.message}`));
			child.once('exit', (code) => fail(`cloudflared exited (${code}) before printing an address:\n${output.slice(-2000)}`));
		});
		const host = new URL(publicUrl).hostname;
		for (let attempt = 0; ; attempt += 1) {
			try {
				await lookup(host);
				break;
			} catch (error) {
				if (attempt >= 60) {
					child.kill('SIGTERM');
					throw new SideUnavailable(`the quick tunnel ${host} never resolved: ${error instanceof Error ? error.message : String(error)}`);
				}
				await delay(1000);
			}
		}
		return {
			publicUrl,
			runnerUrl: publicUrl,
			close: async () => {
				if (child.exitCode === null) child.kill('SIGTERM');
			}
		};
	};
}

/** A tunnel or a third-party session was not available: an outage, not a regression. */
export class SideUnavailable extends Error {
	constructor(message: string) {
		super(message);
		this.name = 'SideUnavailable';
	}
}

/** The side cannot run as configured: the operator's to fix, reported as skipped. */
export class SideNotReady extends Error {
	readonly recovery: string;
	constructor(message: string, recovery: string) {
		super(message);
		this.name = 'SideNotReady';
		this.recovery = recovery;
	}
}

/**
 * A quick tunnel prints its address before its connection to Cloudflare is
 * registered, and answers 502/530 until then. The first real use of a tunnel is
 * a delivery whose status the proof asserts, so wait until the server answers
 * through it.
 */
export async function waitForTunnel(tunnel: PublicTunnel, timeoutMs = 90_000): Promise<void> {
	const deadline = Date.now() + timeoutMs;
	let last = '';
	while (Date.now() < deadline) {
		try {
			const response = await fetch(`${tunnel.runnerUrl}/api/v1/health`, { signal: AbortSignal.timeout(10_000) });
			if (response.ok) return;
			last = `status ${response.status}`;
		} catch (error) {
			last = error instanceof Error ? error.message : String(error);
		}
		await delay(1000);
	}
	throw new SideUnavailable(`the server never answered through ${new URL(tunnel.publicUrl).hostname} (${last})`);
}

/** The emulators' own address table, as a tunnel factory. */
export function emulatedTunnels(emulators: Emulators): TunnelFactory {
	return async (label: string, hostPort: number): Promise<PublicTunnel> => {
		const tunnel = emulators.tunnel(label, hostPort);
		return { publicUrl: tunnel.publicUrl, runnerUrl: tunnel.localOrigin, close: async () => {} };
	};
}

// --- Small HTTP helpers ----------------------------------------------------

async function botApi(base: string, token: string, method: string, body?: unknown): Promise<any> {
	const response = await fetch(`${base}/bot${token}/${method}`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify(body ?? {})
	});
	const parsed = (await response.json().catch(() => ({}))) as { ok?: boolean; result?: unknown; description?: string };
	if (!response.ok || parsed.ok !== true) {
		throw new Error(`Telegram ${method} answered ${response.status}: ${parsed.description ?? 'no description'}`);
	}
	return parsed.result;
}

async function wahaApi(base: string, apiKey: string, method: string, path: string, body?: unknown): Promise<any> {
	const response = await fetch(`${base}${path}`, {
		method,
		headers: { 'content-type': 'application/json', 'X-Api-Key': apiKey },
		...(body === undefined ? {} : { body: JSON.stringify(body) })
	});
	const text = await response.text();
	if (!response.ok) throw new Error(`WAHA ${method} ${path} answered ${response.status}: ${text.slice(0, 300)}`);
	return text ? JSON.parse(text) : null;
}

/** A literal private or loopback address needs a private-endpoint admission. */
export function isPrivateAddress(hostname: string): boolean {
	// URL.hostname keeps an IPv6 literal's brackets.
	const host = hostname.replace(/^\[|\]$/g, '');
	if (host === 'localhost' || host === 'host.docker.internal') return true;
	if (isIP(host) === 4) {
		const [a, b] = host.split('.').map(Number);
		return (
			a === 0 ||
			a === 10 ||
			a === 127 ||
			(a === 169 && b === 254) ||
			(a === 172 && b >= 16 && b <= 31) ||
			(a === 192 && b === 168) ||
			(a === 100 && b >= 64 && b <= 127)
		);
	}
	if (isIP(host) === 6) return host === '::1' || host === '::' || /^f[cd]/i.test(host) || /^fe[89ab]/i.test(host);
	return false;
}

/**
 * The server runs in a container, where loopback is the container itself: a
 * service the operator runs on this machine is host.docker.internal there.
 */
export function containerView(raw: string): string {
	const url = new URL(raw);
	const host = url.hostname.replace(/^\[|\]$/g, '');
	if (host === 'localhost' || host === '::1' || (isIP(host) === 4 && host.startsWith('127.'))) {
		url.hostname = 'host.docker.internal';
	}
	return url.toString().replace(/\/+$/, '');
}

function outboundFor(urls: string[]): Pick<HostStartOptions, 'allowedHosts' | 'privateEndpoints'> {
	const allowedHosts = new Set<string>();
	const privateEndpoints = new Set<string>();
	for (const raw of urls) {
		const url = new URL(raw);
		allowedHosts.add(url.hostname);
		if (isPrivateAddress(url.hostname)) {
			privateEndpoints.add(`${url.hostname}:${url.port || (url.protocol === 'https:' ? '443' : '80')}`);
		}
	}
	return {
		allowedHosts: [...allowedHosts],
		...(privateEndpoints.size > 0 ? { privateEndpoints: [...privateEndpoints] } : {})
	};
}

// --- Telegram --------------------------------------------------------------

export interface RealTelegramOptions {
	/** Bot API base as the runner reaches it. */
	apiBase: string;
	/** Bot API base for the credential; null = the server's default (api.telegram.org). */
	credentialBase: string | null;
	token: string;
	chatId: string;
	model: { baseUrl: string; key: string; model: string };
	tunnels: TunnelFactory;
	/**
	 * How the inbound message reaches the webhook:
	 * - emulated: the emulated Bot API delivers it, as Telegram would;
	 * - signed: the runner posts a Telegram-shaped update through the public
	 *   tunnel with the registered secret (Telegram's own delivery leg is not
	 *   observed, and the record says so);
	 * - operator: a person writes to the bot during the run.
	 */
	inbound: { kind: 'emulated'; userSends: (text: string) => Promise<{ status: number }> } | { kind: 'signed' } | { kind: 'operator'; waitMs: number };
	gap?: (message: string) => void;
}

export function realTelegramSide(options: RealTelegramOptions): TelegramSide {
	let tunnel: PublicTunnel | null = null;
	const current = (): PublicTunnel => {
		if (!tunnel) throw new Error('the Telegram side was used before prepare()');
		return tunnel;
	};
	return {
		kind: 'real',
		async prepare(): Promise<HostStartOptions> {
			// The proof replaces the bot's webhook. One that points anywhere but
			// an earlier run's tunnel belongs to something live: refuse rather
			// than take it over. A stale run's webhook is cleared.
			const existing = ((await botApi(options.apiBase, options.token, 'getWebhookInfo')) as { url?: string }).url ?? '';
			if (existing !== '') {
				const host = new URL(existing).hostname;
				if (!host.endsWith('.trycloudflare.com') && !host.endsWith('.emulated.invalid')) {
					throw new SideNotReady(
						`the bot already delivers to a webhook on ${host}; the proof would replace it`,
						'use a bot that serves nothing else (a new one from @BotFather), or clear its webhook with deleteWebhook, then re-run'
					);
				}
				await botApi(options.apiBase, options.token, 'deleteWebhook');
			}
			const hostPort = await freePort();
			tunnel = await options.tunnels('telegram', hostPort);
			const outbound = outboundFor([options.credentialBase ?? 'https://api.telegram.org', options.model.baseUrl]);
			return { publicUrl: tunnel.publicUrl, hostPort, ...outbound };
		},
		botCredential: () => ({ accessToken: options.token, ...(options.credentialBase ? { baseUrl: options.credentialBase } : {}) }),
		model: () => ({ token: options.model.key, baseUrl: options.model.baseUrl, model: options.model.model }),
		chatId: () => options.chatId,
		async afterActivate(route: string, ctx?: ProofContext): Promise<void> {
			// Telegram's own view of the registration, read back from the Bot
			// API: our public address, the minted route, message updates.
			const info = (await botApi(options.apiBase, options.token, 'getWebhookInfo')) as {
				url?: string;
				allowed_updates?: string[];
				pending_update_count?: number;
				last_error_message?: string;
			};
			expect(info.url).toBe(`${current().publicUrl}${route}`);
			if (Array.isArray(info.allowed_updates)) expect(info.allowed_updates).toContain('message');
			await waitForTunnel(current());
			ctx?.note('telegram.webhook', {
				registered: true,
				host: new URL(info.url ?? 'https://unknown.invalid').hostname,
				allowedUpdates: info.allowed_updates ?? [],
				pendingUpdates: info.pending_update_count ?? 0
			});
		},
		async inbound(server: EpicServer, route: string, text: string): Promise<{ secret?: string; via: string }> {
			const inbound = options.inbound;
			if (inbound.kind === 'emulated') {
				const delivered = await inbound.userSends(text);
				expect(delivered.status, 'the webhook accepted the Bot API delivery').toBeLessThan(300);
				return { via: 'the Bot API delivered a user message to the registered webhook' };
			}
			if (inbound.kind === 'operator') {
				const before = new Set(await executionIds(server.baseURL));
				await botApi(options.apiBase, options.token, 'sendMessage', {
					chat_id: options.chatId,
					text: 'KilasFlow capstone: send this bot any message now to complete the Telegram proof.'
				});
				const deadline = Date.now() + inbound.waitMs;
				while (Date.now() < deadline) {
					if ((await executionIds(server.baseURL)).some((id) => !before.has(id))) {
						return { via: 'a person wrote to the bot; Telegram delivered it to the webhook' };
					}
					await delay(2000);
				}
				throw new Error(`no message reached the webhook within ${Math.round(inbound.waitMs / 1000)}s of the operator prompt`);
			}
			// Signed through the tunnel: proves the public address, the secret
			// scheme and the reply leg, not Telegram's delivery leg.
			options.gap?.(
				"Telegram's own delivery to the webhook was not observed: the update was posted through the tunnel with the registered secret. Set KILASFLOW_CAPSTONE_TELEGRAM_INBOUND=operator and write to the bot during the run to prove that leg."
			);
			const secret = telegramSecret(options.token, route.split('/').pop() ?? '');
			const delivered = await deliverTelegramUpdate(current().runnerUrl, route, epicUpdate(text, Number(options.chatId)), secret);
			expect(delivered.status, 'the webhook accepted the update through the public address').toBeLessThan(300);
			return { secret, via: 'a signed update through the public tunnel' };
		},
		async afterDeactivate(): Promise<void> {
			const info = (await botApi(options.apiBase, options.token, 'getWebhookInfo')) as { url?: string };
			expect(info.url ?? '', 'deactivation removed the webhook at Telegram').toBe('');
		},
		async close(): Promise<void> {
			try {
				const info = (await botApi(options.apiBase, options.token, 'getWebhookInfo')) as { url?: string };
				if (tunnel && info.url?.startsWith(tunnel.publicUrl)) {
					await botApi(options.apiBase, options.token, 'deleteWebhook');
				}
			} catch {
				// Best effort: a failed run must not leave the bot pointed at a
				// dead tunnel, but a cleanup error is not the run's verdict.
			}
			await tunnel?.close();
		}
	};
}

async function executionIds(baseURL: string): Promise<string[]> {
	const response = await fetch(`${baseURL}/api/v1/executions?limit=100`);
	if (!response.ok) return [];
	const page = (await response.json()) as { items?: Array<{ id: string }> };
	return (page.items ?? []).map((item) => item.id);
}

// --- WAHA ------------------------------------------------------------------

export interface RealWahaOptions {
	/** WAHA base as the runner reaches it. */
	apiBase: string;
	/** WAHA base as the server reaches it (the credential's baseUrl). */
	credentialBase: string;
	apiKey: string;
	sessions: [string, string];
	tunnels: TunnelFactory;
	/** How long to wait for each session's "pong". */
	replyWaitMs?: number;
}

interface SessionDocument {
	name?: string;
	config?: { webhooks?: Array<{ url?: string; hmac?: { key?: string } | null }> } | null;
	me?: { id?: string } | null;
}

export function realWahaSide(options: RealWahaOptions): WahaSide {
	const tunnels: Array<PublicTunnel | null> = [null, null];
	const routes: string[] = ['', ''];
	let provokedAt = 0;
	const ours = (index: number): PublicTunnel => {
		const tunnel = tunnels[index];
		if (!tunnel) throw new Error(`the WAHA side was used before prepare(${index})`);
		return tunnel;
	};
	const session = (index: number) =>
		wahaApi(options.apiBase, options.apiKey, 'GET', `/api/sessions/${encodeURIComponent(options.sessions[index])}`) as Promise<SessionDocument>;
	const untilWorking = async (index: number): Promise<void> => {
		const deadline = Date.now() + 120_000;
		let status = '';
		while (Date.now() < deadline) {
			status = String(((await session(index)) as { status?: unknown }).status ?? '');
			if (status === 'WORKING') return;
			await delay(2000);
		}
		throw new SideUnavailable(`WAHA session ${options.sessions[index]} did not return to WORKING within 120s (last status ${status || 'unknown'})`);
	};
	const meId = async (index: number): Promise<string> => {
		const document = await session(index);
		if (document.me?.id) return document.me.id;
		const me = (await wahaApi(options.apiBase, options.apiKey, 'GET', `/api/sessions/${encodeURIComponent(options.sessions[index])}/me`)) as { id?: string };
		if (!me?.id) throw new Error(`WAHA session ${options.sessions[index]} reports no account: is it paired (status WORKING)?`);
		return me.id;
	};

	return {
		kind: 'real',
		async prepare(tenantIndex: number): Promise<HostStartOptions> {
			const hostPort = await freePort();
			tunnels[tenantIndex] = await options.tunnels(`waha-${tenantIndex === 0 ? 'a' : 'b'}`, hostPort);
			return { publicUrl: ours(tenantIndex).publicUrl, hostPort, ...outboundFor([options.credentialBase]) };
		},
		credentialFields: () => ({ baseUrl: options.credentialBase, apiKey: options.apiKey }),
		// Only the template's "image" branch sends it, and the proof writes
		// "ping"; the URL still has to be one the migration accepts.
		imageUrl: () => 'https://kilasflow.invalid/capstone.png',
		configureTrigger(trigger: WorkflowNode, tenantIndex: number, secret: string): void {
			trigger.parameters = {
				...(trigger.parameters ?? {}),
				session: options.sessions[tenantIndex],
				autoRegister: true,
				hmacSecret: secret
			};
		},
		publicBase(tenantIndex: number): string {
			return ours(tenantIndex).runnerUrl;
		},
		async afterActivate(tenantIndex: number, route: string, secret: string): Promise<void> {
			routes[tenantIndex] = route;
			// WAHA's own view of the registration: the session carries this
			// tenant's public address and the HMAC key it will sign with.
			const document = await session(tenantIndex);
			const hooks = document.config?.webhooks ?? [];
			const hook = hooks.find((entry) => entry.url === `${ours(tenantIndex).publicUrl}${route}`);
			expect(hook, `session ${options.sessions[tenantIndex]} carries this tenant's webhook`).toBeDefined();
			if (hook?.hmac && typeof hook.hmac.key === 'string' && hook.hmac.key !== '') {
				expect(hook.hmac.key, 'the session signs with the trigger secret').toBe(secret);
			}
			await waitForTunnel(ours(tenantIndex));
		},
		async provoke(): Promise<void> {
			// Each session writes "ping" to the other, so each tenant's inbound
			// delivery is WAHA's own, signed by WAHA over the raw body. Writing
			// a session's webhooks restarts it, so wait until both work again.
			for (const index of [0, 1]) await untilWorking(index);
			provokedAt = Math.floor(Date.now() / 1000) - 5;
			const [a, b] = [await meId(0), await meId(1)];
			await wahaApi(options.apiBase, options.apiKey, 'POST', '/api/sendText', { session: options.sessions[0], chatId: b, text: 'ping' });
			await wahaApi(options.apiBase, options.apiKey, 'POST', '/api/sendText', { session: options.sessions[1], chatId: a, text: 'ping' });
		},
		async awaitReplies(): Promise<void> {
			// Each tenant's workflow answered "pong" from its own session to the
			// other: read back from WAHA's chat history, not from KilasFlow.
			const ids = [await meId(0), await meId(1)];
			for (const index of [0, 1]) {
				const peer = ids[1 - index];
				const path = `/api/${encodeURIComponent(options.sessions[index])}/chats/${encodeURIComponent(peer)}/messages?limit=20&downloadMedia=false`;
				await expect
					.poll(
						async () => {
							const history = (await wahaApi(options.apiBase, options.apiKey, 'GET', path)) as Array<{
								body?: string;
								fromMe?: boolean;
								timestamp?: number;
							}>;
							// This run's pong only: a session's history keeps earlier runs'.
							return history.some(
								(message) => message.fromMe === true && message.body === 'pong' && (message.timestamp ?? 0) >= provokedAt
							);
						},
						{ message: `session ${options.sessions[index]} sent "pong" to the other session`, timeout: options.replyWaitMs ?? 90_000 }
					)
					.toBe(true);
			}
		},
		async afterDeactivate(tenantIndex: number): Promise<void> {
			const document = await session(tenantIndex);
			const left = (document.config?.webhooks ?? []).filter((entry) => entry.url?.startsWith(ours(tenantIndex).publicUrl));
			expect(left, `deactivation removed tenant ${tenantIndex + 1}'s webhook from WAHA`).toHaveLength(0);
		},
		async close(): Promise<void> {
			// Best effort: never leave a session delivering to a dead tunnel.
			for (const index of [0, 1]) {
				const tunnel = tunnels[index];
				if (!tunnel) continue;
				try {
					const document = await session(index);
					const hooks = document.config?.webhooks ?? [];
					const kept = hooks.filter((entry) => !entry.url?.startsWith(tunnel.publicUrl));
					if (kept.length !== hooks.length) {
						await wahaApi(options.apiBase, options.apiKey, 'PUT', `/api/sessions/${encodeURIComponent(options.sessions[index])}`, {
							...document,
							config: { ...(document.config ?? {}), webhooks: kept }
						});
					}
				} catch {
					// The verdict is the proof's, not the cleanup's.
				}
				await tunnel.close();
			}
		}
	};
}

// --- Wiring from the capstone configuration -------------------------------

export function emulatedTelegramSide(emulators: Emulators): TelegramSide {
	return realTelegramSide({
		apiBase: emulators.telegramBase('runner'),
		credentialBase: emulators.telegramBase('server'),
		token: EMULATED_BOT_TOKEN,
		chatId: EMULATED_CHAT_ID,
		model: { baseUrl: emulators.modelBase('server'), key: EMULATED_MODEL_KEY, model: EMULATED_MODEL },
		tunnels: emulatedTunnels(emulators),
		inbound: { kind: 'emulated', userSends: (text) => emulators.userSendsTelegram(text) }
	});
}

export function emulatedWahaSide(emulators: Emulators): WahaSide {
	return realWahaSide({
		apiBase: emulators.wahaBase('runner'),
		credentialBase: emulators.wahaBase('server'),
		apiKey: EMULATED_WAHA_KEY,
		sessions: [EMULATED_SESSIONS[0], EMULATED_SESSIONS[1]],
		tunnels: emulatedTunnels(emulators),
		replyWaitMs: 30_000
	});
}

/** The real sides from the configuration; callers check config.missing() first. */
export function configuredTelegramSide(config: CapstoneConfig, gap: (message: string) => void): TelegramSide {
	const { telegram } = config;
	if (!telegram.botToken || !telegram.chatId || !telegram.openRouterKey || !telegram.model) {
		throw new Error('configuredTelegramSide called without the Telegram credentials');
	}
	return realTelegramSide({
		apiBase: 'https://api.telegram.org',
		credentialBase: null,
		token: telegram.botToken,
		chatId: telegram.chatId,
		model: { baseUrl: telegram.modelBaseUrl, key: telegram.openRouterKey, model: telegram.model },
		tunnels: cloudflaredTunnels(config.tunnelBinary),
		inbound: telegram.inbound === 'operator' ? { kind: 'operator', waitMs: 300_000 } : { kind: 'signed' },
		gap
	});
}

export function configuredWahaSide(config: CapstoneConfig): WahaSide {
	const { waha } = config;
	if (!waha.url || !waha.apiKey || !waha.sessionA || !waha.sessionB) {
		throw new Error('configuredWahaSide called without the WAHA credentials');
	}
	const base = waha.url.replace(/\/+$/, '');
	return realWahaSide({
		apiBase: base,
		credentialBase: containerView(base),
		apiKey: waha.apiKey,
		sessions: [waha.sessionA, waha.sessionB],
		tunnels: cloudflaredTunnels(config.tunnelBinary)
	});
}

/** Is a third party reachable at all? The re-probe that tells an outage from a regression. */
export async function reprobeThirdParty(url: string, init: RequestInit = {}): Promise<{ healthy: boolean; cause?: string; detail?: string }> {
	try {
		const response = await fetch(url, { ...init, signal: AbortSignal.timeout(20_000) });
		if (response.status >= 500) return { healthy: false, cause: 'third-party', detail: `${new URL(url).host} answered ${response.status}` };
		return { healthy: true };
	} catch (error) {
		return { healthy: false, cause: 'network', detail: error instanceof Error ? error.message.slice(0, 200) : String(error) };
	}
}

// --- The WAHA chatting template ---------------------------------------------

export const CHATTING_TEMPLATE_PATH = 'waha-templates/chatting-template/template.json';

/**
 * The official WAHA chatting template, byte-pinned. The WAHA templates
 * repository declares no licence, so the file is never committed: a run reads
 * it from a materialised corpus when there is one, and otherwise fetches it
 * from the repository at the commit MANIFEST.json pins. Either way its sha256
 * must equal the manifest's, so the template under test is the one the corpus
 * baseline scored.
 */
export async function loadPinnedChattingTemplate(
	repoRoot: string,
	corpusDir: string | null
): Promise<{ template: Record<string, unknown>; source: string; sha256: string }> {
	const manifest = JSON.parse(await readFile(`${repoRoot}/internal/interop/n8n/corpus/MANIFEST.json`, 'utf-8')) as {
		sources: { 'waha-templates': { repository: string; commit: string } };
		fixtures: Array<{ path: string; sha256: string }>;
	};
	const pin = manifest.fixtures.find((entry) => entry.path === CHATTING_TEMPLATE_PATH);
	if (!pin) throw new Error(`MANIFEST.json pins no ${CHATTING_TEMPLATE_PATH}`);
	let bytes: Buffer | null = null;
	let source = '';
	for (const dir of [corpusDir, `${repoRoot}/.corpus`]) {
		if (!dir) continue;
		bytes = await readFile(`${dir}/${CHATTING_TEMPLATE_PATH}`).catch(() => null);
		if (bytes) {
			source = `corpus ${dir}`;
			break;
		}
	}
	if (!bytes) {
		const { repository, commit } = manifest.sources['waha-templates'];
		const slug = new URL(repository).pathname.replace(/^\/+|\/+$/g, '');
		const url = `https://raw.githubusercontent.com/${slug}/${commit}/${CHATTING_TEMPLATE_PATH.replace(/^waha-templates\//, '')}`;
		const response = await fetch(url, { signal: AbortSignal.timeout(30_000) }).catch((error: unknown) => {
			throw new TemplateUnavailable(`fetching the pinned WAHA chatting template failed: ${error instanceof Error ? error.message : String(error)}`);
		});
		if (!response.ok) throw new TemplateUnavailable(`fetching the pinned WAHA chatting template answered ${response.status} (${url})`);
		bytes = Buffer.from(await response.arrayBuffer());
		source = `${slug}@${commit.slice(0, 12)}`;
	}
	const sha256 = createHash('sha256').update(bytes).digest('hex');
	if (sha256 !== pin.sha256) {
		throw new Error(`the WAHA chatting template from ${source} has sha256 ${sha256}, MANIFEST.json pins ${pin.sha256}`);
	}
	return { template: JSON.parse(bytes.toString('utf-8')) as Record<string, unknown>, source, sha256 };
}

/** The template could not be fetched: an availability problem, not a regression. */
export class TemplateUnavailable extends Error {
	constructor(message: string) {
		super(message);
		this.name = 'TemplateUnavailable';
	}
}

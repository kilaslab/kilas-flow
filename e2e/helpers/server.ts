import { spawn, type ChildProcess } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { createWriteStream } from 'node:fs';
import { mkdtemp } from 'node:fs/promises';
import net from 'node:net';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

export interface E2EServerOptions {
	// One "host:port" the instance may reach on loopback while the
	// private-address guard stays on for everything else. A single entry: the
	// koanf environment mapping carries one value per variable, which is all a
	// per-test stub needs.
	stubEndpoint?: string;
	// Origins allowed to embed the editor. Single origin for the same reason.
	allowedOrigin?: string;
	// Turns authentication on with this operator key, so a test can reach the
	// operator surface (tenants and their settings). Everything else then
	// needs a credential too: mint a tenant key with the operator key.
	operatorKey?: string;
	// 'auto' leaves sign-in to the server, as a new installation does: it
	// answers nobody until it has an owner. Without it, and without an
	// operatorKey, the instance asks nobody to sign in.
	signIn?: 'auto';
	// Starts on the data directory of an earlier instance, as an upgrade or a
	// restart does.
	dataDir?: string;
	// Switches the Coding Agent node on, on this machine, with this program in
	// Claude Code's place. Linux only: the kernel confines what it runs.
	codingAgent?: string;
	// Lets Execute Command run though nobody signs in, with a folder for files.
	commands?: boolean;
	// Switches Python on. It runs only where the kernel confines its workers: CI
	// allows that, and elsewhere the node says why it does not run.
	python?: boolean;
	// Lets an app connect to /mcp with a sign-in, which needs the address that
	// people type. Goes with signIn: such a server has accounts.
	connectedApps?: boolean;
	// Chooses each attempt's port. Tests of the harness itself override it;
	// everything else takes freePort.
	pickPort?: () => Promise<number>;
}

// operatorKey mints a key in the shape the binary accepts for
// KILASFLOW_AUTH_OPERATOR_KEY.
export function operatorKey(): string {
	return `kfa1_${randomBytes(6).toString('hex')}_${randomBytes(32).toString('base64url')}`;
}

export interface E2EServer {
	baseURL: string;
	port: number;
	// pid is the kilasflow process's own id, so a test can inspect the
	// processes it starts, such as its JavaScript workers.
	pid: number;
	dataDir: string;
	// sqliteRoot is the instance's sql.sqlite_root. A SQLite credential's path
	// is relative to <sqliteRoot>/<tenant>; the default tenant is "default".
	sqliteRoot: string;
	logPath: string;
	close: () => Promise<void>;
}

// Boots a real kilasflow binary against a fresh SQLite database in a fresh
// temp directory, the same composition cmd/kilasflow/main.go builds in
// production: registry, executors, routing, scheduler, lifecycle checks.
//
// Sign-in is switched off unless a test asks for it, so the API is
// tenant-scoped to the default tenant with no login step. Embedding stays on through
// a random per-instance signing key, so embed sessions can be minted over the
// API. Outbound HTTP stays guarded: the loopback stub is admitted through
// outbound.allowed_hosts plus outbound.allowed_private_endpoints, and
// allow_private_networks is never set.
export async function startServer(options: E2EServerOptions = {}): Promise<E2EServer> {
	const pickPort = options.pickPort ?? freePort;
	// A reserved port is only free until the binary binds it, and in that gap
	// another worker's outbound socket or instance can take it. That shows as
	// "address already in use" before readiness: boot again on a fresh port.
	// Any other early exit is a real failure and is thrown at once.
	for (let attempt = 1; ; attempt += 1) {
		try {
			return await bootOnce(options, await pickPort());
		} catch (error) {
			if (!(error instanceof PortTakenError) || attempt >= PORT_ATTEMPTS) throw error;
		}
	}
}

const PORT_ATTEMPTS = 5;

class PortTakenError extends Error {}

async function bootOnce(options: E2EServerOptions, port: number): Promise<E2EServer> {
	const repoDir = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..');
	const binary = join(repoDir, 'bin', 'kilasflow');
	const dataDir = options.dataDir ?? (await mkdtemp(join(tmpdir(), 'kilasflow-e2e-')));
	const baseURL = `http://127.0.0.1:${port}`;
	const logPath = join(dataDir, `kilasflow-${port}.log`);
	const sqliteRoot = join(dataDir, 'sqlite');

	const logStream = createWriteStream(logPath, { flags: 'a' });
	const chunks: string[] = [];
	const child: ChildProcess = spawn(binary, ['-config', ''], {
		cwd: repoDir,
		env: {
			...process.env,
			KILASFLOW_SERVER_HOST: '127.0.0.1',
			KILASFLOW_SERVER_PORT: String(port),
			KILASFLOW_DATABASE_DSN: join(dataDir, 'kilasflow.db'),
			// Inside the per-instance temp directory: the default ./data/sqlite
			// would resolve against the repository, where the binary runs.
			KILASFLOW_SQL_SQLITE_ROOT: sqliteRoot,
			// Same for the files runs store: per instance, never in the checkout.
			KILASFLOW_BINARY_ROOT: join(dataDir, 'binary'),
			KILASFLOW_OUTBOUND_ALLOWED_HOSTS: '127.0.0.1',
			...(options.stubEndpoint
				? { KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS: options.stubEndpoint }
				: {}),
			KILASFLOW_EMBED_SIGNING_KEY: randomBytes(32).toString('base64'),
			KILASFLOW_ENCRYPTION_KEY: randomBytes(32).toString('base64'),
			...(options.allowedOrigin ? { KILASFLOW_EMBED_ALLOWED_ORIGINS: options.allowedOrigin } : {}),
			...(options.codingAgent
				? {
						// Asked for before an agent starts. The scripted one calls nobody.
						KILASFLOW_OUTBOUND_ALLOWED_HOSTS: '127.0.0.1,api.anthropic.com',
						KILASFLOW_CODINGAGENT_MODE: 'host',
						KILASFLOW_CODINGAGENT_CLAUDE_PATH: options.codingAgent,
						KILASFLOW_CODINGAGENT_OPENCODE_PATH: '',
						KILASFLOW_CODINGAGENT_MAX_PERMISSION: 'commands',
						KILASFLOW_CODINGAGENT_WORKSPACE_ROOT: join(dataDir, 'agents', 'workspaces'),
						KILASFLOW_CODINGAGENT_STATE_ROOT: join(dataDir, 'agents', 'state')
					}
				: {}),
			...(options.commands
				? {
						KILASFLOW_COMMANDS_MODE: 'on',
						KILASFLOW_COMMANDS_ROOT: join(dataDir, 'commands'),
						KILASFLOW_FILES_ROOT: join(dataDir, 'files')
					}
				: {}),
			...(options.python ? { KILASFLOW_CODE_PYTHON_ENABLED: 'true' } : {}),
			...(options.connectedApps
				? { KILASFLOW_MCP_OAUTH: 'true', KILASFLOW_SERVER_PUBLIC_URL: baseURL }
				: {}),
			...(options.operatorKey
				? {
						KILASFLOW_AUTH_ENABLED: 'true',
						KILASFLOW_AUTH_SIGNING_KEY: randomBytes(32).toString('base64'),
						KILASFLOW_AUTH_OPERATOR_KEY: options.operatorKey
					}
				: { KILASFLOW_AUTH_ENABLED: options.signIn ?? process.env.KILASFLOW_AUTH_ENABLED ?? 'false' })
		},
		stdio: ['ignore', 'pipe', 'pipe']
	});
	child.stdout?.on('data', (chunk: Buffer) => {
		chunks.push(chunk.toString());
		// Teardown ends the stream while the child can still flush: an
		// unguarded write crashes the worker with ERR_STREAM_WRITE_AFTER_END.
		if (!logStream.writableEnded) logStream.write(chunk);
	});
	child.stderr?.on('data', (chunk: Buffer) => {
		chunks.push(chunk.toString());
		if (!logStream.writableEnded) logStream.write(chunk);
	});

	try {
		await waitForReady(child, `${baseURL}/api/v1/ready`, chunks);
	} catch (error) {
		logStream.end();
		await stop(child);
		if (child.exitCode !== null && chunks.join('').includes('address already in use')) {
			throw new PortTakenError(
				`port ${port} was taken before KilasFlow bound it; ${error instanceof Error ? error.message : String(error)}`
			);
		}
		throw error;
	}

	let closed = false;
	return {
		baseURL,
		port,
		pid: child.pid ?? 0,
		dataDir,
		sqliteRoot,
		logPath,
		close: async () => {
			if (closed) return;
			closed = true;
			logStream.end();
			await stop(child);
		}
	};
}

// Reserves a free loopback port by opening and closing a listener, the same
// pattern scripts/openapi-spec.mjs uses. The port comes from below 32768, under
// the ephemeral range Linux (32768-60999) and macOS (49152-65535) hand to
// outbound sockets: a port asked of the kernel with listen(0) comes from that
// same range, so an instance's own outbound calls (the gateway's proxying to
// Ollama, a stub's replies) could take it in the gap before the binary binds.
// startServer still retries if another worker picks the same port.
export async function freePort(): Promise<number> {
	for (let attempt = 0; attempt < 50; attempt += 1) {
		const candidate = LOW_PORT_MIN + Math.floor(Math.random() * (LOW_PORT_MAX - LOW_PORT_MIN));
		if (await canListen(candidate)) return candidate;
	}
	throw new Error(`Unable to reserve a local port between ${LOW_PORT_MIN} and ${LOW_PORT_MAX}`);
}

const LOW_PORT_MIN = 20_000;
const LOW_PORT_MAX = 32_000;

async function canListen(port: number): Promise<boolean> {
	const listener = net.createServer();
	const outcome = await new Promise<boolean>((resolveListen) => {
		listener.once('error', () => resolveListen(false));
		listener.once('listening', () => resolveListen(true));
		listener.listen(port, '127.0.0.1');
	});
	if (outcome) {
		listener.close();
		await once(listener, 'close');
	}
	return outcome;
}

// Readiness needs two signals. The child's own "http server listening" log
// line proves this process holds the port: without it, a 200 from /ready could
// come from whatever else bound the port in the gap (another instance), while
// this child is about to exit on "address already in use". Each probe has its
// own timeout, so a listener that accepts and never answers cannot hang it.
async function waitForReady(child: ChildProcess, readyURL: string, logs: string[]): Promise<void> {
	for (let attempt = 0; attempt < 80; attempt += 1) {
		if (child.exitCode !== null) {
			throw new Error(`KilasFlow exited before readiness:\n${logs.join('')}`);
		}
		if (logs.join('').includes('http server listening')) {
			try {
				const response = await fetch(readyURL, { signal: AbortSignal.timeout(2_000) });
				if (response.ok) return;
			} catch {
				// The binary is still starting.
			}
		}
		await new Promise((resolveDelay) => setTimeout(resolveDelay, 250));
	}
	throw new Error(`KilasFlow did not become ready:\n${logs.join('')}`);
}

async function stop(child: ChildProcess): Promise<void> {
	if (!child || child.exitCode !== null) return;
	child.kill('SIGTERM');
	let timer: ReturnType<typeof setTimeout> | undefined;
	await Promise.race([
		once(child, 'exit'),
		new Promise((resolveDelay) => {
			timer = setTimeout(resolveDelay, 5_000);
		})
	]);
	if (timer) clearTimeout(timer);
	if (child.exitCode === null) child.kill('SIGKILL');
}

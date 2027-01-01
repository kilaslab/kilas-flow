/**
 * Dumps the server's OpenAPI document to a file.
 *
 * The document comes from a real KilasFlow binary rather than a checked-in
 * copy, so a generated client can never drift from the API the server actually
 * serves. Both the web app and the host SDK import this, which is what keeps
 * their types generated from one contract instead of two.
 */

import { once } from 'node:events';
import { chmod, copyFile, mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import net from 'node:net';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawn } from 'node:child_process';

const repoDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');

/**
 * Builds and boots a server, hands its base URL to `fn`, and shuts it down
 * again whatever `fn` does. This is the boot half of `dumpOpenAPISpec` on its
 * own, for generators that read other endpoints of a real binary — the docs'
 * node catalogue reads `/api/v1/node-types` and `/api/v1/credential-types`
 * the same way this module reads `/api/openapi.json`. Those endpoints want a
 * sign-in on a server left to its defaults, so this one asks for none unless
 * `env` says otherwise.
 */
export async function withServerURL(fn, env = {}, { binary: built } = {}) {
	const workspace = await mkdtemp(join(tmpdir(), 'kilasflow-openapi-'));
	const port = await freePort();
	const baseURL = `http://127.0.0.1:${port}`;
	let server;

	try {
		const binary = join(workspace, 'kilasflow');
		if (built) {
			// A binary built already, such as the one `make dev` rebuilds on
			// every save. It is copied first, so a rebuild that replaces it
			// meanwhile cannot pull it out from under the server.
			await copyFile(built, binary);
			await chmod(binary, 0o755);
		} else {
			await run('go', ['build', '-o', binary, './cmd/kilasflow'], repoDir);
		}

		server = spawn(binary, ['-config', ''], {
			cwd: repoDir,
			env: {
				...process.env,
				KILASFLOW_SERVER_HOST: '127.0.0.1',
				KILASFLOW_SERVER_PORT: String(port),
				KILASFLOW_DATABASE_DSN: join(workspace, 'kilasflow.db'),
				KILASFLOW_AUTH_ENABLED: 'false',
				...env
			},
			stdio: 'pipe'
		});

		const logs = [];
		server.stderr.on('data', (chunk) => logs.push(chunk.toString()));
		server.stdout.on('data', (chunk) => logs.push(chunk.toString()));

		await waitForReady(server, `${baseURL}/api/v1/ready`, logs);
		return await fn(baseURL);
	} finally {
		await stop(server);
		await rm(workspace, { recursive: true, force: true });
	}
}

/**
 * Builds and runs the server, writes its OpenAPI document to `specPath`, and
 * shuts the server down again.
 */
export async function dumpOpenAPISpec(specPath, options = {}) {
	return withServerURL(async (baseURL) => {
		const response = await fetch(`${baseURL}/api/openapi.json`);
		if (!response.ok) {
			throw new Error(`OpenAPI endpoint returned ${response.status} ${response.statusText}`);
		}

		const document = await response.json();
		if (typeof document !== 'object' || document === null || !String(document.openapi ?? '').startsWith('3.1')) {
			throw new Error('KilasFlow did not expose an OpenAPI 3.1 document');
		}

		await mkdir(dirname(specPath), { recursive: true });
		await writeFile(specPath, `${JSON.stringify(document, null, 2)}\n`);
		return document;
	}, { KILASFLOW_AUTH_ENABLED: 'true' }, options);
}

async function freePort() {
	const listener = net.createServer();
	listener.listen(0, '127.0.0.1');
	await once(listener, 'listening');
	const address = listener.address();
	if (!address || typeof address === 'string') throw new Error('Unable to reserve a local port');
	listener.close();
	await once(listener, 'close');
	return address.port;
}

async function waitForReady(process, readyURL, logs) {
	for (let attempt = 0; attempt < 80; attempt += 1) {
		if (process.exitCode !== null) {
			throw new Error(`KilasFlow exited before readiness:\n${logs.join('')}`);
		}

		try {
			const response = await fetch(readyURL);
			if (response.ok) return;
		} catch {
			// The binary is still starting.
		}

		await new Promise((resolveDelay) => setTimeout(resolveDelay, 250));
	}

	throw new Error(`KilasFlow did not become ready:\n${logs.join('')}`);
}

export async function run(command, args, cwd) {
	const child = spawn(command, args, { cwd, stdio: 'inherit' });
	const [code] = await once(child, 'exit');
	if (code !== 0) throw new Error(`${command} ${args.join(' ')} failed with exit code ${code}`);
}

async function stop(process) {
	if (!process || process.exitCode !== null) return;
	process.kill('SIGTERM');
	let timer;
	await Promise.race([
		once(process, 'exit'),
		new Promise((resolveDelay) => {
			timer = setTimeout(resolveDelay, 5_000);
		})
	]);
	clearTimeout(timer);
	if (process.exitCode === null) process.kill('SIGKILL');
}

/**
 * Keeps the generated API client in step with the server while `make dev` runs.
 *
 * Air rebuilds ../.tmp/kilasflow on every Go save. This script notices the new
 * binary, reads the OpenAPI document from it, and regenerates
 * src/lib/api/generated only when the document changed, so a Go change that
 * adds or alters an operation reaches the web app without `make generate-api`.
 * A run that fails is reported and the next rebuild tries again; it never
 * stops the dev server.
 */

import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { stat } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const webDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const binary = resolve(webDir, '..', '.tmp', 'kilasflow');
const POLL_MS = 1000;
// Air writes the binary and then starts it; waiting for the size and time to
// settle keeps the copy from catching it half written.
const SETTLE_MS = 1500;

let seen = '';
let running = false;

async function fingerprint() {
	try {
		const info = await stat(binary);
		return `${info.mtimeMs}:${info.size}`;
	} catch {
		return '';
	}
}

async function regenerate() {
	running = true;
	try {
		const child = spawn(process.execPath, [join(webDir, 'scripts', 'generate-api-client.mjs'), '--binary', binary, '--if-changed'], {
			cwd: webDir,
			stdio: 'inherit'
		});
		const [code] = await once(child, 'exit');
		if (code !== 0) console.error('[api-client] could not regenerate the API client; the next rebuild tries again.');
	} finally {
		running = false;
	}
}

async function tick() {
	const now = await fingerprint();
	if (now && now !== seen && !running) {
		await new Promise((settle) => setTimeout(settle, SETTLE_MS));
		if ((await fingerprint()) === now) {
			seen = now;
			await regenerate();
		}
	}
	setTimeout(tick, POLL_MS);
}

void tick();

/**
 * Runs the Docker way of the embed quickstart's first three steps, with the
 * commands of the page itself: write the settings, start the image, make two
 * tenants. `e2e/tests/embed-quickstart.spec.ts` runs the whole page against a
 * binary; this proves that the same settings file also starts the container,
 * and that the keys it hands out work.
 *
 * It needs Docker, curl, openssl and an image: `kilasflow:latest` as `make
 * docker` tags it, or the one named in KILASFLOW_SMOKE_IMAGE.
 */
import { execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { e2eSnippets, parseSnippets } from '../docs/scripts/snippets.mjs';

const page = new URL('../docs/src/content/docs/guides/embed-quickstart.md', import.meta.url);
const image = process.env.KILASFLOW_SMOKE_IMAGE ?? 'kilasflow:latest';
const container = `kilasflow-quickstart-${process.pid}`;
const workDir = mkdtempSync(join(tmpdir(), 'kilasflow-quickstart.'));
const port = await freePort();
const url = `http://127.0.0.1:${port}`;
const blocks = e2eSnippets(parseSnippets(readFileSync(page, 'utf8')));

/** The page's block, with only what a shared machine has to change. */
function block(id) {
	const found = blocks.get(id);
	if (!found) throw new Error(`the quickstart has no "${id}" block`);
	return found.code
		.replaceAll('127.0.0.1:8080', `127.0.0.1:${port}`)
		.replace('docker run --rm', `docker run --rm --name ${container}`)
		.replace('kilasflow:local', image);
}

function freePort() {
	return new Promise((resolve, reject) => {
		const probe = createServer().once('error', reject);
		probe.listen(0, '127.0.0.1', () => {
			const { port: free } = probe.address();
			probe.close(() => resolve(free));
		});
	});
}

const run = (script) => execFileSync('sh', ['-ec', script], { cwd: workDir, stdio: ['ignore', 'ignore', 'inherit'] });

let log = '';
let exited = false;
try {
	run(block('settings'));
	const server = spawn('sh', ['-ec', block('server-docker')], { cwd: workDir });
	server.stdout.on('data', (chunk) => (log += chunk));
	server.stderr.on('data', (chunk) => (log += chunk));
	server.on('exit', () => (exited = true));

	const deadline = Date.now() + 60_000;
	while (!log.includes('http server listening')) {
		if (exited) throw new Error('the container stopped before it was ready');
		if (Date.now() > deadline) throw new Error('the container was not ready within a minute');
		await new Promise((resolve) => setTimeout(resolve, 250));
	}
	run(block('provision'));

	const settings = readFileSync(join(workDir, '.env.quickstart'), 'utf8');
	for (const name of ['TENANT_A_API_KEY', 'TENANT_B_API_KEY']) {
		const key = new RegExp(`^${name}=(\\S+)$`, 'm').exec(settings)?.[1];
		if (!key) throw new Error(`the page's commands wrote no ${name}`);
		const answer = await fetch(`${url}/api/v1/workflows`, { headers: { Authorization: `Bearer ${key}` } });
		if (!answer.ok) throw new Error(`${name} got ${answer.status} from the API`);
	}
	console.log('smoke-quickstart-docker: passed');
} catch (error) {
	console.error(log);
	console.error(`smoke-quickstart-docker: ${error.message}`);
	process.exitCode = 1;
} finally {
	try {
		execFileSync('docker', ['rm', '-f', container], { stdio: 'ignore' });
	} catch {
		// It is already gone.
	}
	rmSync(workDir, { recursive: true, force: true });
}

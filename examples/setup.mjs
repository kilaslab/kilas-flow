#!/usr/bin/env node
/**
 * One command from a fresh clone to two running example apps' worth of setup:
 *
 *   node examples/setup.mjs
 *
 * 1. Builds the local SDK packages the examples install (`--skip-packages`
 *    once they come from npm instead).
 * 2. Writes examples/.env for KilasFlow with fresh secrets, once.
 * 3. Starts KilasFlow with Docker Compose on http://localhost:8080 and waits
 *    for it (`--no-docker` to use a KilasFlow you run yourself: set
 *    KILASFLOW_URL and KILASFLOW_AUTH_OPERATOR_KEY).
 * 4. Creates the two tenants with the operator key and mints a key for each
 *    (provision.mjs), keeping the keys in examples/.tenants.json.
 * 5. Writes nextjs/.env.local and sveltekit/.env, which hold the tenant keys
 *    and never the operator key.
 *
 * Safe to run again: it keeps the secrets, the tenants and the keys it made.
 * No dependencies beyond Node 22.17+, pnpm and Docker.
 */
import { spawnSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { chmodSync, existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { provisionTenants, waitForReady } from './provision.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, '..');
const args = new Set(process.argv.slice(2));

if (args.has('--help')) {
	console.log('usage: node examples/setup.mjs [--skip-packages] [--no-docker]');
	process.exit(0);
}

// SvelteKit 3 needs Node 22.17 or later; Next.js 16 runs on less, but one
// floor for both keeps the README to one line.
const [major, minor] = process.versions.node.split('.').map(Number);
if (major < 22 || (major === 22 && minor < 17)) {
	console.error(`The examples need Node 22.17 or later; this is Node ${process.versions.node}.`);
	process.exit(1);
}

// Without Docker, the KilasFlow is the caller's own, and only the caller
// knows its operator key: the one setup.mjs generates fits only its container.
if (args.has('--no-docker') && !process.env.KILASFLOW_AUTH_OPERATOR_KEY) {
	console.error('--no-docker needs KILASFLOW_AUTH_OPERATOR_KEY (and KILASFLOW_URL, if not http://127.0.0.1:8080) for the KilasFlow you run.');
	process.exit(1);
}

function run(command, commandArgs, cwd) {
	console.log(`$ ${command} ${commandArgs.join(' ')}${cwd === repo ? '' : `   (in ${cwd.slice(repo.length + 1)})`}`);
	const result = spawnSync(command, commandArgs, { cwd, stdio: 'inherit' });
	if (result.status !== 0) {
		console.error(`\n${command} ${commandArgs.join(' ')} failed${result.error ? `: ${result.error.message}` : ''}`);
		process.exit(1);
	}
}

/** KEY=value lines, comments and blanks skipped. */
function readEnv(path) {
	if (!existsSync(path)) return {};
	const values = {};
	for (const line of readFileSync(path, 'utf8').split('\n')) {
		const match = /^([A-Z0-9_]+)=(.*)$/.exec(line.trim());
		if (match) values[match[1]] = match[2];
	}
	return values;
}

const secret = (bytes = 32) => randomBytes(bytes).toString('base64');
const urlSafe = (bytes = 32) => randomBytes(bytes).toString('base64url');

// 1. The packages the examples depend on by path, built as npm would ship them.
if (!args.has('--skip-packages')) {
	for (const dir of ['sdk', 'sdk-react', 'sdk-svelte']) {
		run('pnpm', ['install', '--frozen-lockfile'], join(repo, dir));
		run('pnpm', ['build'], join(repo, dir));
	}
}

// 2. KilasFlow's own configuration. The operator key has to be shaped like
//    every other key (kfa1_<hex>_<secret>) or the server refuses to start.
const kilasflowEnvPath = join(here, '.env');
const kilasflowEnv = readEnv(kilasflowEnvPath);
if (!existsSync(kilasflowEnvPath)) {
	Object.assign(kilasflowEnv, {
		KILASFLOW_AUTH_ENABLED: 'true',
		KILASFLOW_AUTH_SIGNING_KEY: secret(),
		KILASFLOW_AUTH_OPERATOR_KEY: `kfa1_${randomBytes(6).toString('hex')}_${urlSafe()}`,
		KILASFLOW_AUTH_BOOTSTRAP_EMAIL: 'owner@example.com',
		KILASFLOW_BOOTSTRAP_PASSWORD: urlSafe(18),
		KILASFLOW_ENCRYPTION_KEY: secret(),
		KILASFLOW_EMBED_SIGNING_KEY: secret(),
		KILASFLOW_EMBED_ALLOWED_ORIGINS: 'http://localhost:3000,http://localhost:3001'
	});
	writeFileSync(
		kilasflowEnvPath,
		[
			'# KilasFlow for the examples. Written once by setup.mjs; keep it out of git.',
			'# To run a released image instead of building this checkout, add a release',
			'# newer than v0.2.0 (the examples use features that came after it):',
			'#   KILASFLOW_IMAGE=ghcr.io/kilaslab/kilasflow:<version>',
			...Object.entries(kilasflowEnv).map(([key, value]) => `${key}=${value}`),
			''
		].join('\n'),
		{ mode: 0o600 }
	);
	console.log(`wrote ${kilasflowEnvPath}`);
}

// 3. KilasFlow itself.
const kilasflowUrl = process.env.KILASFLOW_URL ?? 'http://127.0.0.1:8080';
const operatorKey = process.env.KILASFLOW_AUTH_OPERATOR_KEY ?? kilasflowEnv.KILASFLOW_AUTH_OPERATOR_KEY;
if (!args.has('--no-docker')) {
	const image = process.env.KILASFLOW_IMAGE ?? kilasflowEnv.KILASFLOW_IMAGE;
	run('docker', ['compose', 'up', '-d', ...(image ? ['--pull', 'missing', '--no-build'] : ['--build'])], here);
}
console.log(`waiting for KilasFlow at ${kilasflowUrl} ...`);
await waitForReady(kilasflowUrl, 180_000);

// 4. The tenants and their keys, reusing the ones from an earlier run.
const statePath = join(here, '.tenants.json');
const known = existsSync(statePath) ? JSON.parse(readFileSync(statePath, 'utf8')) : {};
const keys = await provisionTenants({ baseUrl: kilasflowUrl, operatorKey, known });
writeFileSync(statePath, `${JSON.stringify(keys, null, 2)}\n`);
chmodSync(statePath, 0o600);

// 5. Each app's own environment: the tenant keys, its origin, its cookie secret.
const apps = [
	{ dir: 'nextjs', file: '.env.local', origin: 'http://localhost:3000' },
	{ dir: 'sveltekit', file: '.env', origin: 'http://localhost:3001' }
];
for (const app of apps) {
	const path = join(here, app.dir, app.file);
	const previous = readEnv(path);
	const values = {
		KILASFLOW_URL: kilasflowUrl,
		KILASFLOW_PUBLIC_URL: process.env.KILASFLOW_PUBLIC_URL ?? kilasflowUrl.replace('127.0.0.1', 'localhost'),
		APP_ORIGIN: app.origin,
		SESSION_SECRET: previous.SESSION_SECRET || urlSafe(),
		ACME_API_KEY: keys.acme,
		BIRCH_API_KEY: keys.birch
	};
	writeFileSync(path, `${Object.entries(values).map(([key, value]) => `${key}=${value}`).join('\n')}\n`);
	// The file holds two tenants' keys: readable by its owner only, also when it existed before.
	chmodSync(path, 0o600);
	console.log(`wrote examples/${app.dir}/${app.file}`);
}

console.log(`
Ready. KilasFlow is on ${kilasflowUrl}. Start either app:

  cd examples/nextjs && pnpm install && pnpm dev      # http://localhost:3000
  cd examples/sveltekit && pnpm install && pnpm dev   # http://localhost:3001

Sign in as Ana (Acme Coffee, admin), Vic (Acme Coffee, viewer) or Bima (Birch Books, admin).`);

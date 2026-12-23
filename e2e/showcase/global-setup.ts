import { execFile } from 'node:child_process';
import { promisify } from 'node:util';

import buildOnce from '../global-setup';

const run = promisify(execFile);

/** Where the shop scenes find the containers this setup started. */
export const SHOP_SERVICES = 'KILASFLOW_SHOWCASE_SHOP';

export interface ShopServices {
	postgres: { id: string; port: string };
	redis: { id: string; port: string };
}

async function container(image: string, port: number, args: string[] = []): Promise<{ id: string; port: string }> {
	const { stdout } = await run('docker', ['run', '-d', '--rm', '-p', `127.0.0.1::${port}`, ...args, image]);
	const id = stdout.trim();
	try {
		const mapped = await run('docker', ['port', id, `${port}/tcp`]);
		return { id, port: mapped.stdout.trim().split('\n')[0].split(':').pop()! };
	} catch (error) {
		await run('docker', ['rm', '-f', id]);
		throw error;
	}
}

// Over TCP: the socket answers during the image's first, temporary start.
async function ready(id: string): Promise<void> {
	const deadline = Date.now() + 60_000;
	for (;;) {
		try {
			await run('docker', ['exec', id, 'psql', '-h', '127.0.0.1', '-U', 'shop', '-d', 'postgres', '-Atc', 'SELECT 1']);
			return;
		} catch (error) {
			if (Date.now() > deadline) throw error;
			await new Promise((resolve) => setTimeout(resolve, 500));
		}
	}
}

// The PostgreSQL and the Redis of shop-backend.spec.ts live as long as the
// whole run. Starting or removing a container adds or removes a network
// interface, and Chromium then aborts every request in flight, in every
// worker, with ERR_NETWORK_CHANGED: a scene that removed its own containers
// broke the page another scene was loading.
export default async function globalSetup(): Promise<() => Promise<void>> {
	await buildOnce();
	const started: string[] = [];
	const stop = async () => {
		if (started.length > 0) await run('docker', ['rm', '-f', ...started]);
	};
	try {
		const postgres = await container('postgres:17-alpine', 5432, ['-e', 'POSTGRES_USER=shop', '-e', 'POSTGRES_PASSWORD=shop']);
		started.push(postgres.id);
		const redis = await container('redis:8-alpine', 6379);
		started.push(redis.id);
		await ready(postgres.id);
		process.env[SHOP_SERVICES] = JSON.stringify({ postgres, redis } satisfies ShopServices);
	} catch (error) {
		// Without Docker the other scenes still get their pictures; the shop's
		// say what they miss.
		await stop();
		started.length = 0;
		console.warn(`showcase: the shop scenes have no database: ${error instanceof Error ? error.message : error}`);
	}
	return stop;
}

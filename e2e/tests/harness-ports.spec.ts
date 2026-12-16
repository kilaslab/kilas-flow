import { once } from 'node:events';
import net from 'node:net';

import { test, expect } from '@playwright/test';

import { freePort, startServer } from '../helpers/server';

// The harness reserves a port, releases it and hands it to the binary. In
// that gap something else can bind it: CI once failed ai-agent-ollama on
// "bind: address already in use" (PR #294). These tests pin both halves of the
// fix without a browser: the port comes from outside the kernel's ephemeral
// range, and a port taken in the gap costs a retry, not the test.

async function hold(port: number): Promise<net.Server> {
	const listener = net.createServer();
	listener.listen(port, '127.0.0.1');
	await once(listener, 'listening');
	return listener;
}

async function release(listener: net.Server): Promise<void> {
	listener.close();
	await once(listener, 'close');
}

test('freePort hands out ports below the ephemeral range, free to bind', async () => {
	for (let i = 0; i < 25; i += 1) {
		const port = await freePort();
		// Linux hands outbound sockets 32768-60999, macOS 49152-65535.
		expect(port).toBeGreaterThanOrEqual(20_000);
		expect(port).toBeLessThan(32_768);
		await release(await hold(port));
	}
});

test('a port taken before the binary binds it is retried on a fresh port', async () => {
	const taken = await freePort();
	const squatter = await hold(taken);
	const offered: number[] = [];
	try {
		const server = await startServer({
			pickPort: async () => {
				const port = offered.length === 0 ? taken : await freePort();
				offered.push(port);
				return port;
			}
		});
		try {
			expect(offered).toHaveLength(2);
			expect(server.port).toBe(offered[1]);
			expect(server.port).not.toBe(taken);
			const ready = await fetch(`${server.baseURL}/api/v1/ready`);
			expect(ready.ok).toBe(true);
		} finally {
			await server.close();
		}
	} finally {
		await release(squatter);
	}
});

test('a port that stays taken fails after five attempts, with the boot log', async () => {
	const taken = await freePort();
	const squatter = await hold(taken);
	let attempts = 0;
	try {
		const failure = await startServer({
			pickPort: async () => {
				attempts += 1;
				return taken;
			}
		}).then(
			() => null,
			(error: unknown) => error
		);
		expect(failure).toBeInstanceOf(Error);
		expect((failure as Error).message).toContain(`port ${taken} was taken`);
		expect((failure as Error).message).toContain('address already in use');
		expect(attempts).toBe(5);
	} finally {
		await release(squatter);
	}
});

test('an early exit for any other reason is not retried', async () => {
	let attempts = 0;
	const failure = await startServer({
		// Port 0 fails the binary's own config validation (1-65535) before it
		// listens: a startup failure that no fresh port would fix.
		pickPort: async () => {
			attempts += 1;
			return 0;
		}
	}).then(
		() => null,
		(error: unknown) => error
	);
	expect(failure).toBeInstanceOf(Error);
	expect((failure as Error).message).not.toContain('was taken');
	expect(attempts).toBe(1);
});

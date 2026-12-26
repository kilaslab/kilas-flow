import { afterEach, describe, expect, it, vi } from 'vitest';

import { downloadRun } from './shown-run';

afterEach(() => vi.unstubAllGlobals());

describe('downloadRun', () => {
	it('saves the whole run, with nothing left out', async () => {
		const fetched = vi.fn(async (_url: string, _init?: RequestInit) => new Response('{"id":"exec_1"}'));
		vi.stubGlobal('fetch', fetched);
		const save = vi.fn();
		await downloadRun('exec_1', save);
		expect(fetched.mock.calls[0]![0]).toBe('/api/v1/executions/exec_1');
		const [blob, name] = save.mock.calls[0]!;
		expect(await (blob as Blob).text()).toBe('{"id":"exec_1"}');
		expect(name).toBe('exec_1.json');
	});

	it('passes on why the server refused', async () => {
		vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ status: 507, detail: 'too much' }), { status: 507, headers: { 'Content-Type': 'application/problem+json' } }));
		await expect(downloadRun('exec_1', vi.fn())).rejects.toThrow('too much');
	});
});

import { readFileSync } from 'node:fs';
import { relative } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { ApiError } from '#lib/api/http.js';
import { sourceFiles } from '#lib/design-system/class-scan.js';

import { deleteEach } from './bulk-delete';

describe('deleting several rows', () => {
	it('goes on past a failure, and says what went, how many did not and why the first did not', async () => {
		const asked: string[] = [];
		const result = await deleteEach(['a', 'b', 'c', 'd'], async (id) => {
			asked.push(id);
			if (id === 'b') throw new ApiError(409, 'b is running');
			if (id === 'c') throw new ApiError(500, 'c broke');
		});
		expect(asked).toEqual(['a', 'b', 'c', 'd']);
		expect(result).toEqual({ deleted: ['a', 'd'], failed: 2, firstFailure: 'b is running' });
	});

	it('counts a row that is already gone as deleted', async () => {
		const result = await deleteEach(['a', 'b'], async (id) => {
			if (id === 'a') throw new ApiError(404, 'not found');
		});
		expect(result).toEqual({ deleted: ['a', 'b'], failed: 0, firstFailure: null });
	});

	it('stops when the session has ended, and counts every row left as not deleted', async () => {
		const asked: string[] = [];
		const result = await deleteEach(['a', 'b', 'c', 'd', 'e'], async (id) => {
			asked.push(id);
			if (id === 'b') throw new ApiError(403, 'not yours');
			if (id === 'c') throw new ApiError(401, 'sign in first');
		});
		expect(asked).toEqual(['a', 'b', 'c']);
		expect(result).toEqual({ deleted: ['a'], failed: 4, firstFailure: 'not yours' });
	});

	it('sends one request at a time', async () => {
		let running = 0;
		let most = 0;
		await deleteEach(['a', 'b', 'c'], async () => {
			most = Math.max(most, (running += 1));
			await new Promise((done) => setTimeout(done, 1));
			running -= 1;
		});
		expect(most).toBe(1);
	});
});

// A browser's own confirm(), alert() and prompt() take neither the app's theme
// nor its language for their buttons, and a page embedded in another origin's
// frame may not open them at all: every question is asked in a dialog.
describe('native dialogs', () => {
	const SRC = fileURLToPath(new URL('../../', import.meta.url));
	const natives = (source: string) =>
		['confirm', 'alert', 'prompt'].flatMap((name) => {
			const own = new RegExp(`function ${name}\\(|(?:const|let) ${name}\\b`).test(source);
			const calls = own ? new RegExp(`\\b(?:window|globalThis|self)\\.${name}\\(`, 'g') : new RegExp(`(?:\\b(?:window|globalThis|self)\\.|(?<![\\w.$]))${name}\\(`, 'g');
			return source.match(calls) ?? [];
		});

	it('finds the calls it looks for', () => {
		expect(natives('if (!confirm(text)) return; window.alert("x"); globalThis.prompt();')).toEqual(['confirm(', 'window.alert(', 'globalThis.prompt(']);
		expect(natives('async function confirm() {} void confirm(); dialog.confirm(); m.alert(); openConfirm(x)')).toEqual([]);
	});

	it('are used nowhere in the app', () => {
		const files = sourceFiles(SRC);
		expect(files.length).toBeGreaterThan(100);
		const bad = files.flatMap((file) => natives(readFileSync(file, 'utf8')).map((call) => `${relative(SRC, file)}: ${call}`));
		expect(bad).toEqual([]);
	});
});

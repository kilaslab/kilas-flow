import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { afterEach, describe, expect, it } from 'vitest';

import { setLocale } from '#lib/i18n/locale.svelte.js';

import { localizeIssues, localizeServerMessage, SERVER_SENTENCES } from './server-messages';

const REPOSITORY = fileURLToPath(new URL('../../../../', import.meta.url));

/** The Go sources a person's save, activation and run take their sentences from. */
function serverSource(): string {
	const files = ['internal/workflow', 'internal/api/handlers', 'internal/loadoptions', 'internal/safehttp', 'internal/staging', 'nodes'].flatMap((directory) =>
		readdirSync(join(REPOSITORY, directory))
			.filter((name) => name.endsWith('.go') && !name.endsWith('_test.go'))
			.map((name) => join(REPOSITORY, directory, name))
	);
	// A sentence split over two string literals is one sentence.
	return files.map((file) => readFileSync(file, 'utf8')).join('\n').replace(/"\s*\+\s*"/g, '');
}

afterEach(() => setLocale('en'));

describe('the sentences this table knows', () => {
	it('are the ones the server writes', () => {
		const source = serverSource();
		for (const [sentence] of SERVER_SENTENCES) {
			for (const part of sentence.split(/\{[qn*]\}/)) {
				expect(source, `"${sentence}" is no longer written by the server`).toContain(part);
			}
		}
	});

	it('all have a wording of their own in Indonesian', () => {
		for (const [sentence] of SERVER_SENTENCES) {
			const written = sentence.replaceAll('{q}', '"Step"').replaceAll('{n}', '2').replaceAll('{*}', 'thing');
			setLocale('en');
			const english = localizeServerMessage(written);
			setLocale('id');
			expect(localizeServerMessage(written), sentence).not.toBe(english);
			expect(localizeServerMessage(written), sentence).not.toBe(written);
		}
	});
});

describe('localizeServerMessage', () => {
	it('says a refused step in the language of the editor, by its name', () => {
		setLocale('id');
		expect(localizeServerMessage('workflow node "Kirim balasan" is disconnected from the trigger')).toBe('"Kirim balasan" belum tersambung ke trigger, jadi tidak akan pernah jalan');
	});

	it('reads through what the server puts in front of a sentence', () => {
		setLocale('id');
		const inner = localizeServerMessage('a tool needs a description that says when to use it: the agent decides from it');
		expect(localizeServerMessage('node "Tool \\"cek\\"" configuration is invalid: a tool needs a description that says when to use it: the agent decides from it')).toBe(
			`"Tool "cek"": ${inner}`
		);
		const failed =
			'node "Simpan": item 2: none of the incoming fields can be saved in this data table, because it has no column with this name: nama, telepon. Rename the fields to match the columns, or map each column instead';
		expect(localizeServerMessage(failed)).toMatch(/^"Simpan": Item 2: .*nama, telepon/);
	});

	it('says how an address of the server itself can be allowed, without the call in front of it', () => {
		const refused =
			'Get "http://localhost:3000/orders": request target is not allowed: loopback address 127.0.0.1: this server keeps workflows away from its own machine and network; whoever runs it can allow this one by adding "localhost:3000" to outbound.allowed_private_endpoints';
		expect(localizeServerMessage(refused)).toMatch(/^127\.0\.0\.1 is on the server itself.*"localhost:3000"/);
	});

	it('says what to write where a step takes the names of fields', () => {
		const refused = (todo: string) => localizeServerMessage(`node "Unik" configuration is invalid: "Fields to compare" takes the names of fields, not an expression: ${todo}`);
		setLocale('id');
		expect(refused('switch it to Fixed and write No. HP')).toBe('"Unik": Isi dengan nama field, bukan expression: ubah ke Fixed lalu tulis No. HP');
		expect(refused('write the name itself, such as id')).toBe('"Unik": Isi dengan nama field, bukan expression: tulis nama field-nya, misalnya id');
		expect(localizeServerMessage('node "Unik": no item has a field called telepon, so there is nothing to compare')).toMatch(/^"Unik": .*telepon/);
	});

	it('leaves a sentence it does not know whole, the step in front of it included', () => {
		setLocale('id');
		for (const text of ['', 'dial tcp: connection refused', 'node "HTTP": item 1: dial tcp: connection refused', 'node "A" configuration is invalid: url must be absolute']) {
			expect(localizeServerMessage(text)).toBe(text);
		}
	});

	it('reads a name written to look like the server, however long, in one pass', () => {
		const layer = 'node "a" configuration is invalid: node "a": ';
		for (const layers of [2, 40, 90]) {
			const crafted = `node "a" configuration is invalid: ${layer.repeat(layers)}node "a" is odd`;
			const started = performance.now();
			expect(localizeServerMessage(crafted)).toBe(crafted);
			expect(performance.now() - started).toBeLessThan(200);
		}
		const long = `node "${'a": '.repeat(100_000)}`;
		expect(localizeServerMessage(long)).toBe(long);
	});

	it('keeps an issue it has nothing to say about as the same object', () => {
		const known = { message: 'workflow graph must contain at least one trigger root', code: 'graph.invalid_topology' };
		const unknown = { message: 'something new', nodeID: 'a' };
		const issues = localizeIssues([known, unknown]);
		expect(issues[0]).toEqual({ ...known, message: 'This workflow needs a trigger to start it' });
		expect(issues[1]).toBe(unknown);
	});
});

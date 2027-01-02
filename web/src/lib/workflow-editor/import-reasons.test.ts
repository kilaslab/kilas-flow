import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { afterEach, beforeAll, describe, expect, it } from 'vitest';

import { setLocale } from '#lib/i18n/locale.svelte.js';

import { IMPORT_REASONS } from './import-reasons.id';
import { importReason, loadImportReasons } from './import-reasons.svelte';

const IMPORTER = fileURLToPath(new URL('../../../../internal/interop/n8n/', import.meta.url));

beforeAll(loadImportReasons);
afterEach(() => setLocale('en'));

describe('the sentences this table knows', () => {
	it('are the ones the importer writes', () => {
		const source = readdirSync(IMPORTER)
			.filter((name) => name.endsWith('.go') && !name.endsWith('_test.go'))
			.map((name) => readFileSync(join(IMPORTER, name), 'utf8'))
			.join('\n')
			.replace(/"\s*\+\s*"/g, '')
			.replaceAll('\\"', '"');
		const gone = IMPORT_REASONS.map(([english]) => english).filter((english) => english.split(/\{[qn*]\}/).some((part) => !source.includes(part)));
		// A few are put together there from pieces. One reworded there is shown in
		// English until it is reworded here, so some may be, and a table nobody
		// keeps up may not.
		expect(gone.length, `no longer written by the importer:\n${gone.join('\n')}`).toBeLessThanOrEqual(IMPORT_REASONS.length / 10);
	});

	it('are told apart, and use the parts they have', () => {
		setLocale('id');
		for (const [english, indonesian] of IMPORT_REASONS) {
			const parts = english.match(/\{[qn*]\}/g)?.length ?? 0;
			for (const [, index] of indonesian.matchAll(/\{(\d)[!;|]?\}/g)) expect(Number(index), english).toBeLessThanOrEqual(parts);
			expect(indonesian).not.toMatch(/[–—]/);
			if (/\{\d[!;|]\}/.test(indonesian)) continue;
			const expected = indonesian.replace(/\{(\d)\}/g, (_, index: string) => ['a', 'b', 'c', 'd', 'e'][Number(index) - 1]);
			let at = 0;
			let digits = true;
			const written = english.replace(/\{([qn*])\}/g, (_, kind: string) => {
				if (kind === 'n') digits = false;
				const letter = ['a', 'b', 'c', 'd', 'e'][at++];
				return kind === 'q' ? `"${letter}"` : kind === 'n' ? '7' : letter;
			});
			if (digits) expect(importReason(written)).toBe(expected);
			else expect(importReason(written)).not.toBe(written);
		}
	});
});

describe('importReason', () => {
	const unbound =
		'this node used gmailOAuth2 "Gmail account", googlePalmApi in n8n. Credential identifiers belong to the instance they came from, so the node was imported unbound: ' +
		'create a KilasFlow "Gmail OAuth2" credential (type gmailOAuth2) and attach it; create a httpBearerAuth credential or a KilasFlow "Gemini" credential (type googleGeminiApi) and attach it before activating.';

	it('says which credentials to make, each by its name', () => {
		setLocale('id');
		expect(importReason(unbound)).toBe(
			'Di n8n node ini memakai gmailOAuth2 "Gmail account", googlePalmApi. Isi credential tidak ikut di file n8n, jadi node ini belum punya credential. Sebelum otomasi diaktifkan: ' +
				'buat credential KilasFlow "Gmail OAuth2" (tipe gmailOAuth2), lalu pasang di node ini; buat credential httpBearerAuth atau credential KilasFlow "Gemini" (tipe googleGeminiApi), lalu pasang di node ini.'
		);
	});

	it('says what a node that did not import is, and what that means', () => {
		setLocale('id');
		const means = ' It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced.';
		expect(importReason(`KilasFlow has no equivalent of the n8n node "n8n-nodes-base.airtable".${means}`)).toBe(
			'KilasFlow belum punya padanan untuk node n8n "n8n-nodes-base.airtable". Tempatnya diisi node pengganti sementara: otomasi bisa diedit, tapi belum bisa dijalankan sampai node ini diganti.'
		);
		// A cause with no translation keeps the whole sentence as it was.
		expect(importReason(`this Airtable node is version 1.${means}`)).toBe(`this Airtable node is version 1.${means}`);
	});

	it('leaves the report alone in English, and a sentence it does not know in any language', () => {
		expect(importReason(unbound)).toBe(unbound);
		setLocale('id');
		for (const text of ['', 'this node is new here', 'a '.repeat(3000)]) expect(importReason(text)).toBe(text);
	});
});

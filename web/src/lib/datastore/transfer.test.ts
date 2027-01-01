import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import * as m from '#lib/paraglide/messages.js';

import {
	exportFilename,
	exportRowsURL,
	filenameFromDisposition,
	importRowsURL,
	severityLabel,
	summarizeReport,
	importZone,
	uploadImport
} from './transfer';

describe('exportRowsURL', () => {
	it('leaves the toggle off the URL when system columns are excluded', () => {
		expect(exportRowsURL('datastore_1', false)).toBe('/api/v1/datastores/datastore_1/rows/export');
	});

	it('carries the toggle when system columns are included', () => {
		expect(exportRowsURL('datastore_1', true)).toBe(
			'/api/v1/datastores/datastore_1/rows/export?includeSystemColumns=true'
		);
	});

	it('encodes the datastore id', () => {
		expect(exportRowsURL('a/b', false)).toBe('/api/v1/datastores/a%2Fb/rows/export');
		expect(importRowsURL('a/b')).toBe('/api/v1/datastores/a%2Fb/rows/import?timezone=' + encodeURIComponent(importZone()));
	});
});

describe('filenameFromDisposition', () => {
	it('reads a quoted filename', () => {
		expect(filenameFromDisposition('attachment; filename="datastore-abc.csv"')).toBe('datastore-abc.csv');
	});

	it('reads a bare filename', () => {
		expect(filenameFromDisposition('attachment; filename=export.csv')).toBe('export.csv');
	});

	it('falls back to null when no filename rides along', () => {
		expect(filenameFromDisposition(null)).toBeNull();
		expect(filenameFromDisposition('attachment')).toBeNull();
		expect(filenameFromDisposition('attachment; filename=""')).toBeNull();
	});

	it('decodes the RFC 5987 filename* the server sends for a non-ASCII table name', () => {
		expect(filenameFromDisposition("attachment; filename*=utf-8''Donn%C3%A9es%202026.csv")).toBe(
			'Données 2026.csv'
		);
	});

	it('prefers filename* over the plain filename', () => {
		expect(
			filenameFromDisposition(`attachment; filename="Donnees.csv"; filename*=UTF-8''Donn%C3%A9es.csv`)
		).toBe('Données.csv');
	});

	it('unescapes a quoted pair inside a quoted filename', () => {
		expect(filenameFromDisposition('attachment; filename="Q3 \\"final\\" report.csv"')).toBe(
			'Q3 "final" report.csv'
		);
	});
});

describe('exportFilename', () => {
	it('names the file after the table', () => {
		expect(exportFilename('[ux-ops] Leads', 'datastore_1')).toBe('[ux-ops] Leads.csv');
	});

	it('turns path separators into hyphens so the name stays one file', () => {
		expect(exportFilename('north/south\\east', 'datastore_1')).toBe('north-south-east.csv');
	});

	it('falls back to the id when the name is blank', () => {
		expect(exportFilename('   ', 'datastore_1')).toBe('datastore-datastore_1.csv');
	});
});

describe('severityLabel', () => {
	it('renders the workflow report vocabulary', () => {
		expect(severityLabel('blocking')).toBe('Blocking');
		expect(severityLabel('lossy')).toBe('Lossy');
		expect(severityLabel('dropped')).toBe('Dropped');
	});

	it('passes unknown severities through rather than blanking them', () => {
		expect(severityLabel('warning')).toBe('warning');
	});
});

describe('summarizeReport', () => {
	it('counts rows with singular and plural', () => {
		expect(summarizeReport({ inserted: 1, skipped: 0, failed: [] })).toBe('1 row imported');
		expect(summarizeReport({ inserted: 3, skipped: 0, failed: [] })).toBe('3 rows imported');
	});

	it('notes skipped blank lines', () => {
		expect(summarizeReport({ inserted: 2, skipped: 1, failed: [] })).toBe(
			'2 rows imported, 1 blank line skipped'
		);
	});
});

describe('uploadImport', () => {
	const fetchMock = vi.fn<typeof fetch>();
	const file = new Blob(['name\nRina\n']);
	const answer = (status: number, body: unknown) => async () => new Response(JSON.stringify(body), { status });
	const job = (state: string, more = {}) => ({ id: 'job_1', state, inserted: 0, updated: 0, skipped: 0, failed: [], ...more });
	const calls = () => fetchMock.mock.calls.map(([url, init]) => `${init?.method} ${String(url).replace('/api/v1/datastores/d1/rows/', '').replace(`timezone=${encodeURIComponent(importZone())}`, 'zone')}`);
	beforeEach(() => {
		vi.useFakeTimers();
		vi.stubGlobal('fetch', fetchMock);
	});
	afterEach(() => {
		vi.useRealTimers();
		vi.unstubAllGlobals();
		fetchMock.mockReset();
	});

	it('answers a file of ordinary size with one request', async () => {
		fetchMock.mockImplementationOnce(answer(200, { inserted: 1, skipped: 0, failed: [] }));
		expect(await uploadImport('d1', file)).toMatchObject({ inserted: 1 });
		expect(calls()).toEqual(['POST import?zone']);
	});

	it('sends a file too large for one request as a job, and follows it through a server that is away and a session that ends', async () => {
		fetchMock
			.mockImplementationOnce(answer(413, { detail: 'send this file with async=true' }))
			.mockImplementationOnce(answer(202, job('queued')))
			.mockImplementationOnce(answer(200, job('running')))
			.mockRejectedValueOnce(new TypeError('Failed to fetch'))
			.mockImplementationOnce(answer(401, { detail: 'the embed session has expired' }))
			.mockImplementationOnce(answer(200, job('succeeded', { inserted: 90000, skipped: 2 })));
		const report = uploadImport('d1', file);
		await vi.advanceTimersByTimeAsync(4100);
		expect(await report).toEqual({ inserted: 90000, skipped: 2, failed: [] });
		expect(calls()).toEqual(['POST import?zone', 'POST import?zone&async=true', 'GET import/job_1', 'GET import/job_1', 'GET import/job_1', 'GET import/job_1']);
	});

	it('gives the rows that kept a file out, or why it was not written', async () => {
		const refused = [{ line: 2, column: 'age', severity: 'blocking', reason: 'needs a number' }];
		fetchMock.mockImplementationOnce(answer(413, {})).mockImplementationOnce(answer(202, job('failed', { failed: refused })));
		expect(await uploadImport('d1', file)).toEqual({ inserted: 0, skipped: 0, failed: refused });

		fetchMock.mockImplementationOnce(answer(413, {})).mockImplementationOnce(answer(202, job('failed', { failed: null, error: 'the server stopped' })));
		await expect(uploadImport('d1', file)).rejects.toThrow('the server stopped');
	});

	it('says what to do with a file too large for a job as well', async () => {
		fetchMock.mockImplementation(answer(413, { detail: 'an import takes at most 16777216 bytes' }));
		await expect(uploadImport('d1', file)).rejects.toThrow(m.datastores_error_file_too_large());
	});
});

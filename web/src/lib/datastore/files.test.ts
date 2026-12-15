import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { clearFileCell, downloadFileCell, fileCellActions, fileCellURL, uploadFileCell } from './files';

const meta = { id: 'file_00000000-0000-0000-0000-000000000000', name: 'scan.pdf', size: 3, mimeType: 'application/pdf', sha256: '' };

describe('file cell requests', () => {
	let fetchMock: ReturnType<typeof vi.fn>;
	let saved: { href: string; download: string }[];

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
		saved = [];
		vi.stubGlobal('URL', Object.assign(Object.create(URL), URL, {
			createObjectURL: () => 'blob:file',
			revokeObjectURL: () => undefined
		}));
		// The tests run without a DOM: saveBlob's anchor is a stand-in that
		// records what a click would have saved.
		vi.stubGlobal('document', {
			body: { appendChild: () => undefined },
			createElement: () => {
				const anchor = { href: '', download: '', click: () => saved.push({ href: anchor.href, download: anchor.download }), remove: () => undefined };
				return anchor;
			}
		});
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
	});

	it('encodes every part of the cell path', () => {
		expect(fileCellURL('datastore_1', '7', 'scan')).toBe('/api/v1/datastores/datastore_1/rows/7/files/scan');
		expect(fileCellURL('a/b', 7, 'c d')).toBe('/api/v1/datastores/a%2Fb/rows/7/files/c%20d');
	});

	it('downloads the bytes and saves them under the name the server gives', async () => {
		fetchMock.mockResolvedValue(
			new Response('%PDF', { status: 200, headers: { 'Content-Disposition': `attachment; filename="r_sum_.pdf"; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf` } })
		);
		const result = await downloadFileCell('datastore_1', '7', 'scan', meta);
		expect(result.filename).toBe('résumé.pdf');
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe('/api/v1/datastores/datastore_1/rows/7/files/scan');
		expect(new Headers(init.headers).get('Accept')).toBe('*/*');
		expect(saved).toEqual([{ href: 'blob:file', download: 'résumé.pdf' }]);
	});

	it("falls back to the cell's own name when the server suggests none", async () => {
		fetchMock.mockResolvedValue(new Response('%PDF', { status: 200 }));
		expect((await downloadFileCell('datastore_1', '7', 'scan', meta)).filename).toBe('scan.pdf');
	});

	it('refuses a failed download and saves nothing', async () => {
		fetchMock.mockResolvedValue(
			new Response(JSON.stringify({ title: 'Not Found', detail: 'the cell holds no file' }), {
				status: 404,
				headers: { 'Content-Type': 'application/problem+json' }
			})
		);
		await expect(downloadFileCell('datastore_1', '7', 'scan', meta)).rejects.toThrow('the cell holds no file');
		expect(saved).toEqual([]);
	});

	it("uploads the file's bytes with its name and the browser's type as the claim", async () => {
		fetchMock.mockResolvedValue(Response.json({ id: 7, scan: meta }));
		const file = new File(['a,b\n'], 'report.csv', { type: 'text/csv' });
		expect(await uploadFileCell('datastore_1', '7', 'scan', file)).toEqual(meta);
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe('/api/v1/datastores/datastore_1/rows/7/files/scan?name=report.csv');
		expect(init.method).toBe('PUT');
		expect(new Headers(init.headers).get('Content-Type')).toBe('text/csv');
		expect(init.body).toBe(file);
	});

	it('claims application/octet-stream when the browser knows no type', async () => {
		fetchMock.mockResolvedValue(Response.json({ id: 7, scan: meta }));
		await uploadFileCell('datastore_1', '7', 'scan', new File(['x'], 'blob.bin'));
		expect(new Headers(fetchMock.mock.calls[0][1].headers).get('Content-Type')).toBe('application/octet-stream');
	});

	it('clears a cell with DELETE', async () => {
		fetchMock.mockResolvedValue(Response.json({ id: 7, scan: null }));
		await clearFileCell('datastore_1', '7', 'scan');
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe('/api/v1/datastores/datastore_1/rows/7/files/scan');
		expect(init.method).toBe('DELETE');
	});
});

describe('fileCellActions', () => {
	it('downloads wherever the rows are read, and uploads or clears only where rows are written', () => {
		// A read-only grid (an embed session with datastore:read alone).
		expect(fileCellActions(false, true, false)).toEqual({ download: true, upload: false, clear: false });
		expect(fileCellActions(false, false, true)).toEqual({ download: false, upload: false, clear: false });
		// A grid that writes rows.
		expect(fileCellActions(true, true, false)).toEqual({ download: true, upload: true, clear: true });
		// An empty cell has nothing to clear or download, but takes an upload.
		expect(fileCellActions(true, false, true)).toEqual({ download: false, upload: true, clear: false });
		// A cell whose stored text is not a file opens nothing, yet can be cleared.
		expect(fileCellActions(true, false, false)).toEqual({ download: false, upload: true, clear: true });
	});
});

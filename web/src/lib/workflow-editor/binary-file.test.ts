import { afterEach, describe, expect, it, vi } from 'vitest';

import { ApiError } from '#lib/api/http.js';

import {
	PREVIEW_TEXT_LIMIT,
	SAVE_URL_LIFETIME_MS,
	charsetOf,
	downloadName,
	executionBinaryPath,
	fetchExecutionBinary,
	filesHeldBy,
	loadPreview,
	mediaTypeEssence,
	previewKind,
	previewText,
	saveBlob
} from './binary-file';

afterEach(() => {
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
});

describe('filesHeldBy', () => {
	it('fetches a run’s files from its execution', () => {
		expect(filesHeldBy('exec-1', 'succeeded')).toBe('exec-1');
		expect(filesHeldBy('exec-1', 'reused')).toBe('exec-1');
		expect(filesHeldBy('exec-1', undefined)).toBe('exec-1');
	});

	it('fetches nothing for a pinned run or without an execution', () => {
		expect(filesHeldBy('exec-1', 'pinned')).toBeNull();
		expect(filesHeldBy(null, 'succeeded')).toBeNull();
		expect(filesHeldBy('', 'succeeded')).toBeNull();
		expect(filesHeldBy(undefined, undefined)).toBeNull();
	});
});

describe('previewKind', () => {
	it('previews the types the server lets show inline', () => {
		expect(previewKind('image/png')).toBe('image');
		expect(previewKind('image/jpeg')).toBe('image');
		expect(previewKind('image/gif')).toBe('image');
		expect(previewKind('image/webp')).toBe('image');
		expect(previewKind('image/avif')).toBe('image');
		expect(previewKind('application/pdf')).toBe('pdf');
		expect(previewKind('application/json')).toBe('json');
		expect(previewKind('text/plain')).toBe('text');
		expect(previewKind('text/csv')).toBe('text');
		expect(previewKind('text/markdown')).toBe('text');
	});

	it('reads the type without its parameters and case', () => {
		expect(previewKind('Text/Plain; charset=utf-8')).toBe('text');
		expect(previewKind('  IMAGE/PNG ')).toBe('image');
		expect(previewKind('application/json;charset=utf-8')).toBe('json');
	});

	it('offers no preview for a type that could run script or is unknown', () => {
		for (const type of [
			'text/html',
			'image/svg+xml',
			'application/xhtml+xml',
			'text/xml',
			'application/xml',
			'text/javascript',
			'application/javascript',
			'application/octet-stream',
			'image/x-icon',
			'',
			null,
			undefined
		]) {
			expect(previewKind(type), String(type)).toBeNull();
		}
	});

	it('is not fooled by a safe type named in a parameter', () => {
		expect(previewKind('text/html; x=image/png')).toBeNull();
		expect(mediaTypeEssence('text/html; x=image/png')).toBe('text/html');
	});
});

describe('executionBinaryPath', () => {
	it('builds the same-origin path and encodes both ids', () => {
		expect(executionBinaryPath('exec_1', 'bin_1')).toBe('/api/v1/executions/exec_1/binary/bin_1');
		expect(executionBinaryPath('a/b', '../c?d')).toBe('/api/v1/executions/a%2Fb/binary/..%2Fc%3Fd');
	});

	it('asks for an attachment only when downloading', () => {
		expect(executionBinaryPath('exec_1', 'bin_1', true)).toBe('/api/v1/executions/exec_1/binary/bin_1?download=true');
	});
});

describe('fetchExecutionBinary', () => {
	it('fetches the bytes and accepts any type', async () => {
		const bytes = new Uint8Array([0xff, 0x00, 0x89]);
		const fetchMock = vi.fn(async () => new Response(bytes, { status: 200, headers: { 'Content-Type': 'image/png' } }));
		vi.stubGlobal('fetch', fetchMock);

		const blob = await fetchExecutionBinary('exec_1', 'bin_1', true);

		expect(new Uint8Array(await blob.arrayBuffer())).toEqual(bytes);
		expect(blob.type).toBe('image/png');
		const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
		expect(url).toBe('/api/v1/executions/exec_1/binary/bin_1?download=true');
		expect(new Headers(init.headers).get('Accept')).toBe('*/*');
	});

	it('turns a refusal into an ApiError with the server detail', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(
				async () =>
					new Response(JSON.stringify({ status: 404, title: 'Not Found', detail: "the file's contents are no longer held" }), {
						status: 404,
						headers: { 'Content-Type': 'application/problem+json' }
					})
			)
		);

		const failure = await fetchExecutionBinary('exec_1', 'bin_1').catch((error: unknown) => error);

		expect(failure).toBeInstanceOf(ApiError);
		expect((failure as ApiError).status).toBe(404);
		expect((failure as ApiError).message).toBe("the file's contents are no longer held");
	});
});

describe('previewText', () => {
	it('shows plain text as it is', async () => {
		expect(await previewText(new Blob(['a,b\n1,2\n']), 'text')).toEqual({ text: 'a,b\n1,2\n', truncated: false });
	});

	it('indents JSON that parses', async () => {
		expect(await previewText(new Blob(['{"a":[1,2]}']), 'json')).toEqual({ text: '{\n  "a": [\n    1,\n    2\n  ]\n}', truncated: false });
	});

	it('shows JSON that does not parse as it came', async () => {
		expect(await previewText(new Blob(['{"a":']), 'json')).toEqual({ text: '{"a":', truncated: false });
	});

	it('keeps a file at exactly the limit whole', async () => {
		const shown = await previewText(new Blob(['x'.repeat(PREVIEW_TEXT_LIMIT)]), 'text');
		expect(shown.truncated).toBe(false);
		expect(shown.text).toHaveLength(PREVIEW_TEXT_LIMIT);
	});

	it('cuts a bigger file at the limit and says so', async () => {
		const shown = await previewText(new Blob(['y'.repeat(PREVIEW_TEXT_LIMIT + 10)]), 'text');
		expect(shown.truncated).toBe(true);
		expect(shown.text).toHaveLength(PREVIEW_TEXT_LIMIT);
	});

	it('does not reformat JSON it had to cut', async () => {
		const body = `[${'1,'.repeat(PREVIEW_TEXT_LIMIT)}1]`;
		const shown = await previewText(new Blob([body]), 'json');
		expect(shown.truncated).toBe(true);
		expect(shown.text).toBe(body.slice(0, PREVIEW_TEXT_LIMIT));
	});
});

describe('charset', () => {
	it('reads the charset the server named', () => {
		expect(charsetOf('text/plain;charset=ISO-8859-1')).toBe('iso-8859-1');
		expect(charsetOf('text/plain; charset="windows-1252"')).toBe('windows-1252');
		expect(charsetOf('text/plain')).toBeUndefined();
		expect(charsetOf(undefined)).toBeUndefined();
	});

	it('decodes a Latin-1 file in Latin-1, not as broken UTF-8', async () => {
		// "café" in ISO-8859-1: é is the single byte 0xE9.
		const blob = new Blob([new Uint8Array([0x63, 0x61, 0x66, 0xe9])], { type: 'text/plain;charset=iso-8859-1' });
		expect((await previewText(blob, 'text')).text).toBe('café');
	});

	it('decodes UTF-16 the server named', async () => {
		const blob = new Blob([new Uint8Array([0x68, 0x00, 0x69, 0x00])], { type: 'text/plain;charset=utf-16le' });
		expect((await previewText(blob, 'text')).text).toBe('hi');
	});

	it('falls back to UTF-8 for a charset the browser does not know', async () => {
		const blob = new Blob(['caf\u00e9'], { type: 'text/plain;charset=x-made-up' });
		expect((await previewText(blob, 'text')).text).toBe('café');
	});
});

describe('loadPreview', () => {
	it('goes by the type the server answered, not the one the item declared', async () => {
		const objectURL = vi.fn(() => 'blob:x');
		// Declared image/png on the item, but the server refused to serve it inline.
		const preview = await loadPreview(new Blob([new Uint8Array([0x89, 0x50])], { type: 'application/octet-stream' }), objectURL);
		expect(preview).toEqual({ state: 'none' });
		expect(objectURL).not.toHaveBeenCalled();
	});

	it('shows nothing for HTML even if it reached the browser', async () => {
		const objectURL = vi.fn(() => 'blob:x');
		expect(await loadPreview(new Blob(['<script></script>'], { type: 'text/html' }), objectURL)).toEqual({ state: 'none' });
		expect(objectURL).not.toHaveBeenCalled();
	});

	it('gives an image and a PDF an object URL', async () => {
		const image = new Blob(['x'], { type: 'image/png' });
		const objectURL = vi.fn(() => 'blob:image');
		expect(await loadPreview(image, objectURL)).toEqual({ state: 'media', kind: 'image', url: 'blob:image' });
		expect(objectURL).toHaveBeenCalledWith(image);
		expect(await loadPreview(new Blob(['%PDF'], { type: 'application/pdf' }), () => 'blob:pdf')).toEqual({ state: 'media', kind: 'pdf', url: 'blob:pdf' });
	});

	it('reads text and JSON as text, with no object URL', async () => {
		const objectURL = vi.fn(() => 'blob:x');
		expect(await loadPreview(new Blob(['a'], { type: 'text/plain;charset=utf-8' }), objectURL)).toEqual({ state: 'text', text: 'a', truncated: false });
		expect(await loadPreview(new Blob(['[1]'], { type: 'application/json' }), objectURL)).toEqual({ state: 'text', text: '[\n  1\n]', truncated: false });
		expect(objectURL).not.toHaveBeenCalled();
	});
});

describe('downloadName', () => {
	it('keeps the file its own name', () => {
		expect(downloadName('report.pdf', 'data')).toBe('report.pdf');
	});

	it('drops any folder part, either slash', () => {
		expect(downloadName('../../etc/passwd', 'data')).toBe('passwd');
		expect(downloadName('C:\\Users\\a\\photo.png', 'data')).toBe('photo.png');
	});

	it('falls back to the property, then to a plain name', () => {
		expect(downloadName(undefined, 'attachment')).toBe('attachment');
		expect(downloadName('', 'attachment')).toBe('attachment');
		expect(downloadName('..', 'attachment')).toBe('attachment');
		expect(downloadName('dir/', 'attachment')).toBe('attachment');
		expect(downloadName(null, '  ')).toBe('file');
	});
});

describe('saveBlob', () => {
	function fakeDocument() {
		const anchor = { href: '', download: '', rel: '', style: { display: '' }, click: vi.fn(), remove: vi.fn() };
		const append = vi.fn();
		const doc = { createElement: vi.fn(() => anchor), body: { append } } as unknown as Document;
		return { doc, anchor, append };
	}

	it('offers the bytes through a download link and never navigates', () => {
		vi.useFakeTimers();
		const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:kilasflow/1');
		const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
		const { doc, anchor, append } = fakeDocument();
		const blob = new Blob(['<script>alert(1)</script>'], { type: 'application/octet-stream' });

		saveBlob(blob, 'page.html', doc);

		expect(create).toHaveBeenCalledWith(blob);
		expect(append).toHaveBeenCalledWith(anchor);
		expect(anchor.href).toBe('blob:kilasflow/1');
		expect(anchor.download).toBe('page.html');
		expect(anchor.click).toHaveBeenCalledOnce();
		expect(anchor.remove).toHaveBeenCalledOnce();
		expect(revoke).not.toHaveBeenCalled();
		vi.advanceTimersByTime(SAVE_URL_LIFETIME_MS - 1);
		expect(revoke).not.toHaveBeenCalled();
		vi.advanceTimersByTime(1);
		expect(revoke).toHaveBeenCalledWith('blob:kilasflow/1');
		vi.useRealTimers();
	});

	it('still releases the URL when the click throws', () => {
		vi.useFakeTimers();
		vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:kilasflow/2');
		const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
		const { doc, anchor } = fakeDocument();
		anchor.click.mockImplementation(() => {
			throw new Error('blocked');
		});

		expect(() => saveBlob(new Blob(['x']), 'x.txt', doc)).toThrow('blocked');
		vi.runAllTimers();
		expect(revoke).toHaveBeenCalledWith('blob:kilasflow/2');
		vi.useRealTimers();
	});
});

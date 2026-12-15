import { apiDownload } from '#lib/api/http.js';

/**
 * Viewing and saving a file a node produced during a run (FEAT-eqzpzq).
 *
 * The bytes come from `GET /executions/{id}/binary/{binaryId}`, which checks
 * the caller may read the execution and then decides, from the stored media
 * type, whether the file may show inline. This module mirrors that list so
 * the editor only offers "View" where the server will answer with a type the
 * editor can draw, and it reads the type the server actually answered with
 * before drawing anything: a stored HTML or SVG file comes back as
 * `application/octet-stream` and is only ever saved, never opened.
 */

export type PreviewKind = 'image' | 'pdf' | 'text' | 'json';

/** How long a save link's object URL lives after the click. */
export const SAVE_URL_LIFETIME_MS = 10_000;

/** The largest text a preview draws. A bigger file shows its start, marked as cut. */
export const PREVIEW_TEXT_LIMIT = 256_000;

const IMAGE_TYPES = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/avif']);
const TEXT_TYPES = new Set(['text/plain', 'text/csv', 'text/markdown']);

/** The media type without parameters, lower-cased: `Text/Plain; charset=x` → `text/plain`. */
export function mediaTypeEssence(mediaType: string | null | undefined): string {
	return (mediaType ?? '').split(';', 1)[0]!.trim().toLowerCase();
}

/** How a file of this type is previewed, or null when it can only be saved. */
export function previewKind(mediaType: string | null | undefined): PreviewKind | null {
	const essence = mediaTypeEssence(mediaType);
	if (IMAGE_TYPES.has(essence)) return 'image';
	if (essence === 'application/pdf') return 'pdf';
	if (essence === 'application/json') return 'json';
	if (TEXT_TYPES.has(essence)) return 'text';
	return null;
}

/** The same-origin API path for one of an execution's files. */
/**
 * The execution whose store holds the files a node run lists, or null when no
 * run stored them. A pinned node replays references its pin recorded from some
 * other run, so its files are only listed, never fetched from this execution.
 */
export function filesHeldBy(executionId: string | null | undefined, runStatus: string | null | undefined): string | null {
	if (!executionId || runStatus === 'pinned') return null;
	return executionId;
}

export function executionBinaryPath(executionId: string, binaryId: string, download = false): string {
	const path = `/api/v1/executions/${encodeURIComponent(executionId)}/binary/${encodeURIComponent(binaryId)}`;
	return download ? `${path}?download=true` : path;
}

/** Fetches a file's bytes with the session's own credentials (and the embed token, when embedded). */
export async function fetchExecutionBinary(executionId: string, binaryId: string, download = false, signal?: AbortSignal): Promise<Blob> {
	const { data } = await apiDownload(executionBinaryPath(executionId, binaryId, download), { Accept: '*/*' }, signal);
	return data;
}

/** The `charset` parameter of a media type, lower-cased, or undefined. */
export function charsetOf(mediaType: string | null | undefined): string | undefined {
	const match = /;\s*charset\s*=\s*"?([^";\s]+)"?/i.exec(mediaType ?? '');
	return match?.[1]?.toLowerCase();
}

/** Decodes bytes in the charset the server named, or as UTF-8 when it named none the browser knows. */
function decode(bytes: ArrayBuffer, charset: string | undefined): string {
	if (charset) {
		try {
			return new TextDecoder(charset).decode(bytes);
		} catch {
			// An unknown label: the server only sends ones it allows, so this
			// is a browser that lacks one. UTF-8 is the honest fallback.
		}
	}
	return new TextDecoder().decode(bytes);
}

export interface PreviewText {
	text: string;
	/** The file was longer than {@link PREVIEW_TEXT_LIMIT} and only its start is shown. */
	truncated: boolean;
}

/**
 * The text a preview shows for a text or JSON file.
 *
 * JSON that parses is re-indented so it reads like the rest of the run data;
 * JSON that does not, or that was cut at the limit, is shown as it came.
 */
export async function previewText(blob: Blob, kind: 'text' | 'json'): Promise<PreviewText> {
	const truncated = blob.size > PREVIEW_TEXT_LIMIT;
	const bytes = await (truncated ? blob.slice(0, PREVIEW_TEXT_LIMIT) : blob).arrayBuffer();
	const text = decode(bytes, charsetOf(blob.type));
	if (kind === 'json' && !truncated) {
		try {
			return { text: JSON.stringify(JSON.parse(text), null, 2), truncated };
		} catch {
			// Not JSON after all: show the text the file holds.
		}
	}
	return { text, truncated };
}

/** What the preview dialog shows for a file the server answered. */
export type Preview =
	| { state: 'loading' }
	| { state: 'failed'; detail: string }
	| { state: 'none' }
	| { state: 'media'; kind: 'image' | 'pdf'; url: string }
	| { state: 'text'; text: string; truncated: boolean };

/**
 * The preview for bytes the server answered, decided by the type it answered
 * with rather than the one the item declared: a file stored as `image/png`
 * that the server sent as `application/octet-stream` shows nothing. An image
 * or PDF gets an object URL from `objectURL`, which the caller revokes.
 */
export async function loadPreview(blob: Blob, objectURL: (blob: Blob) => string = (value) => URL.createObjectURL(value)): Promise<Preview> {
	const kind = previewKind(blob.type);
	if (kind === 'image' || kind === 'pdf') return { state: 'media', kind, url: objectURL(blob) };
	if (kind === 'text' || kind === 'json') return { state: 'text', ...(await previewText(blob, kind)) };
	return { state: 'none' };
}

/** The name a saved file gets: its own, else the property it sits under, else a fallback. */
export function downloadName(fileName: string | null | undefined, property: string): string {
	const own = (fileName ?? '').split(/[/\\]/).at(-1)?.trim() ?? '';
	if (own && own !== '.' && own !== '..') return own;
	return property.trim() || 'file';
}

/**
 * Hands a Blob to the browser's save flow under `name`.
 *
 * The object URL is never navigated to, only offered through an anchor's
 * `download` attribute, so a file of any type is saved and none is opened.
 */
export function saveBlob(blob: Blob, name: string, doc: Document = document): void {
	const url = URL.createObjectURL(blob);
	try {
		const anchor = doc.createElement('a');
		anchor.href = url;
		anchor.download = name;
		anchor.rel = 'noopener';
		anchor.style.display = 'none';
		doc.body.append(anchor);
		anchor.click();
		anchor.remove();
	} finally {
		// The click starts the save, but some browsers read the URL a little
		// later; a few seconds is safe everywhere and frees the bytes soon.
		setTimeout(() => URL.revokeObjectURL(url), SAVE_URL_LIFETIME_MS);
	}
}

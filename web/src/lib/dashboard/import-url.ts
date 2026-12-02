/**
 * Import from a URL (FEAT-p01rcw): reads the export in the browser and hands
 * its text to the same import request a chosen file or a paste goes through.
 *
 * The server has no fetch-a-URL operation, and this does not add one: a server
 * that fetches an address a user typed needs the egress policy applied to it,
 * while the browser already limits the request to what the page may read. The
 * cost is that the address must allow cross-origin reads (raw GitHub and gist
 * links do); one that does not fails as `unreachable`, and the dialog tells
 * the user to download the file and choose it.
 */
export type ImportUrlProblem = 'invalid' | 'unreachable' | 'status';

export class ImportUrlError extends Error {
	constructor(
		readonly problem: ImportUrlProblem,
		/** The HTTP status, for `status`. */
		readonly status?: number
	) {
		super(problem);
		this.name = 'ImportUrlError';
	}
}

/** The typed address as a URL, or null unless it is an absolute http(s) address. */
export function parseImportUrl(text: string): URL | null {
	let url: URL;
	try {
		url = new URL(text.trim());
	} catch {
		return null;
	}
	return url.protocol === 'http:' || url.protocol === 'https:' ? url : null;
}

/**
 * The body the address serves, as text. No credentials are sent: the address
 * is somebody else's site, and the dashboard's session is not its business.
 */
export async function fetchImportText(text: string, fetcher: typeof fetch = fetch): Promise<string> {
	const url = parseImportUrl(text);
	if (!url) throw new ImportUrlError('invalid');

	let response: Response;
	try {
		response = await fetcher(url, { credentials: 'omit', headers: { Accept: 'application/json' } });
	} catch {
		// A network failure and a refused cross-origin read reject the same way,
		// and the browser does not say which one it was.
		throw new ImportUrlError('unreachable');
	}
	if (!response.ok) throw new ImportUrlError('status', response.status);
	return response.text();
}

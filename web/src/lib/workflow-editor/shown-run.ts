import type { GetExecutionParams } from '#lib/api/generated/models/index.js';
import { apiDownload } from '#lib/api/http.js';

import { saveBlob } from './binary-file.js';

/**
 * How a run is read to be shown. A run can hold more data than a browser tab
 * can take, so the server leaves out the largest steps' data past this much,
 * and `omitted` says how large it was.
 */
export const SHOWN_RUN: GetExecutionParams = { maxDataBytes: 20_000_000 };

/** Saves the whole run as the server holds it, as JSON. */
export async function downloadRun(executionId: string, save: typeof saveBlob = saveBlob): Promise<void> {
	const { data } = await apiDownload(`/api/v1/executions/${encodeURIComponent(executionId)}`, { Accept: 'application/json' });
	save(data, `${executionId}.json`);
}

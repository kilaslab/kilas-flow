import { apiDownload } from '#lib/api/http.js';
import { clearDatastoreFile, uploadDatastoreFile } from '#lib/api/generated/datastore-rows/datastore-rows.js';
import { fileCell, type FileCell } from './columns.js';
import { filenameFromDisposition, saveBlob } from './transfer.js';

/**
 * File cells of one data table: the dashboard's download, upload and clear.
 *
 * The download goes through `apiDownload` rather than the generated client,
 * because `apiFetch` reads every answer as JSON and a file is bytes. The
 * server always answers it as an attachment with nosniff, so the browser
 * saves it and never renders it in the dashboard's origin.
 */

/** The cell's download path. Every part is encoded, though ids and column names never need it today. */
export function fileCellURL(id: string, rowID: string | number, column: string): string {
	return `/api/v1/datastores/${encodeURIComponent(id)}/rows/${encodeURIComponent(String(rowID))}/files/${encodeURIComponent(column)}`;
}

/** Downloads a cell's file and saves it, under the server's name or else the cell's. */
export async function downloadFileCell(id: string, rowID: string | number, column: string, meta: FileCell): Promise<{ filename: string }> {
	const result = await apiDownload(fileCellURL(id, rowID, column), { Accept: '*/*' });
	const filename = filenameFromDisposition(result.headers.get('content-disposition')) ?? (meta.name || 'file');
	saveBlob(result.data, filename);
	return { filename };
}

/**
 * Uploads a file into a cell, replacing any file it held, and answers the
 * cell's new metadata (the server answers the whole row). The browser's type for the file goes as the claim;
 * the server decides from the bytes and takes the claim only where the
 * bytes cannot tell (a CSV, a .docx).
 */
export async function uploadFileCell(id: string, rowID: string | number, column: string, file: File): Promise<FileCell | null> {
	const response = await uploadDatastoreFile(id, Number(rowID), column, file, file.name ? { name: file.name } : undefined, {
		headers: { 'Content-Type': file.type || 'application/octet-stream' }
	});
	// apiFetch throws on every refusal, so what comes back is the 200's row.
	return fileCell((response.data as Record<string, unknown>)[column]);
}

/** Empties a cell and deletes its file; an empty cell stays empty. */
export async function clearFileCell(id: string, rowID: string | number, column: string): Promise<void> {
	await clearDatastoreFile(id, Number(rowID), column);
}

/** What a grid offers on one file cell. */
export interface FileCellActions {
	/** Save the file: wherever the rows can be read, since the server lets every reader download. */
	download: boolean;
	/** Pick a file and put it in the cell, replacing any it holds. */
	upload: boolean;
	/** Empty the cell and delete its file. */
	clear: boolean;
}

/**
 * The file-cell actions a grid shows. Reading a file is part of reading the
 * row, so a read-only grid (an embed session without datastore:write) still
 * downloads; upload and clear are row writes and follow the grid's row-write
 * gate, as the server's embed confinement does. What is hidden is a matter of
 * what is worth showing: the server is what refuses.
 */
export function fileCellActions(canWriteRows: boolean, holdsFile: boolean, empty: boolean): FileCellActions {
	return { download: holdsFile, upload: canWriteRows, clear: canWriteRows && !empty };
}

/**
 * The two calls the executions list and the execution page both make on a
 * finished run: retry it, and delete it. They live here so the two pages agree
 * on what counts as success, and so a bulk delete has one definition of "these
 * went and these did not".
 */
import { deleteExecution, retryExecution } from '#lib/api/generated/executions/executions.js';
import type { ExecutionResource } from '#lib/api/generated/models/index.js';
import { deleteEach, type BulkDeleteResult } from '#lib/dashboard/bulk-delete.js';
import * as m from '#lib/paraglide/messages.js';
import { hasStatus } from '#lib/workflow-editor/save-feedback.js';

/**
 * Queues a retry and returns the new execution.
 *
 * The body is sent only when the caller asks for the current revision: no body
 * is the call that has always meant "the revision the run used".
 */
export async function retryRun(id: string, useCurrentRevision: boolean): Promise<ExecutionResource> {
	const response = await retryExecution(id, useCurrentRevision ? { useCurrentRevision: true } : undefined);
	if (response.status !== 201) throw new Error(m.executions_unexpected_retry());
	return response.data;
}

/**
 * Deletes one finished execution.
 *
 * A run that is already gone (deleted in another tab, or cleaned up by
 * retention between the click and the request) is what the user asked for, so
 * a 404 resolves like a 204 does.
 */
export async function deleteRun(id: string): Promise<void> {
	try {
		const response = await deleteExecution(id);
		if (response.status !== 204) throw new Error(m.executions_unexpected_delete());
	} catch (error) {
		if (hasStatus(error, 404)) return;
		throw error;
	}
}

/** Deletes several executions and reports what went; see `deleteEach`. */
export function deleteRuns(ids: readonly string[]): Promise<BulkDeleteResult> {
	return deleteEach(ids, deleteRun);
}

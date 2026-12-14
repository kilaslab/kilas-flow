/**
 * The two calls the executions list and the execution page both make on a
 * finished run: retry it, and delete it. They live here so the two pages agree
 * on what counts as success, and so a bulk delete has one definition of "these
 * went and these did not".
 */
import { deleteExecution, retryExecution } from '#lib/api/generated/executions/executions.js';
import type { ExecutionResource } from '#lib/api/generated/models/index.js';
import { message } from '#lib/api/http.js';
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

export interface BulkDeleteResult {
	/** The ids that are gone. */
	deleted: string[];
	/** How many could not be deleted. */
	failed: number;
	/** Why the first of those failed, in the words the API used. */
	firstFailure: string | null;
}

/**
 * Deletes several executions one request at a time and reports what went.
 *
 * One at a time on purpose: the API deletes one execution per request, each in
 * its own transaction, and a page of deletes fired at once would be a burst the
 * single SQLite writer queues anyway. A failure does not stop the rest — the
 * runs that can go still go, and the caller says how many did not.
 */
export async function deleteRuns(ids: readonly string[]): Promise<BulkDeleteResult> {
	const result: BulkDeleteResult = { deleted: [], failed: 0, firstFailure: null };
	for (const id of ids) {
		try {
			await deleteRun(id);
			result.deleted.push(id);
		} catch (error) {
			result.failed += 1;
			result.firstFailure ??= message(error);
		}
	}
	return result;
}

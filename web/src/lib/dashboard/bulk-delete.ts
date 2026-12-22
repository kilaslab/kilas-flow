import { message } from '#lib/api/http.js';
import { hasStatus } from '#lib/workflow-editor/save-feedback.js';

export interface BulkDeleteResult {
	/** The ids that are gone. */
	deleted: string[];
	/** How many could not be deleted. */
	failed: number;
	/** Why the first of those failed, in the words the API used. */
	firstFailure: string | null;
}

/**
 * Deletes several rows one request at a time and reports what went.
 *
 * One at a time on purpose: the API deletes one row per request, each in its
 * own transaction, and a page of deletes fired at once would be a burst the
 * single SQLite writer queues anyway. A failure does not stop the rest: what
 * can go still goes, and the caller says how many did not. A row that is
 * already gone (deleted in another tab) is what the user asked for, so a 404
 * counts as deleted. A 401 does stop it: the session has ended, so no later
 * request can succeed, and each would start the move to the sign-in page anew.
 */
export async function deleteEach(ids: readonly string[], deleteOne: (id: string) => Promise<unknown>): Promise<BulkDeleteResult> {
	const result: BulkDeleteResult = { deleted: [], failed: 0, firstFailure: null };
	for (const id of ids) {
		try {
			await deleteOne(id);
			result.deleted.push(id);
		} catch (error) {
			if (hasStatus(error, 404)) {
				result.deleted.push(id);
				continue;
			}
			result.failed += 1;
			result.firstFailure ??= message(error);
			if (hasStatus(error, 401)) {
				result.failed = ids.length - result.deleted.length;
				break;
			}
		}
	}
	return result;
}

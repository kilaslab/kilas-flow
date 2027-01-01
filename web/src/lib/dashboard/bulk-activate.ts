import { hasStatus } from '#lib/workflow-editor/save-feedback.js';

/**
 * Changes several workflows one at a time, whatever their order.
 *
 * A workflow that calls another can only be activated after it, and a selection
 * says nothing of that. So one that the server refuses is asked for again once the
 * others had their turn, for as long as that gets any further. Then the first
 * refusal is the error. Anything but a refusal stops it at once.
 */
export async function inAnyOrder(ids: readonly string[], change: (id: string) => Promise<unknown>): Promise<void> {
	let open = [...ids];
	while (open.length > 0) {
		const refused: string[] = [];
		let first: unknown;
		for (const id of open) {
			try {
				await change(id);
			} catch (error) {
				if (!hasStatus(error, 422)) throw error;
				first ??= error;
				refused.push(id);
			}
		}
		if (refused.length === open.length) throw first;
		open = refused;
	}
}

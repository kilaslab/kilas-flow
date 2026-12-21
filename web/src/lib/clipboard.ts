import { toast } from 'svelte-sonner';

import * as m from '#lib/paraglide/messages.js';

/**
 * Copies `text` and says so in the one toast system (FEAT-3ykb4v AC2), so
 * every copy button confirms the same way instead of each growing an inline
 * "Copied" line of its own. A page served over plain HTTP has no clipboard
 * API, and a browser may refuse the write; both say so too, since a silent
 * failure leaves the old clipboard to be pasted.
 *
 * Returns whether the text reached the clipboard, for a caller that also
 * changes its own button.
 */
export async function copyToClipboard(text: string, confirmation: string = m.common_copied()): Promise<boolean> {
	try {
		if (!navigator.clipboard) throw new Error('no clipboard');
		await navigator.clipboard.writeText(text);
		toast.success(confirmation);
		return true;
	} catch {
		toast.error(m.common_copy_failed());
		return false;
	}
}

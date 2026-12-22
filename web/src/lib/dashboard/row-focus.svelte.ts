import { tick } from 'svelte';

/**
 * Where focus goes once a row has been deleted or revoked from its menu.
 *
 * A confirm dialog gives focus back to what opened it: the row's "⋯" button.
 * Once the row is gone, or has no menu any more, that button is gone too and
 * focus falls to <body>, so the next Tab starts from the top of the page. It
 * goes to the next row's menu button instead, else to the previous row's,
 * else to the heading of the section the list is in.
 *
 * A page binds `list` to the element whose children are the rows, and passes
 * `onCloseAutoFocus` to its confirm dialog.
 */
export class RowFocus {
	list = $state.raw<HTMLElement | null>(null);
	#onClose: (() => void) | null = null;

	/**
	 * Call while the row is still drawn, with its position among the children
	 * of `list` (below 0 when it is not drawn: any other row will do). Call
	 * what comes back once the row is gone, just before the dialog is closed,
	 * saying whether it is still open: the user may have closed it, or there
	 * may be none.
	 */
	leaving(index: number): (dialogOpen: boolean) => void {
		const rows = [...(this.list?.children ?? [])];
		const others = index < 0 ? rows : [...rows.slice(index + 1), ...rows.slice(0, index).reverse()];
		const heading = this.list?.closest('section')?.querySelector<HTMLElement>('h1, h2') ?? null;
		const focus = () => {
			for (const row of others) {
				// The menu button, never an inline action: a held Enter must open
				// a menu here, not stop the next run.
				const button = row.isConnected ? row.querySelector<HTMLElement>('[data-slot="row-actions"] button[aria-haspopup="menu"]:not(:disabled)') : null;
				if (!button) continue;
				button.focus();
				return;
			}
			if (!heading) return;
			heading.tabIndex = -1;
			heading.focus();
		};
		return (dialogOpen) => {
			if (dialogOpen) {
				this.#onClose = focus;
				return;
			}
			void tick().then(() => {
				// Focus the user has moved meanwhile is theirs.
				const active = globalThis.document.activeElement;
				if (!active || active === globalThis.document.body) focus();
			});
		};
	}

	/** For the confirm dialog's `onCloseAutoFocus`: a cancelled one keeps its own focus return. */
	onCloseAutoFocus = (event: Event): void => {
		const focus = this.#onClose;
		this.#onClose = null;
		if (!focus) return;
		event.preventDefault();
		focus();
	};
}

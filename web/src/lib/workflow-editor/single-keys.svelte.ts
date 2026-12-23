/**
 * Whether the editor listens to keys pressed on their own (N, D, 1, ?).
 *
 * On unless the reader turned them off, once per browser. Someone who speaks
 * to their computer sends whole words as key presses, and "add" disabled a
 * node twice on its way; WCAG 2.1.4 asks for a way to switch such keys off.
 * Keys with Ctrl or ⌘, Tab, Enter and the arrows are not in this.
 */
const STORAGE_KEY = 'kilasflow.single-keys';

function stored(): boolean {
	if (typeof window === 'undefined') return true;
	try {
		return localStorage.getItem(STORAGE_KEY) !== 'off';
	} catch {
		return true;
	}
}

let on = $state(stored());

export const singleKeys = {
	get on(): boolean {
		return on;
	},
	set(next: boolean): void {
		on = next;
		try {
			localStorage.setItem(STORAGE_KEY, next ? 'on' : 'off');
		} catch {
			// Blocked storage: the choice lasts as long as the page.
		}
	}
};

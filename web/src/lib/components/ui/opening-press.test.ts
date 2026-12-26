import { describe, expect, it, vi } from 'vitest';

import { openingPress } from './opening-press';

describe('openingPress', () => {
	it('leaves a dialog open for the second click of the double click that opened it', () => {
		let clock = 1000;
		const own = vi.fn();
		const press = openingPress(() => clock);
		press.opened();

		clock += 150;
		const second = new Event('pointerdown', { cancelable: true });
		press.outside(own)(second);
		expect(second.defaultPrevented).toBe(true);
		expect(own).not.toHaveBeenCalled();

		const mouse = new Event('mousedown', { cancelable: true });
		press.backdrop(mouse);
		expect(mouse.defaultPrevented).toBe(true);

		clock += 400;
		const later = new Event('pointerdown', { cancelable: true });
		press.outside(own)(later);
		expect(later.defaultPrevented).toBe(false);
		expect(own).toHaveBeenCalledWith(later);
		// The field inside is left as anywhere else, and stores what was typed.
		const leaving = new Event('mousedown', { cancelable: true });
		press.backdrop(leaving);
		expect(leaving.defaultPrevented).toBe(false);
	});
});

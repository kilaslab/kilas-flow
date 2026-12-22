import { describe, expect, it } from 'vitest';

import { viewportRevealing } from './canvas-chrome';
import { createRevealGate } from './reveal-gate';

function gate() {
	const revealed: string[] = [];
	return { revealed, gate: createRevealGate((id) => revealed.push(id)) };
}

describe('the reveal gate', () => {
	it('pans at once when no menu is open', () => {
		const { revealed, gate: reveal } = gate();
		reveal.request('a');
		expect(revealed).toEqual(['a']);
	});

	it('never pans under an open menu, and pays the last node owed once when it closes', () => {
		const { revealed, gate: reveal } = gate();
		reveal.hold();
		reveal.request('a');
		reveal.request('b');
		expect(revealed).toEqual([]);
		reveal.release({ pay: true });
		expect(revealed).toEqual(['b']);
		reveal.release({ pay: true });
		expect(revealed).toEqual(['b']);
	});

	it('still owes the pan when a second right click on the same node replaces the menu', () => {
		const { revealed, gate: reveal } = gate();
		reveal.hold();
		reveal.request('a');
		// The press closes the first menu; the node stays selected, so the
		// second one opens without asking again.
		reveal.release({ pay: false });
		reveal.hold();
		expect(revealed).toEqual([]);
		reveal.release({ pay: true });
		expect(revealed).toEqual(['a']);
	});

	it('drops the pan when the user has moved on, and does not hold the next one', () => {
		const { revealed, gate: reveal } = gate();
		reveal.hold();
		reveal.request('a');
		reveal.release({ pay: false });
		expect(revealed).toEqual([]);
		reveal.request('b');
		expect(revealed).toEqual(['b']);
	});

	it('owes nothing for a menu opened on a node that was already selected', () => {
		const { revealed, gate: reveal } = gate();
		reveal.hold();
		reveal.release({ pay: true });
		expect(revealed).toEqual([]);
	});
});

// The geometry behind the bug, for node-states.spec.ts's document on the
// 1280 px window Playwright opens. The editor's sidebar is 48 px there, so the
// canvas is 1232 px wide. Three 68 px tiles at x = 0, 240 and 480 are fitted
// at zoom 1 and centred, which puts the last one at 822..890.
describe('the last of three fitted nodes on a 1280 px window', () => {
	const canvas = 1280 - 48;
	const viewport = { x: canvas / 2 - (480 + 68) / 2, y: 0, zoom: 1 };
	const last = { x: 480, y: 200, width: 68, height: 68 };
	const beside = (rail: number) => viewportRevealing(last, viewport, { width: canvas - rail, height: 600 });

	it('clears a 320 px rail by 6 px, so opening the inspector does not pan', () => {
		expect(beside(320)).toBeNull();
	});

	it('is cut by the 360 px default, so selecting it pans the canvas', () => {
		expect(beside(360)).not.toBeNull();
	});
});

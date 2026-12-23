import { describe, expect, it } from 'vitest';

import { boxOf, createTidyViews } from './tidy-view';

const before = { x: 80, y: 70, zoom: 0.8 };
const after = { x: -1630, y: 380, zoom: 0.1 };

describe('the view of a Tidy up', () => {
	const from = {};
	const laidOut = {};
	const edited = {};
	const views = createTidyViews();
	views.keep(laidOut, { from, before, after });

	it('goes back with undo and comes again with redo', () => {
		expect(views.between(laidOut, from, after)).toEqual(before);
		expect(views.between(from, laidOut, before)).toEqual(after);
	});

	it('stays where the person moved it', () => {
		expect(views.between(laidOut, from, { ...after, x: 0 })).toBeNull();
		expect(views.between(laidOut, from, { ...after, zoom: 0.2 })).toBeNull();
		expect(views.between(from, laidOut, { ...before, x: 200 })).toBeNull();
	});

	it('is still the same view when a notice above the canvas moved it down', () => {
		expect(views.between(laidOut, from, { ...after, y: after.y - 48 })).toEqual(before);
	});

	it('stays after a pan by hand that only went up or down', () => {
		const own = createTidyViews();
		own.keep(laidOut, { from, before, after });
		own.letGo();
		expect(own.between(laidOut, from, { ...after, y: after.y - 900 })).toBeNull();
		expect(own.between(from, laidOut, before)).toBeNull();
	});

	it('is left alone by the undo of anything else', () => {
		expect(views.between(edited, laidOut, after)).toBeNull();
		expect(views.between(laidOut, edited, after)).toBeNull();
	});
});

describe('boxOf', () => {
	it('is the box around every tile', () => {
		expect(boxOf([{ x: 10, y: 20, width: 68, height: 68 }, { x: -40, y: 100, width: 240, height: 80 }])).toEqual({ x: -40, y: 20, width: 240, height: 160 });
	});

	it('is nothing for an empty canvas', () => {
		expect(boxOf([])).toBeNull();
	});
});

import { describe, expect, it } from 'vitest';

import { placeList } from './list-place.js';

const WINDOW = { width: 1280, height: 600 };
const box = (top: number, left = 900, width = 300) => ({ top, bottom: top + 28, left, width });

describe('where a list of suggestions goes', () => {
	it('is under its box and as wide, where there is room', () => {
		expect(placeList(box(200), 400, WINDOW)).toEqual({ top: 232, bottom: null, left: 900, width: 300, maxHeight: 192 });
	});

	it('is over the box near the foot of the window', () => {
		expect(placeList(box(540), 400, WINDOW)).toEqual({ top: null, bottom: 64, left: 900, width: 300, maxHeight: 192 });
	});

	it('stays under it when it is short enough to fit there', () => {
		expect(placeList(box(520), 30, WINDOW).top).toBe(552);
	});

	it('takes the larger side of a low window and no more than that', () => {
		expect(placeList(box(60), 400, { width: 1280, height: 200 })).toMatchObject({ top: 92, maxHeight: 104 });
		expect(placeList(box(120), 400, { width: 1280, height: 200 })).toMatchObject({ bottom: 84, maxHeight: 112 });
	});

	it('keeps a list that is wider than its box inside the window', () => {
		expect(placeList(box(200, 1200, 60), 400, WINDOW)).toMatchObject({ left: 1052, width: 224 });
	});
});

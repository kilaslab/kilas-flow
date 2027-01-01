import { describe, expect, it } from 'vitest';

import { splitAbout } from './panel-about';

describe('a node’s description in its panel', () => {
	it('is whole while it is short', () => {
		expect(splitAbout('Routes items. To the true or false branch.')).toEqual({ lead: 'Routes items. To the true or false branch.', rest: '' });
	});

	it('opens on its first sentence when it is long', () => {
		const rest = 'Every write is one statement. '.repeat(10).trim();
		expect(splitAbout(`Stores rows in v1.2 tables. ${rest}`)).toEqual({ lead: 'Stores rows in v1.2 tables.', rest });
	});

	it('is whole when it has no second sentence', () => {
		const one = 'word '.repeat(80).trim();
		expect(splitAbout(one)).toEqual({ lead: one, rest: '' });
	});
});

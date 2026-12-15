import { describe, expect, it } from 'vitest';

import { PairedHover } from './paired-hover.svelte.js';

describe('PairedHover', () => {
	it('marks the hovered row on the other side only', () => {
		const hover = new PairedHover();
		hover.from('in')(['manual::0:1']);
		expect(hover.partnerOf('out')).toEqual(['manual::0:1']);
		expect(hover.partnerOf('in')).toBeNull();
	});

	it('follows the pointer from one side to the other', () => {
		const hover = new PairedHover();
		hover.from('in')(['manual::0:1']);
		hover.from('out')(['split::0:0', 'manual::0:1']);
		expect(hover.partnerOf('in')).toEqual(['split::0:0', 'manual::0:1']);
		expect(hover.partnerOf('out')).toBeNull();
	});

	it('marks nothing once the pointer leaves, lands on a row without lineage, or the run is cleared', () => {
		const hover = new PairedHover();
		hover.from('in')(['manual::0:1']);
		hover.from('in')(null);
		expect(hover.partnerOf('out')).toBeNull();

		hover.from('in')(['manual::0:1']);
		hover.from('in')([]);
		expect(hover.partnerOf('out')).toBeNull();

		hover.from('out')(['manual::0:1']);
		hover.clear();
		expect(hover.partnerOf('in')).toBeNull();
	});
});

import { describe, expect, it } from 'vitest';

import type { PropertyDefinition } from '#lib/api/generated/models/index.js';

import fixture from '../../../../internal/property/testdata/texts.json';
import { readText } from './texts';
import { propertyVisible, withDefaults } from './visibility';

describe('a text in an on/off or a number field', () => {
	for (const { kind, text, reads } of fixture.cases as { kind: string; text: string; reads?: boolean | number }[]) {
		it(`reads ${kind} ${JSON.stringify(text)}`, () => expect(readText(kind, text)).toBe(reads));
	}

	const field = (key: string, kind: PropertyDefinition['kind'], more: Partial<PropertyDefinition> = {}): PropertyDefinition => ({ key, label: key, kind, required: false, ...more });
	const properties = [field('sendBody', 'boolean', { default: false }), field('body', 'string', { visibleWhen: [{ key: 'sendBody', equals: true }] })];

	it('shows the fields behind a switch', () => {
		const shown = (sendBody: unknown) => propertyVisible(properties[1], withDefaults(properties, { sendBody }));
		expect([shown(true), shown('true'), shown('false'), shown('on'), shown(false)]).toEqual([true, true, false, false, false]);
	});
});

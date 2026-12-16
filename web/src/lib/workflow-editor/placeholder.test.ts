import { describe, expect, it } from 'vitest';

import type { Definition, Node } from '#lib/api/generated/models/index.js';

import { asSentence, placeholderNotes, suggestedReplacement } from './placeholder';

/**
 * What the editor reads from an import placeholder: the reason and the
 * replacement the importer stored beside the capsule, and the picker entry
 * for the suggested node when this editor offers it. The importer's table is
 * the only source; these pin that the editor reads it faithfully and offers
 * nothing it cannot add.
 */

const base = { category: 'Core', group: ['transform'], parameters: [], sharedSettings: [], source: 'builtin', inputs: [{ name: 'main', kind: 'main' }], outputs: [{ name: 'main', kind: 'main' }] } as unknown as Definition;
const HTTP_V3: Definition = { ...base, type: 'kilasflow.httpRequest', version: 3, displayName: 'HTTP Request' };
const HTTP_V4: Definition = { ...base, type: 'kilasflow.httpRequest', version: 4, displayName: 'HTTP Request' };
const STORE: Definition = {
	...base,
	type: 'kilasflow.vectorStoreQdrant',
	version: 1,
	displayName: 'Qdrant Vector Store',
	category: 'AI',
	parameters: [{ key: 'mode', label: 'Mode', kind: 'options', default: 'insert', options: [{ label: 'Insert', value: 'insert' }, { label: 'Retrieve as tool', value: 'retrieve-as-tool' }] }]
} as unknown as Definition;
const PLACEHOLDER: Definition = { ...base, type: 'kilasflow.unsupported', version: 1, displayName: 'Unsupported node', category: 'Imported' };
const DISABLED: Definition = { ...base, type: 'kilasflow.slack', version: 1, displayName: 'Slack', unavailable: 'not configured' };
const DEFINITIONS = [HTTP_V3, HTTP_V4, STORE, PLACEHOLDER, DISABLED];

function placeholder(parameters: Record<string, unknown>, type = 'kilasflow.unsupported'): Node {
	return { id: 'p', name: 'Notion', type, typeVersion: 1, position: { x: 0, y: 0 }, parameters: { originalType: 'n8n-nodes-base.notion', originalTypeVersion: 2.2, original: {}, ...parameters } };
}

describe('placeholderNotes', () => {
	it('reads the stored reason, replacement and suggested type', () => {
		const notes = placeholderNotes(
			placeholder({ reason: 'KilasFlow has no equivalent of the n8n node "n8n-nodes-base.notion".', replacement: "Call Notion's API with the HTTP Request node (kilasflow.httpRequest).", replacementType: 'kilasflow.httpRequest' })
		);
		expect(notes).toEqual({
			reason: 'KilasFlow has no equivalent of the n8n node "n8n-nodes-base.notion".',
			hint: "Call Notion's API with the HTTP Request node (kilasflow.httpRequest).",
			suggestedType: 'kilasflow.httpRequest',
			parameters: null
		});
	});

	it('reads the parameters the importer stored for the replacement, and only an object of them', () => {
		expect(placeholderNotes(placeholder({ replacementParameters: { mode: 'retrieve-as-tool' } })).parameters).toEqual({ mode: 'retrieve-as-tool' });
		for (const stored of [{}, [], 'retrieve', null]) {
			expect(placeholderNotes(placeholder({ replacementParameters: stored })).parameters).toBeNull();
		}
	});

	it('makes a refusal clause a sentence, and changes nothing else', () => {
		expect(placeholderNotes(placeholder({ reason: 'this Slack node is version 1, which KilasFlow does not read' })).reason).toBe('This Slack node is version 1, which KilasFlow does not read.');
		expect(asSentence('Already a sentence.')).toBe('Already a sentence.');
		expect(asSentence('Is it?')).toBe('Is it?');
		expect(asSentence('ends with an ellipsis…')).toBe('Ends with an ellipsis…');
		// Not a letter: nothing to capitalise.
		expect(asSentence('"quoted" first')).toBe('"quoted" first.');
	});

	it('ends a reason that ends on a quote or a bracket with one full stop', () => {
		// A quoted name or a bracketed type closes the text but not the sentence.
		expect(asSentence('this node uses the operation "upsert"')).toBe('This node uses the operation "upsert".');
		expect(asSentence('use the Set node (kilasflow.set)')).toBe('Use the Set node (kilasflow.set).');
		expect(asSentence("it is named 'x'")).toBe("It is named 'x'.");
		// A stop inside the closers already ends it: no second one.
		expect(asSentence('n8n says "this cannot run."')).toBe('N8n says "this cannot run."');
		expect(asSentence('the setting is gone (see the guide.)')).toBe('The setting is gone (see the guide.)');
		expect(asSentence('is it "done?"')).toBe('Is it "done?"');
		expect(asSentence('as written [sic.]')).toBe('As written [sic.]');
		// A stop before a closer that is not at the end does not count.
		expect(asSentence('"a." then more')).toBe('"a." then more.');
	});

	it('has nothing for a placeholder imported before the importer stored it', () => {
		expect(placeholderNotes(placeholder({}))).toEqual({ reason: null, hint: null, suggestedType: null, parameters: null });
	});

	it('treats a blank or non-text value as absent', () => {
		expect(placeholderNotes(placeholder({ reason: '   ', replacement: 42, replacementType: { type: 'kilasflow.httpRequest' } }))).toEqual({ reason: null, hint: null, suggestedType: null, parameters: null });
		expect(placeholderNotes(placeholder({ replacementType: '  kilasflow.httpRequest ' })).suggestedType).toBe('kilasflow.httpRequest');
	});

	it('reads nothing from a node that is not the placeholder, whatever its parameters say', () => {
		expect(placeholderNotes(placeholder({ reason: 'x', replacement: 'y', replacementType: 'kilasflow.httpRequest' }, 'kilasflow.set'))).toEqual({ reason: null, hint: null, suggestedType: null, parameters: null });
	});
});

describe('suggestedReplacement', () => {
	it('is the picker entry of the suggested type, at its latest version', () => {
		const entry = suggestedReplacement(placeholder({ replacementType: 'kilasflow.httpRequest' }), DEFINITIONS);
		expect(entry?.type).toBe('kilasflow.httpRequest');
		expect(entry?.version).toBe(4);
		expect(entry?.variant).toBeUndefined();
	});

	it('is the plain node for a type the picker also offers in modes', () => {
		const entry = suggestedReplacement(placeholder({ replacementType: 'kilasflow.vectorStoreQdrant' }), DEFINITIONS);
		expect(entry?.displayName).toBe('Qdrant Vector Store');
		expect(entry?.variant).toBeUndefined();
	});

	it('is null when there is no suggestion, or this editor cannot add the suggested node', () => {
		// An older placeholder, and one whose importer had nothing to suggest.
		expect(suggestedReplacement(placeholder({}), DEFINITIONS)).toBeNull();
		expect(suggestedReplacement(placeholder({ replacement: 'Some advice.' }), DEFINITIONS)).toBeNull();
		// A type this catalogue does not have (an embed's narrower list).
		expect(suggestedReplacement(placeholder({ replacementType: 'kilasflow.httpRequest' }), [STORE, PLACEHOLDER])).toBeNull();
		// Types the picker never offers.
		expect(suggestedReplacement(placeholder({ replacementType: 'kilasflow.slack' }), DEFINITIONS)).toBeNull();
		expect(suggestedReplacement(placeholder({ replacementType: 'kilasflow.unsupported' }), DEFINITIONS)).toBeNull();
	});
});

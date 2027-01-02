import { describe, expect, it } from 'vitest';

import type { Definition } from '#lib/api/generated/models/index.js';

import { catalogEntries, fallbackEntry, isPart, matchedAlias, searchCatalog, switchedOffTrial } from './catalog';

const base: Definition = {
	type: 'kilasflow.set',
	version: 1,
	displayName: 'Set',
	category: 'Core',
	group: ['transform'],
	source: 'builtin',
	inputs: [{ name: 'main', kind: 'main' }],
	outputs: [{ name: 'main', kind: 'main' }],
	parameters: [],
	sharedSettings: []
};

const catalog: Definition[] = [
	base,
	{ ...base, version: 2 },
	{ ...base, type: 'kilasflow.mysql', version: 1, displayName: 'MySQL', category: 'Database' },
	{ ...base, type: 'kilasflow.mysql', version: 2, displayName: 'MySQL', category: 'Database' },
	{ ...base, type: 'kilasflow.unsupported', version: 1, displayName: 'Unsupported node', category: 'Imported' },
	{ ...base, type: 'kilasflow.unsupported', version: 4, displayName: 'Unsupported node', category: 'Imported' },
	{ ...base, type: 'kilasflow.foreignCode', version: 1, displayName: 'Code (JavaScript or Python)', category: 'Core' },
	{ ...base, type: 'pack.telegramTrigger', version: 1, displayName: 'Telegram Trigger', category: 'Messaging', group: ['trigger'], inputs: [] },
	{ ...base, type: 'kilasflow.vectorStore', version: 1, displayName: 'Vector Store', unavailable: 'no vector driver' },
	{ ...base, type: 'kilasflow.chatModel', version: 1, displayName: 'Chat Model', category: 'AI', outputs: [{ name: 'model', kind: 'ai_languageModel' }] },
	{ ...base, type: 'kilasflow.agent', version: 1, displayName: 'AI Agent', category: 'AI', inputs: [{ name: 'model', kind: 'ai_languageModel' }] }
];

describe('catalogEntries', () => {
	it('offers one entry per node type, at the latest version', () => {
		// The regression this exists for: MySQL was listed twice, once per
		// registered version, with nothing to tell the two rows apart.
		const entries = catalogEntries(catalog);
		const mysql = entries.filter((definition) => definition.type === 'kilasflow.mysql');

		expect(mysql).toHaveLength(1);
		expect(mysql[0].version).toBe(2);
		expect(entries.filter((definition) => definition.type === 'kilasflow.set')[0].version).toBe(2);
	});

	it('never offers a node that cannot run here', () => {
		const entries = catalogEntries(catalog);
		const types = entries.map((definition) => definition.type);

		expect(types).not.toContain('kilasflow.unsupported');
		expect(types).not.toContain('kilasflow.foreignCode');
		expect(types).not.toContain('kilasflow.vectorStore');
		expect(types).toContain('kilasflow.set');
	});

	it('offers the JavaScript Code node, unless the deployment turned JavaScript off', () => {
		// The imported placeholder stays out of the picker; new JavaScript is
		// written in the node that runs it.
		const jsCode: Definition = { ...base, type: 'kilasflow.jsCode', displayName: 'Code (JavaScript)' };
		const placeholder: Definition = { ...base, type: 'kilasflow.foreignCode', displayName: 'Code (JavaScript or Python)' };

		expect(catalogEntries([jsCode, placeholder]).map((definition) => definition.type)).toEqual(['kilasflow.jsCode']);
		expect(
			catalogEntries([{ ...jsCode, unavailable: "this node's code is written in JavaScript, which this server does not run." }])
		).toEqual([]);
	});

	it('filters by behaviour and by the port a context needs', () => {
		expect(catalogEntries(catalog, { triggersOnly: true }).map((definition) => definition.type)).toEqual(['pack.telegramTrigger']);
		expect(catalogEntries(catalog, { providesKind: 'ai_languageModel' }).map((definition) => definition.type)).toEqual(['kilasflow.chatModel']);
		expect(catalogEntries(catalog, { acceptsKind: 'ai_languageModel' }).map((definition) => definition.type)).toEqual(['kilasflow.agent']);
		expect(
			catalogEntries(catalog, { acceptsMain: true })
				.map((definition) => definition.type)
				.includes('pack.telegramTrigger')
		).toBe(false);
	});

	// BUG-w1jp70: the "+" under an empty attachment slot asks for a node that
	// PROVIDES the slot's kind. The picker also says it is "connecting", which
	// asks for a main input, and a real sub-node has none: the list was empty.
	describe('for an attachment slot', () => {
		const subNodes: Definition[] = [
			// As the server declares them: no inputs at all, one attachment output.
			{ ...base, type: 'kilasflow.chatModel', displayName: 'Chat Model', category: 'AI', inputs: [], outputs: [{ name: 'model', kind: 'ai_languageModel' }] },
			{ ...base, type: 'kilasflow.memoryBuffer', displayName: 'Memory', category: 'AI', inputs: [], outputs: [{ name: 'memory', kind: 'ai_memory' }] },
			{ ...base, type: 'kilasflow.httpTool', displayName: 'HTTP Tool', category: 'AI', inputs: null, outputs: [{ name: 'tool', kind: 'ai_tool' }] },
			base
		];

		it('lists the nodes that provide the kind even though they take no main input', () => {
			const forModel = catalogEntries(subNodes, { acceptsMain: true, providesKind: 'ai_languageModel' });
			expect(forModel.map((definition) => definition.type)).toEqual(['kilasflow.chatModel']);

			const forTools = catalogEntries(subNodes, { acceptsMain: true, providesKind: 'ai_tool' });
			expect(forTools.map((definition) => definition.type)).toEqual(['kilasflow.httpTool']);
		});

		it('still keeps sub-nodes out of the list for the next step after a main output', () => {
			const next = catalogEntries(subNodes, { acceptsMain: true });
			expect(next.map((definition) => definition.type)).toEqual(['kilasflow.set']);
		});
	});
});

describe('catalogEntries order', () => {
	// FEAT-4bjfny: on an empty canvas the first, highlighted trigger was Error
	// Trigger, filed alone under a "Trigger" heading above "Triggers".
	it('lists the triggers most workflows start with first, then the rest by name', () => {
		const trigger = (type: string, displayName: string): Definition => ({ ...base, type, displayName, category: 'Triggers', group: ['trigger'], inputs: [] });
		const entries = catalogEntries(
			[trigger('kilasflow.webhook', 'Webhook'), trigger('kilasflow.errorTrigger', 'Error Trigger'), trigger('kilasflow.manual', 'Manual Trigger'), trigger('kilasflow.chatTrigger', 'Chat Trigger')],
			{ triggersOnly: true }
		);
		expect(entries.map((definition) => definition.displayName)).toEqual(['Manual Trigger', 'Webhook', 'Chat Trigger', 'Error Trigger']);
	});
});

describe('searchCatalog', () => {
	it('ranks a name match above a category match', () => {
		// The regression this exists for: searching "form" returned the whole
		// Transform category, because a category caption matched a node name.
		const entries = catalogEntries([
			{ ...base, type: 'kilasflow.form', displayName: 'Form Trigger', category: 'Triggers', group: ['trigger'] },
			{ ...base, type: 'kilasflow.aggregate', displayName: 'Aggregate', category: 'Transform' }
		]);

		// "form" is the middle of "Transform", not a word in it, so the Transform
		// node is no longer listed at all (FEAT-4bjfny); a search for the
		// category by name still finds it.
		expect(searchCatalog(entries, 'form').map((definition) => definition.type)).toEqual(['kilasflow.form']);
		expect(searchCatalog(entries, 'transform').map((definition) => definition.type)).toEqual(['kilasflow.aggregate']);
	});

	// FEAT-4bjfny: `date` found MySQL and `if` found Date & Time, through
	// letters in the middle of a word of their descriptions.
	it('matches at the start of a word, never in the middle of one', () => {
		const entries = catalogEntries([
			{ ...base, type: 'kilasflow.if', displayName: 'IF', description: 'Routes items to the true or false branch.' },
			{ ...base, type: 'kilasflow.dateTime', displayName: 'Date & Time', category: 'Transform', description: 'Reads, shifts, rounds, formats and compares dates.' },
			{ ...base, type: 'kilasflow.mysql', displayName: 'MySQL', category: 'Database', description: 'Selects, inserts, updates and deletes rows.' },
			{ ...base, type: 'kilasflow.jsCode', displayName: 'Code (JavaScript)', description: 'Runs JavaScript you write.' }
		]);
		const found = (query: string) => searchCatalog(entries, query).map((definition) => definition.type);

		expect(found('if')).toEqual(['kilasflow.if']);
		expect(found('date')).toEqual(['kilasflow.dateTime']);
		// A later word of the name, a word after a bracket, and a word of the description.
		expect(found('time')).toEqual(['kilasflow.dateTime']);
		expect(found('javascript')).toEqual(['kilasflow.jsCode']);
		expect(found('rows')).toEqual(['kilasflow.mysql']);
		// The part of a type id after the dot is a word start too.
		expect(found('jscode')).toEqual(['kilasflow.jsCode']);
	});

	it('finds a node by the name it has elsewhere, as a phrase, and says which alias matched', () => {
		const setNode: Definition = { ...base, description: 'Adds or replaces fields on every incoming item.', codex: { aliases: ['edit fields', 'assign'] } };
		const wait: Definition = { ...base, type: 'kilasflow.wait', displayName: 'Wait', category: 'Flow', codex: { aliases: ['delay', 'sleep'] } };
		const entries = catalogEntries([setNode, wait]);

		expect(searchCatalog(entries, 'Edit  Fields').map((definition) => definition.type)).toEqual(['kilasflow.set']);
		expect(searchCatalog(entries, 'delay').map((definition) => definition.type)).toEqual(['kilasflow.wait']);
		// The second word of an alias is a word start; the middle of one is not.
		expect(searchCatalog(entries, 'fields').map((definition) => definition.type)).toEqual(['kilasflow.set']);
		expect(searchCatalog(entries, 'elay')).toEqual([]);

		expect(matchedAlias(setNode, 'edit f')).toBe('edit fields');
		expect(matchedAlias(wait, 'del')).toBe('delay');
		// A name match needs no explaining, and neither does an empty query.
		expect(matchedAlias(setNode, 'set')).toBeNull();
		expect(matchedAlias(setNode, '')).toBeNull();
		expect(matchedAlias(setNode, 'incoming')).toBeNull();
	});

	it('ranks a name above an alias, and an alias above a description', () => {
		const entries = catalogEntries([
			{ ...base, type: 'kilasflow.embeddings', displayName: 'Embeddings', category: 'AI', description: 'Turns text into vectors through an embeddings API.' },
			{ ...base, type: 'kilasflow.httpRequest', displayName: 'HTTP Request', codex: { aliases: ['api', 'rest'] } },
			{ ...base, type: 'test.apiKeys', displayName: 'API Keys', category: 'Zed' }
		]);
		expect(searchCatalog(entries, 'api').map((definition) => definition.type)).toEqual(['test.apiKeys', 'kilasflow.httpRequest', 'kilasflow.embeddings']);
	});

	it('finds a node by its type and by an alias, not by a caption alone', () => {
		const entries = catalogEntries([
			{ ...base, type: 'pack.gmail', displayName: 'Gmail', category: 'Communication', codex: { aliases: ['email', 'mail'] } },
			{ ...base, type: 'kilasflow.sort', displayName: 'Sort', category: 'Transform' }
		]);

		expect(searchCatalog(entries, 'pack.gmail').map((definition) => definition.type)).toEqual(['pack.gmail']);
		expect(searchCatalog(entries, 'mail').map((definition) => definition.type)).toEqual(['pack.gmail']);
		expect(searchCatalog(entries, 'communication').map((definition) => definition.type)).toEqual(['pack.gmail']);
		expect(searchCatalog(entries, 'nothing-here')).toEqual([]);
	});

	it('falls back to HTTP Request, when the list being searched holds it', () => {
		const http: Definition = { ...base, type: 'kilasflow.httpRequest', displayName: 'HTTP Request' };
		const trigger: Definition = { ...base, type: 'kilasflow.manual', displayName: 'Manual Trigger', category: 'Triggers', group: ['trigger'], inputs: [] };

		expect(fallbackEntry(catalogEntries([base, http, trigger]))?.type).toBe('kilasflow.httpRequest');
		// A trigger list or an attachment slot cannot take an HTTP Request.
		expect(fallbackEntry(catalogEntries([base, http, trigger], { triggersOnly: true }))).toBeNull();
		expect(fallbackEntry(catalogEntries([base, http, trigger], { providesKind: 'ai_tool' }))).toBeNull();
	});

	it('returns the whole catalogue for an empty query', () => {
		const entries = catalogEntries(catalog);
		expect(searchCatalog(entries, '  ')).toEqual(entries);
	});
});

describe('what the picker opens with', () => {
	const main = [{ name: 'main', kind: 'main' }];
	const step = (type: string, displayName: string, category: string): Definition => ({ ...base, type, displayName, category, inputs: main, outputs: main });
	const part = (type: string, displayName: string): Definition => ({ ...base, type, displayName, category: 'AI', inputs: [], outputs: [{ name: 'tool', kind: 'ai_tool' }] });
	const all = [
		part('kilasflow.httpTool', 'HTTP Request Tool'),
		part('kilasflow.googleSheetsTool', 'Google Sheets Tool'),
		step('kilasflow.agent', 'AI Agent', 'AI'),
		step('kilasflow.googleSheets', 'Google Sheets', 'Files'),
		step('kilasflow.calculator', 'Calculator', 'Core'),
		step('kilasflow.set', 'Set', 'Core'),
		step('kilasflow.if', 'IF', 'Core'),
		step('kilasflow.httpRequest', 'HTTP Request', 'Core'),
		step('kilasflow.switch', 'Switch', 'Flow'),
		step('kilasflow.wait', 'Wait', 'Flow')
	];
	const names = (entries: Definition[]) => entries.map((entry) => entry.displayName);

	it('is the steps most workflows are made of, and the parts of a step come last', () => {
		expect(names(catalogEntries(all))).toEqual(['HTTP Request', 'IF', 'Set', 'Calculator', 'Switch', 'Wait', 'AI Agent', 'Google Sheets', 'Google Sheets Tool', 'HTTP Request Tool']);
	});

	it('is the same in another language', () => {
		const words: Record<string, string> = { Core: 'Inti', Flow: 'Alur', AI: 'AI', Files: 'Berkas' };
		const translated = all.map((definition) => ({ ...definition, category: words[definition.category] }));
		expect(names(catalogEntries(translated))).toEqual(names(catalogEntries(all)));
	});

	it('finds the step before the tool named after it', () => {
		const entries = catalogEntries(all);
		expect(names(searchCatalog(entries, 'http'))[0]).toBe('HTTP Request');
		expect(names(searchCatalog(entries, 'google sheets')).slice(0, 2)).toEqual(['Google Sheets', 'Google Sheets Tool']);
		expect(names(searchCatalog(entries, 'http request tool'))).toEqual(['HTTP Request Tool']);
	});

	it('counts a trigger with an AI output as a step', () => {
		expect(isPart(part('kilasflow.httpTool', 'HTTP Request Tool'))).toBe(true);
		expect(isPart({ ...part('kilasflow.mcpTrigger', 'MCP Server Trigger'), group: ['trigger'] })).toBe(false);
	});
});

describe('searchCatalog by what a node does', () => {
	const chat: Definition = {
		...base,
		type: 'pack.chat',
		displayName: 'Chat Desk',
		category: 'Messaging',
		description: 'Answers customers.',
		parameters: [{ key: 'operation', label: 'Operation', kind: 'options', options: [{ label: 'Send a reply', value: 'send' }, { label: 'Hand over to a person', value: 'handover' }] }] as Definition['parameters']
	};
	const mail: Definition = { ...base, type: 'pack.reply', displayName: 'Reply by mail', category: 'Messaging' };

	it('finds a node by one of its operations, after nodes that are named for it, and says which', () => {
		expect(searchCatalog([chat, mail, base], 'reply').map((entry) => entry.type)).toEqual(['pack.reply', 'pack.chat']);
		expect(matchedAlias(chat, 'hand over')).toBe('Hand over to a person');
		// The row prints the description, so there is nothing to explain.
		expect(matchedAlias(chat, 'answers')).toBeNull();
	});

	it('finds a node whose words are all there but not side by side', () => {
		expect(searchCatalog([chat, mail, base], 'reply customers').map((entry) => entry.type)).toEqual(['pack.chat']);
		expect(searchCatalog([chat, mail, base], 'reply payroll')).toEqual([]);
	});
});

describe('switchedOffTrial', () => {
	const python: Definition = { ...base, type: 'kilasflow.pyCode', displayName: 'Code (Python)', trial: true, unavailable: 'switch it on with code.python_enabled' };

	it('finds the experiment a search asks for where it is off', () => {
		expect(switchedOffTrial([...catalog, python], 'pyth')?.type).toBe('kilasflow.pyCode');
		expect(catalogEntries([...catalog, python]).map((entry) => entry.type)).not.toContain('kilasflow.pyCode');
	});

	it('says nothing where it runs, before a search, or of a node that is no experiment', () => {
		expect(switchedOffTrial([...catalog, { ...python, unavailable: undefined }], 'python')).toBeNull();
		expect(switchedOffTrial([...catalog, python], ' p ')).toBeNull();
		expect(switchedOffTrial(catalog, 'vector')).toBeNull();
	});
});

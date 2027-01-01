import { describe, expect, it } from 'vitest';

import type { Definition, Node, Port } from '#lib/api/generated/models/index.js';

import { ATTACHMENT_SLOT, BUILTIN_GLYPHS, FALLBACK_GLYPH, TILE, attachmentPorts, hubMinWidth, labelsAttachments, slotLabelWidth, slotOffset, friendlyOriginalType, mainPorts, nodeChromeBorder, nodeChromeShadow, nodeCategory, nodeIconBadgeClass, nodeIconHasBadge, nodeGlyphKind, readsAsDanger, hexToOklch, nodeShape, nodeSubtitle, nodeVisual, placeholderDefinition, portOffset, tallTile } from './node-visual';

const MAIN: Port = { name: 'main', kind: 'main' };

/**
 * Definitions are described by their port shape rather than copied from the
 * registry. What is under test is the derivation, not the catalogue: a test
 * that hardcodes today's node list fails when a node is added, which teaches
 * nobody anything. Each case is named for the real node whose shape it is.
 */
function definition(inputs: Port[] | null, outputs: Port[] | null, category = 'Core'): Definition {
	return {
		type: 'kilasflow.example',
		version: 1,
		displayName: 'Example',
		category,
		group: ['transform'],
		source: 'builtin',
		inputs,
		outputs,
		parameters: [],
		sharedSettings: []
	};
}

function node(parameters: Record<string, unknown>): Node {
	return { id: 'n1', name: 'Example', type: 'kilasflow.example', typeVersion: 1, position: { x: 0, y: 0 }, parameters };
}

function typed(type: string, parameters: Record<string, unknown> = {}): [Node, Definition] {
	return [{ ...node(parameters), type }, { ...definition([MAIN], [MAIN]), type }];
}

describe('nodeShape', () => {
	it('reads a node that only provides an attachment as an attachment, never as a trigger', () => {
		// kilasflow.httpTool: no inputs at all, one ai_tool output. This is the
		// case that forces outputs to be checked before "has no inputs" — if the
		// order is ever swapped, a tool silently renders as a trigger.
		expect(nodeShape(definition(null, [{ name: 'tool', kind: 'ai_tool' }], 'AI'))).toBe('attachment');
		// kilasflow.chatModel and kilasflow.memoryBuffer, which use [] not null.
		expect(nodeShape(definition([], [{ name: 'model', kind: 'ai_languageModel' }], 'AI'))).toBe('attachment');
		expect(nodeShape(definition([], [{ name: 'memory', kind: 'ai_memory' }], 'AI'))).toBe('attachment');
	});

	it('reads a node that consumes attachments as a hub', () => {
		// kilasflow.agent: a main input plus three attachment inputs.
		const agent = definition(
			[MAIN, { name: 'model', kind: 'ai_languageModel' }, { name: 'memory', kind: 'ai_memory' }, { name: 'tools', kind: 'ai_tool' }],
			[MAIN],
			'AI'
		);
		expect(nodeShape(agent)).toBe('hub');
	});

	it('reads a node with no inputs as a trigger', () => {
		expect(nodeShape(definition([], [MAIN], 'Triggers'))).toBe('trigger');
		expect(nodeShape(definition(null, [MAIN], 'Triggers'))).toBe('trigger');
	});

	it('does not promote a branching node to a hub just because it has several outputs', () => {
		// kilasflow.if: two main outputs is still an ordinary step.
		const branch = definition([MAIN], [{ name: 'true', kind: 'main' }, { name: 'false', kind: 'main' }]);
		expect(nodeShape(branch)).toBe('step');
		// kilasflow.merge: two main inputs, likewise.
		expect(nodeShape(definition([{ name: 'input1', kind: 'main' }, { name: 'input2', kind: 'main' }], [MAIN]))).toBe('step');
	});

	it('gives a node type the frontend has never heard of the right silhouette anyway', () => {
		// The claim the whole design rests on: a node added on the server arrives
		// drawn correctly with no frontend change.
		const unknown = { ...definition([MAIN], [MAIN], 'Something New'), type: 'kilasflow.inventedLastWeek' };
		expect(nodeShape(unknown)).toBe('step');
		const visual = nodeVisual(unknown);
		expect(visual.icon).toBeTruthy();
		// A category this editor does not know reads as an integration.
		expect(visual.accent).toBe('var(--kf-cat-app)');
	});
});

describe('nodeShape for a node whose ports follow its configuration', () => {
	// BUG-pc284d: a vector store is a plain main-to-main step as the picker shows
	// it, and a hub the moment its mode gives it attachment ports. The tile has
	// to be cut from the ports the node really has, or its attachment labels
	// print over the name a step draws beneath it.
	const declared = definition([MAIN], [MAIN], 'AI');
	const retrieve = { inputs: [{ name: 'embedding', kind: 'ai_embedding' }], outputs: [{ name: 'vectorStore', kind: 'ai_vectorStore' }] };
	const insert = { inputs: [{ name: 'embedding', kind: 'ai_embedding' }, { name: 'document', kind: 'ai_document' }], outputs: [MAIN] };
	const cluster = { inputs: [], outputs: [{ name: 'embedding', kind: 'ai_embedding' }] };

	it('reads the resolved ports, not the declared ones', () => {
		expect(nodeShape(declared)).toBe('step');
		expect(nodeShape(declared, retrieve)).toBe('hub');
		expect(nodeShape(declared, insert)).toBe('hub');
		expect(nodeVisual(declared, retrieve).shape).toBe('hub');
	});

	it('draws a cluster embeddings node as the sub-node circle it is', () => {
		const embeddings = definition([MAIN], [MAIN, { name: 'embedding', kind: 'ai_embedding' }], 'AI');
		expect(nodeShape(embeddings, cluster)).toBe('attachment');
		// The sequential shape is the declared one: it still takes items on main.
		expect(nodeShape(embeddings, { inputs: embeddings.inputs ?? [], outputs: embeddings.outputs ?? [] })).toBe('attachment');
	});

	it('keeps the declared silhouette when no resolved ports are offered', () => {
		expect(nodeShape(declared, undefined)).toBe('step');
		expect(nodeVisual(declared).shape).toBe('step');
	});
});

describe('port partitioning', () => {
	it('splits main ports from attachment ports and tolerates a null list', () => {
		const ports = [MAIN, { name: 'model', kind: 'ai_languageModel' }, { name: 'tools', kind: 'ai_tool' }];
		expect(mainPorts(ports)).toEqual([MAIN]);
		expect(attachmentPorts(ports).map((port) => port.name)).toEqual(['model', 'tools']);
		expect(mainPorts(null)).toEqual([]);
		expect(attachmentPorts(undefined)).toEqual([]);
	});
});

describe('nodeSubtitle', () => {
	/**
	 * The subtitle used to be a switch over eleven known node types with a null
	 * default, so a node the editor had never seen had no subtitle at all.
	 * These cases now feed a server-shaped definition in, which is what proves
	 * a node added on the server gets one with no frontend change.
	 */
	function withSubtitle(subtitle: string, parameters: Record<string, unknown> = {}): [Node, Definition] {
		const [n, d] = typed('pack.neverSeenBefore', parameters);
		return [n, { ...d, subtitle }];
	}

	it('renders a template over the node’s own parameters', () => {
		const [n, d] = withSubtitle('{{ $parameter.method }} {{ $parameter.url }}', {
			method: 'POST',
			url: 'https://api.shop.test/v1/orders'
		});
		expect(nodeSubtitle(n, d)).toBe('POST https://api.shop.test/v1/orders');
	});

	it('gives a node type the editor has never seen a subtitle', () => {
		const [n, d] = withSubtitle('{{ $parameter.session }}', { session: 'default' });
		expect(nodeSubtitle(n, d)).toBe('default');
	});

	it('omits a missing parameter rather than printing undefined', () => {
		const [n, d] = withSubtitle('{{ $parameter.method }} {{ $parameter.url }}', { method: 'GET' });
		expect(nodeSubtitle(n, d)).toBe('GET');
	});

	it('yields null when nothing resolves, so an unconfigured node shows no line', () => {
		const [n, d] = withSubtitle('{{ $parameter.method }} {{ $parameter.url }}');
		expect(nodeSubtitle(n, d)).toBeNull();
	});

	it('hides a line that renders only its separators', () => {
		// A Telegram tile with resource and operation unset used to print a
		// stray ":" under the node.
		const [n, d] = withSubtitle('{{ $parameter.resource }}: {{ $parameter.operation }}');
		expect(nodeSubtitle(n, d)).toBeNull();
		const [half, halfDefinition] = withSubtitle('{{ $parameter.resource }}: {{ $parameter.operation }}', { resource: 'message' });
		expect(nodeSubtitle(half, halfDefinition)).toBe('message');
	});

	it('lists a multi-select as its picked choices, by label', () => {
		const [n, d] = withSubtitle('{{ $parameter.events }}', { events: ['order.paid', 'contact.tagged'] });
		expect(nodeSubtitle(n, d)).toBe('order.paid, contact.tagged');
		const labelled = {
			...d,
			parameters: [
				{ key: 'events', label: 'Events', kind: 'multiOptions', options: [{ value: 'order.paid', label: 'Order paid' }] }
			]
		} as Definition;
		expect(nodeSubtitle(n, labelled)).toBe('Order paid, contact.tagged');
		const [rows, rowsDefinition] = withSubtitle('{{ $parameter.rows }}', { rows: [{ a: 1 }] });
		expect(nodeSubtitle(rows, rowsDefinition)).toBeNull();
	});

	it('yields null for a definition that declares no subtitle', () => {
		const [n, d] = typed('pack.plain', { anything: 'here' });
		expect(nodeSubtitle(n, { ...d, subtitle: undefined })).toBeNull();
	});

	it('marks an expression rather than printing its template', () => {
		// Printing the raw {{ … }} on the canvas reads as a rendering bug, and
		// the canvas cannot resolve it — there is no item to resolve against.
		const [n, d] = withSubtitle('{{ $parameter.url }}', {
			url: { mode: 'expression', value: '{{ $json.endpoint }}' }
		});
		expect(nodeSubtitle(n, d)).toBe('ƒx');
	});

	it('survives a node with no parameters at all', () => {
		const [n, d] = withSubtitle('{{ $parameter.method }}');
		delete n.parameters;
		expect(nodeSubtitle(n, d)).toBeNull();
	});
});

describe('nodeCategory', () => {
	const MAIN_IN = [MAIN];
	it('files the building blocks by the server’s category', () => {
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'AI'))).toBe('ai');
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'Flow'))).toBe('flow');
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'Transform'))).toBe('data');
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'Datastore'))).toBe('data');
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'Core'))).toBe('utility');
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, ' core '))).toBe('utility');
	});

	it('reads a node that starts a workflow as a trigger wherever it is filed', () => {
		expect(nodeCategory(definition([], MAIN_IN, 'Communication'))).toBe('trigger');
		expect(nodeCategory(definition(null, MAIN_IN, 'Triggers'))).toBe('trigger');
	});

	it('does not read a tool or a sticky note as a trigger', () => {
		expect(nodeCategory(definition(null, [{ name: 'tool', kind: 'ai_tool' }], 'AI'))).toBe('ai');
		expect(nodeCategory({ ...definition([], [], 'Annotation'), group: ['organization'] })).toBe('utility');
	});

	it('never reads an import stand-in as a trigger, even with no inputs wired', () => {
		expect(nodeCategory(definition([], MAIN_IN, 'Imported'))).toBe('utility');
		expect(nodeCategory(definition([], MAIN_IN, 'Unavailable'))).toBe('utility');
	});

	it('reads any category it does not name as an integration', () => {
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'Communication'))).toBe('app');
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'Database'))).toBe('app');
		expect(nodeCategory(definition(MAIN_IN, MAIN_IN, 'Something A Pack Made Up'))).toBe('app');
	});

	it('draws every building block in one of six colours', () => {
		const categories = ['Triggers', 'AI', 'Flow', 'Transform', 'Datastore', 'Core', 'Annotation', 'Imported', 'Test'];
		const accents = new Set(categories.map((category) => nodeVisual(definition(MAIN_IN, MAIN_IN, category)).accent));
		expect(accents.size).toBeLessThanOrEqual(6);
		for (const accent of accents) expect(accent).toMatch(/^var\(--kf-cat-(trigger|ai|flow|data|app|utility)\)$/);
	});
});

describe('nodeVisual', () => {
	it('keeps an integration’s brand hue, through the harmoniser', () => {
		const [, d] = typed('pack.neverSeenBefore');
		const visual = nodeVisual({ ...d, category: 'Marketing', iconColor: '#0866ff' });
		expect(visual.category).toBe('app');
		expect(visual.accent).toBe('oklch(from #0866ff var(--kf-glyph-l) min(c, 0.12) h)');
	});

	it('never draws an integration in a red that reads as the error state', () => {
		const [, d] = typed('pack.neverSeenBefore');
		// Pure red, Gmail's red, a brick: all within 20° of --kf-danger's hue.
		for (const iconColor of ['#ff0000', '#ea4335', '#b5341f']) {
			expect(readsAsDanger(iconColor), iconColor).toBe(true);
			expect(nodeVisual({ ...d, category: 'Marketing', iconColor }).accent, iconColor).toBe('var(--kf-cat-app)');
		}
		// Orange, magenta, a red-tinted grey and black stay outside the guard.
		for (const iconColor of ['#ff8a00', '#c026d3', '#8a8080', '#000000']) {
			expect(readsAsDanger(iconColor), iconColor).toBe(false);
		}
	});

	it('converts sRGB hex to OKLCH like the CSS engine does', () => {
		const red = hexToOklch('#ff0000');
		expect(red.l).toBeCloseTo(0.628, 2);
		expect(red.c).toBeCloseTo(0.258, 2);
		expect(red.h).toBeCloseTo(29.2, 0);
		expect(hexToOklch('#fff').l).toBeCloseTo(1, 3);
		expect(hexToOklch('#000000').c).toBeCloseTo(0, 5);
		expect(hexToOklch('#0000ff').h).toBeCloseTo(264.1, 0);
	});

	it('draws a building block in its family’s colour, whatever brand colour it sends', () => {
		const [, d] = typed('kilasflow.switch');
		expect(nodeVisual({ ...d, category: 'Flow', iconColor: '#f59e0b' }).accent).toBe('var(--kf-cat-flow)');
		expect(nodeVisual({ ...d, category: 'Transform', iconColor: '#a855f7' }).accent).toBe('var(--kf-cat-data)');
	});

	it('draws the core nodes that route or shape items with the nodes that do the same', () => {
		// The server files these under Core, beside Code and HTTP Request.
		for (const [type, family] of [['kilasflow.if', 'flow'], ['kilasflow.merge', 'flow'], ['kilasflow.stopAndError', 'flow'], ['kilasflow.set', 'data'], ['kilasflow.extractFromFile', 'data'], ['kilasflow.code', 'utility']]) {
			const [, d] = typed(type);
			expect(nodeVisual({ ...d, category: 'Core' }).accent, type).toBe(`var(--kf-cat-${family})`);
		}
	});

	it('takes nothing but a plain hex colour into a style', () => {
		const [, d] = typed('pack.neverSeenBefore');
		for (const iconColor of ['red; background: url(x)', 'var(--kf-danger)', '', '#12345']) {
			expect(nodeVisual({ ...d, category: 'Marketing', iconColor }).accent).toBe('var(--kf-cat-app)');
		}
	});

	it('resolves a builtin glyph by the name the server chose', () => {
		const [, d] = typed('pack.neverSeenBefore');
		const visual = nodeVisual({ ...d, icon: { light: 'builtin:globe' } });
		expect(visual.iconURL).toBeNull();
		expect(visual.icon).not.toBe(FALLBACK_GLYPH);
	});

	it('ships the glyph the WAHA pack names, so it is not a grey box', () => {
		// The pack asks for `builtin:message-circle`. A generated pack has no
		// frontend entry of its own, so the only thing standing between it and
		// the fallback glyph is that this build imports the one it names.
		const [, d] = typed('pack.waha');
		const visual = nodeVisual({ ...d, category: 'Communication', icon: { light: 'builtin:message-circle' }, iconColor: '#25d366' });
		expect(visual.icon).not.toBe(FALLBACK_GLYPH);
		expect(visual.iconURL).toBeNull();
		expect(visual.accent).toBe('oklch(from #25d366 var(--kf-glyph-l) min(c, 0.12) h)');
	});
	it('ships the glyph the data-table node names, in the data family’s colour', () => {
		// kilasflow.datastore asks for `builtin:table`. The canvas must draw
		// it with that glyph rather than the Box fallback, and as a data
		// building block rather than in its own teal.
		const [n, d] = typed('kilasflow.datastore', { resource: 'row', operation: 'insert' });
		const visual = nodeVisual({ ...d, category: 'Datastore', icon: { light: 'builtin:table' }, iconColor: '#0e7490', subtitle: '{{ $parameter.resource }}/{{ $parameter.operation }}' });
		expect(visual.icon).not.toBe(FALLBACK_GLYPH);
		expect(visual.iconURL).toBeNull();
		expect(visual.accent).toBe('var(--kf-cat-data)');
		expect(nodeSubtitle(n, { ...d, subtitle: '{{ $parameter.resource }}/{{ $parameter.operation }}' })).toBe('row/insert');
	});

	it('falls back visibly when it does not ship the named glyph', () => {
		// Means "this editor is older than this node", which is a different
		// thing from "this node looks like a box".
		const [, d] = typed('pack.neverSeenBefore');
		expect(nodeVisual({ ...d, icon: { light: 'builtin:nothing-like-this' } }).icon).toBe(FALLBACK_GLYPH);
	});

	it('serves a node’s own artwork from the icon route', () => {
		const [, d] = typed('pack.wahaAction');
		const visual = nodeVisual({ ...d, icon: { light: 'waha.svg' }, version: 202502 });
		expect(visual.iconURL).toContain('/api/v1/node-types/pack.wahaAction/icon');
		expect(visual.iconURL).toContain('version=202502');
	});
});


describe('nodeChrome', () => {
	it('uses the error run token for an invalid tile', () => {
		expect(nodeChromeBorder({ invalid: true })).toContain('var(--kf-run-error)');
	});

	// Run state is drawn by the data-run-state rules in app.css (FEAT-4bvcrb):
	// the tile only leaves them the override, so one rule set paints the
	// editor and the replay.
	it('lets a run state override the border, and never names a run hue itself', () => {
		for (const state of [{}, { selected: true }, { invalid: true }]) {
			expect(nodeChromeBorder(state).startsWith('var(--run-border, ')).toBe(true);
		}
		expect(nodeChromeBorder({})).not.toContain('--kf-run-success');
		expect(nodeChromeBorder({ selected: true })).not.toContain('--kf-run-running');
	});

	// Selection is one colour on every node (BUG-ywbvfa): the accent's
	// line-weight step, which follows an embed host's accent. A node's own
	// colour selected an IF node in orange, which read as a warning.
	it('selects in --kf-selection whatever the node colour, and idles in one neutral outline', () => {
		expect(nodeChromeBorder({ selected: true })).toContain('var(--kf-selection)');
		expect(nodeChromeBorder({})).toContain('var(--kf-border-strong)');
		// The chrome never takes the node's colour; only the glyph does.
		for (const state of [{}, { selected: true }, { invalid: true }]) expect(nodeChromeBorder(state)).not.toContain('--node-accent');
		expect(nodeChromeBorder({})).not.toContain('var(--kf-selection)');
	});

	it('elevates a selected tile, with a halo that starts outside a run ring', () => {
		const idle = nodeChromeShadow({});
		const selected = nodeChromeShadow({ selected: true });
		expect(selected).not.toBe(idle);
		expect(selected).toBe('0 0 0 calc(2px + var(--run-ring-reach, 0px)) var(--kf-selection-halo), var(--kf-shadow-1)');
		expect(selected).not.toContain('--node-accent');
		expect(nodeChromeShadow({ invalid: true })).toBe('var(--kf-node-shadow-invalid)');
	});

	it('draws a step, trigger or attachment picture on the tile itself, and only a hub in a badge', () => {
		for (const shape of ['step', 'trigger', 'attachment'] as const) {
			expect(nodeIconHasBadge(shape)).toBe(false);
			expect(nodeIconBadgeClass(shape)).not.toContain('border');
		}
		expect(nodeIconHasBadge('hub')).toBe(true);
		expect(nodeIconBadgeClass('hub')).toContain('size-8');
		expect(nodeIconBadgeClass('hub')).toContain('border');
	});

	it('gives a brand node its logo and a generic node none', () => {
		const d = definition([{ name: 'main', kind: 'main' } as Port], [{ name: 'main', kind: 'main' } as Port], 'Productivity');
		const sheets = nodeVisual({ ...d, type: 'kilasflow.googleSheets', icon: { light: 'builtin:sheet' } });
		expect(sheets.brand?.name).toBe('googlesheets');
		expect(nodeGlyphKind(sheets)).toBe('brand-mono');
		const http = nodeVisual({ ...d, type: 'kilasflow.httpRequest', icon: { light: 'builtin:globe' } });
		expect(http.brand).toBeNull();
		expect(nodeGlyphKind(http)).toBe('glyph');
	});

	it('draws the logo over a first-party node’s drawn stand-in, and leaves other served artwork alone', () => {
		const d = definition([{ name: 'main', kind: 'main' } as Port], [{ name: 'main', kind: 'main' } as Port], 'AI');
		// Gemini and OpenAI serve a hand-drawn mark from the icon route.
		const gemini = nodeVisual({ ...d, type: 'kilasflow.googleGemini', icon: { light: 'gemini' } });
		expect(gemini.iconURL).not.toBeNull();
		expect(nodeGlyphKind(gemini)).toBe('brand-color');
		const openai = nodeVisual({ ...d, type: 'kilasflow.openAi', icon: { light: 'openai' } });
		expect(nodeGlyphKind(openai)).toBe('brand-mono');
		const facebook = nodeVisual({ ...d, type: 'kilasflow.facebookGraphApi', icon: { light: 'facebookGraph' } });
		expect(nodeGlyphKind(facebook)).toBe('brand-mono');
		// No logo: served artwork stays. Ours is one line that takes the node's
		// colour, a pack's is drawn as it is.
		const rss = nodeVisual({ ...d, type: 'kilasflow.rssFeedRead', icon: { light: 'rssFeed' } });
		expect(rss.brand).toBeNull();
		expect(nodeGlyphKind(rss)).toBe('artwork-mono');
		const pack = nodeVisual({ ...d, type: 'acme.widget', icon: { light: 'widget.svg' } });
		expect(nodeGlyphKind(pack)).toBe('artwork');
	});

	it('keeps TILE silhouettes available for both editor and replay', () => {
		expect(TILE.step).toContain('rounded-lg');
		expect(TILE.step).toContain('h-17');
		expect(TILE.step).toContain('w-17');
		expect(TILE.trigger).toContain('rounded-l');
		expect(TILE.attachment).toContain('size-12');
	});
});

describe('shipped glyphs', () => {
	it('implements every glyph name glyphs.json promises', async () => {
		// glyphs.json is the contract the server's own test holds definitions
		// to; a name listed there but missing from GLYPHS renders the fallback
		// box on every canvas for that node.
		const { default: shipped } = await import('./glyphs.json');
		const missing = Object.keys(shipped).filter((name) => !(name in BUILTIN_GLYPHS));

		expect(missing).toEqual([]);
	});

	it('draws two names alike only when glyphs.json says they are the same icon', async () => {
		// The server's distinct-glyph test (nodes/glyphs_test.go) compares the
		// icon each name resolves to in glyphs.json. That holds on the canvas
		// only if GLYPHS resolves the names the same way, so two names glyphs.json
		// keeps apart must not share a component here.
		const { default: shipped } = (await import('./glyphs.json')) as { default: Record<string, string> };
		const clashes: string[] = [];
		const names = Object.keys(shipped);
		for (const [index, a] of names.entries()) {
			for (const b of names.slice(index + 1)) {
				if (shipped[a] !== shipped[b] && BUILTIN_GLYPHS[a] === BUILTIN_GLYPHS[b]) clashes.push(`${a} = ${b}`);
			}
		}

		expect(clashes).toEqual([]);
	});
});

describe('attachment slots', () => {
	it('gives every labelled slot its own width, so no label is cut or printed over the next', () => {
		for (let count = 1; count <= 24; count++) {
			if (!labelsAttachments(count)) continue;
			expect(hubMinWidth(count) / count, `count ${count}`).toBeGreaterThanOrEqual(ATTACHMENT_SLOT);
		}
	});

	it('a slot label never reaches into the next one, and has room for a word when there are one or two', () => {
		for (let count = 1; count <= 8; count += 1) expect(slotLabelWidth(count), `count ${count}`).toBeLessThanOrEqual(hubMinWidth(count) / count);
		expect(slotLabelWidth(2)).toBe(72);
	});

	it('leaves a hub with up to three slots as wide as it always was', () => {
		expect(hubMinWidth(1)).toBe(144);
		expect(hubMinWidth(3)).toBe(144);
		expect(hubMinWidth(4)).toBe(192);
	});

	it('gives up on labelling rather than grow a tile without end', () => {
		expect(labelsAttachments(20)).toBe(false);
		expect(hubMinWidth(20)).toBe(144);
	});

	it('puts each port in the middle of its slot', () => {
		expect([0, 1, 2, 3].map((index) => slotOffset(index, 4))).toEqual(['12.5%', '37.5%', '62.5%', '87.5%']);
	});
});

describe('friendlyOriginalType', () => {
	it('reduces a package-qualified type to readable words', () => {
		expect(friendlyOriginalType('@n8n/n8n-nodes-langchain.toolSerpApi')).toBe('Tool Serp Api');
		expect(friendlyOriginalType('n8n-nodes-base.httpRequest')).toBe('Http Request');
	});

	it('tolerates a missing capsule and a bare word', () => {
		expect(friendlyOriginalType(null)).toBeNull();
		expect(friendlyOriginalType(undefined)).toBeNull();
		expect(friendlyOriginalType('slack')).toBe('Slack');
	});
});

describe('placeholderDefinition', () => {
	// The placeholder family declares main in/out plus twelve AI ports each
	// way; these are the shapes the import actually produces.
	const AI_IN: Port[] = [
		{ name: 'inModel', kind: 'ai_languageModel' },
		{ name: 'inTool', kind: 'ai_tool' }
	];
	const AI_OUT: Port[] = [
		{ name: 'outModel', kind: 'ai_languageModel' },
		{ name: 'outTool', kind: 'ai_tool' }
	];
	const placeholder = definition([MAIN, ...AI_IN], [MAIN, { name: 'output1', kind: 'main' }, ...AI_OUT]);

	it('draws a tool wired only by its AI output as a sub-node with no main input', () => {
		// An imported SerpAPI tool: one edge, from its tool output to an agent.
		const drawn = placeholderDefinition(placeholder, new Set(), new Set(['outTool']));
		expect(drawn.inputs).toEqual([]);
		expect(drawn.outputs).toEqual([{ name: 'outTool', kind: 'ai_tool' }]);
		expect(nodeShape(drawn)).toBe('attachment');
	});

	it('keeps an input and an output apart when they share the name main', () => {
		// Wired from its main output only: the main input is not in use, even
		// though it is also called "main".
		const drawn = placeholderDefinition(placeholder, new Set(), new Set(['main']));
		expect(drawn.inputs).toEqual([]);
		expect(drawn.outputs).toEqual([MAIN]);
	});

	it('draws only the wired ports on both sides', () => {
		const drawn = placeholderDefinition(placeholder, new Set(['main', 'inModel']), new Set(['output1']));
		expect(drawn.inputs).toEqual([MAIN, { name: 'inModel', kind: 'ai_languageModel' }]);
		expect(drawn.outputs).toEqual([{ name: 'output1', kind: 'main' }]);
	});

	it('falls back to the plain main in and out only when nothing is wired at all', () => {
		const drawn = placeholderDefinition(placeholder, new Set(), new Set());
		expect(drawn.inputs).toEqual([MAIN]);
		expect(drawn.outputs).toEqual([MAIN]);
		expect(nodeShape(drawn)).toBe('step');
	});

	it('ignores handles the definition does not declare', () => {
		const drawn = placeholderDefinition(placeholder, new Set([null, 'nothing']), new Set([undefined]));
		expect(drawn.inputs).toEqual([MAIN]);
		expect(drawn.outputs).toEqual([MAIN]);
	});
});

describe('where ports sit on a tile', () => {
	// The `+` of an unconnected output is 24px: closer than that, one lies over the next.
	it('keeps two or three a + apart around the middle', () => {
		expect([0, 1].map((index) => portOffset(index, 2))).toEqual(['calc(50% + -12px)', 'calc(50% + 12px)']);
		expect([0, 1, 2].map((index) => portOffset(index, 3))).toEqual(['calc(50% + -24px)', 'calc(50% + 0px)', 'calc(50% + 24px)']);
		expect(portOffset(0, 1)).toBe('50%');
	});

	const at = (offset: string) => Number(/calc\(50% \+ (-?[\d.]+)px\)/.exec(offset)![1]);

	it('gives four and more a row each, on a tile that holds them all', () => {
		for (const count of [4, 5, 8, 16, 64]) {
			const tops = Array.from({ length: count }, (_, index) => at(portOffset(index, count)));
			for (let index = 1; index < count; index += 1) expect(tops[index]! - tops[index - 1]!).toBeGreaterThanOrEqual(24);
			const { height } = tallTile('step', 1, count)!;
			// The first and the last port keep clear of the tile's round corners.
			expect(height / 2 + tops[0]!).toBeGreaterThanOrEqual(12);
			expect(height / 2 - tops[count - 1]!).toBeGreaterThanOrEqual(12);
		}
	});

	it('leaves a tile with up to three ports a side as it is', () => {
		expect(tallTile('step', 3, 3)).toBeNull();
		expect(tallTile('trigger', 0, 1)).toBeNull();
	});

	it('grows for inputs too, and as much above its place as below', () => {
		for (const [shape, usual] of [['step', 68], ['trigger', 68], ['hub', 56]] as const) {
			const { height, above } = tallTile(shape, 6, 1)!;
			expect(height).toBe(tallTile(shape, 1, 6)!.height);
			expect(height - above - usual).toBe(above);
		}
	});
});

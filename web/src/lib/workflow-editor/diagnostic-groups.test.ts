import { describe, expect, it } from 'vitest';

import { groupDiagnostics, type DiagnosticRow } from './diagnostic-groups.js';

const telegram = (id: string, name: string, typeVersion = 1.2): DiagnosticRow => ({
	severity: 'blocking',
	nodeId: id,
	nodeName: name,
	type: 'n8n-nodes-base.telegram',
	typeVersion,
	field: 'credentials.telegramApi',
	reason: 'needs a telegramApi credential'
});

describe('groupDiagnostics', () => {
	it('reads one cause once, with every node it hit in report order', () => {
		const groups = groupDiagnostics([telegram('a', 'Send text'), telegram('b', 'Send photo'), telegram('c', 'Send file')]);
		expect(groups).toHaveLength(1);
		expect(groups[0]).toMatchObject({
			severity: 'blocking',
			reason: 'needs a telegramApi credential',
			type: 'n8n-nodes-base.telegram',
			versions: [1.2],
			field: 'credentials.telegramApi',
			count: 3
		});
		expect(groups[0].nodes.map((node) => node.name)).toEqual(['Send text', 'Send photo', 'Send file']);
	});

	it('keeps causes apart when the severity, type, field or reason differ', () => {
		const base = telegram('a', 'Send text');
		const groups = groupDiagnostics([
			base,
			{ ...base, nodeId: 'b', severity: 'lossy' },
			{ ...base, nodeId: 'c', type: 'n8n-nodes-base.slack' },
			{ ...base, nodeId: 'd', field: 'parameters.chatId' },
			{ ...base, nodeId: 'e', reason: 'needs a chat id' }
		]);
		expect(groups).toHaveLength(5);
		expect(groups.every((group) => group.count === 1)).toBe(true);
	});

	it('keeps groups in the order their first issue appeared', () => {
		const other: DiagnosticRow = { severity: 'lossy', nodeId: 'x', nodeName: 'Code', reason: 'pairing is approximate' };
		const groups = groupDiagnostics([telegram('a', 'Send text'), other, telegram('b', 'Send photo')]);
		expect(groups.map((group) => group.reason)).toEqual(['needs a telegramApi credential', 'pairing is approximate']);
	});

	it('collects every source version the group spans, ascending', () => {
		const groups = groupDiagnostics([telegram('a', 'A', 1.2), telegram('b', 'B', 1), telegram('c', 'C', 1.2)]);
		expect(groups[0].versions).toEqual([1, 1.2]);
	});

	it('names a node once even when it hit the same cause twice', () => {
		const groups = groupDiagnostics([telegram('a', 'Send text'), telegram('a', 'Send text')]);
		expect(groups[0].nodes).toEqual([{ id: 'a', name: 'Send text' }]);
		expect(groups[0].count).toBe(2);
	});

	it('tells two nodes that share a name apart by id', () => {
		const groups = groupDiagnostics([telegram('a', 'Send'), telegram('b', 'Send')]);
		expect(groups[0].nodes).toEqual([
			{ id: 'a', name: 'Send' },
			{ id: 'b', name: 'Send' }
		]);
	});

	it('groups workflow-level issues by cause and names no node for them', () => {
		const settings: DiagnosticRow = { severity: 'dropped', field: 'settings.timezone', reason: 'timezone is not carried' };
		const groups = groupDiagnostics([settings, settings]);
		expect(groups).toHaveLength(1);
		expect(groups[0].nodes).toEqual([]);
		expect(groups[0].count).toBe(2);
		expect(groups[0].versions).toEqual([]);
	});

	it('keeps no version for a row that names no type, so the report never says v0', () => {
		const groups = groupDiagnostics([
			{ severity: 'lossy', nodeId: 'x', nodeName: 'CheckCommand', typeVersion: 0, reason: 'expression rewritten' },
			{ severity: 'lossy', nodeId: 'y', nodeName: 'Other', type: '', typeVersion: 0, reason: 'expression rewritten' }
		]);
		expect(groups).toHaveLength(1);
		expect(groups[0].versions).toEqual([]);
	});

	it('keeps a row that has a name but no id', () => {
		const groups = groupDiagnostics([
			{ severity: 'lossy', nodeName: 'Merge', reason: 'r' },
			{ severity: 'lossy', nodeName: 'Merge', reason: 'r' },
			{ severity: 'lossy', nodeName: 'Merge 2', reason: 'r' }
		]);
		expect(groups[0].nodes).toEqual([{ id: undefined, name: 'Merge' }, { id: undefined, name: 'Merge 2' }]);
	});

	it('does not read a reason that differs only in a node name as the same cause', () => {
		const groups = groupDiagnostics([
			{ severity: 'blocking', nodeId: 'a', reason: 'Send text has no chat id' },
			{ severity: 'blocking', nodeId: 'b', reason: 'Send photo has no chat id' }
		]);
		expect(groups).toHaveLength(2);
	});

	it('returns nothing for no rows', () => {
		expect(groupDiagnostics([])).toEqual([]);
	});

	it('reads a node named by one row and identified by another as one node, with its id', () => {
		const named = { severity: 'lossy', nodeName: 'Router', reason: 'An output was renumbered.' } as const;
		const identified = { ...named, nodeId: 'r1' };
		expect(groupDiagnostics([named, identified])[0].nodes).toEqual([{ id: 'r1', name: 'Router' }]);
		expect(groupDiagnostics([identified, named])[0].nodes).toEqual([{ id: 'r1', name: 'Router' }]);
		// Two nodes that share a name but not an id are still two.
		expect(groupDiagnostics([identified, { ...named, nodeId: 'r2' }])[0].nodes).toHaveLength(2);
	});

	it('keeps the importer suggestion on the group, and apart from another suggestion', () => {
		const placeholder = (id: string, replacement?: string): DiagnosticRow => ({
			severity: 'blocking',
			nodeId: id,
			type: 'n8n-nodes-base.x',
			reason: 'no equivalent',
			...(replacement ? { replacement } : {})
		});
		const groups = groupDiagnostics([placeholder('a', 'Use Set.'), placeholder('b', 'Use Set.'), placeholder('c', 'Use If.'), placeholder('d')]);
		expect(groups.map((group) => [group.replacement, group.count])).toEqual([
			['Use Set.', 2],
			['Use If.', 1],
			[undefined, 1]
		]);
	});
});

describe('groupDiagnostics and the credential types to attach', () => {
	const unbound = (id: string, credentialTypes: string[] | null): DiagnosticRow => ({
		severity: 'blocking',
		nodeId: id,
		nodeName: id,
		type: 'n8n-nodes-base.telegram',
		field: 'credentials',
		reason: 'imported unbound',
		credentialTypes
	});

	it('carries the types on the group, once for its nodes', () => {
		const groups = groupDiagnostics([unbound('a', ['telegramApi']), unbound('b', ['telegramApi'])]);
		expect(groups).toHaveLength(1);
		expect(groups[0].credentialTypes).toEqual(['telegramApi']);
		expect(groups[0].nodes.map((node) => node.id)).toEqual(['a', 'b']);
	});

	it('keeps entries apart that offer different types, and leaves the field off one that offers none', () => {
		const groups = groupDiagnostics([unbound('a', ['telegramApi']), unbound('b', ['httpBearerAuth']), unbound('c', null)]);
		expect(groups).toHaveLength(3);
		expect(groups[2].credentialTypes).toBeUndefined();
	});
});

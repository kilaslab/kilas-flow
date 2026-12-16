import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { DiagnosticRow } from '#lib/workflow-editor/diagnostic-groups.js';

import DiagnosticsSection from './diagnostics-section.svelte';

/**
 * The import report's diagnostics, rendered as the drawer mounts them.
 *
 * The report was a five-column table whose reason ran off the right of a
 * 30rem drawer, and a workflow with twelve Code nodes said the same sentence
 * twelve times. These pin the list it became: one entry per cause, the
 * reason first, and node names that are buttons only where the caller can
 * show the node.
 */

function html(issues: DiagnosticRow[], extra: Record<string, unknown> = {}): string {
	return render(DiagnosticsSection, { props: { issues, emptyNote: 'Nothing to report.', ...extra } }).body;
}

function count(body: string, needle: string): number {
	return body.split(needle).length - 1;
}

const codeRow = (id: string, name: string): DiagnosticRow => ({
	severity: 'blocking',
	reason: 'Python code cannot run here.',
	type: 'n8n-nodes-base.code',
	typeVersion: 2,
	field: 'language',
	nodeId: id,
	nodeName: name
});

describe('diagnostics section', () => {
	it("shows a placeholder's suggested replacement under its reason, once for the group", () => {
		const outlook = (id: string, name: string): DiagnosticRow => ({
			severity: 'blocking',
			reason: 'KilasFlow has no equivalent of the n8n node "n8n-nodes-base.microsoftOutlook".',
			replacement: 'Call Microsoft Graph with the HTTP Request node (kilasflow.httpRequest).',
			type: 'n8n-nodes-base.microsoftOutlook',
			nodeId: id,
			nodeName: name
		});
		const body = html([outlook('a', 'Send'), outlook('b', 'Read'), codeRow('c', 'Parse')]);
		expect(count(body, 'data-diagnostic-replacement')).toBe(1);
		expect(body).toContain('Instead:');
		expect(body.indexOf('no equivalent of the n8n node')).toBeLessThan(body.indexOf('Call Microsoft Graph'));
		// An issue with no suggestion shows none.
		expect(html([codeRow('c', 'Parse')])).not.toContain('data-diagnostic-replacement');
	});

	it('shows the empty note and no list when there is nothing to report', () => {
		const body = html([]);
		expect(body).toContain('Nothing to report.');
		expect(body).not.toContain('data-diagnostics');
	});

	it('reads a cause once with every node it hit, and keeps severities apart', () => {
		const body = html([
			codeRow('a', 'Parse'),
			codeRow('b', 'Score'),
			{ severity: 'lossy', reason: 'Retry settings were rounded.', nodeId: 'c', nodeName: 'Fetch' },
			codeRow('c', 'Fetch')
		]);
		expect(count(body, 'data-diagnostic-reason')).toBe(2);
		expect(count(body, 'Python code cannot run here.')).toBe(1);
		expect(body).toContain('3 nodes:');
		expect(body).toMatch(/data-severity="blocking"[\s\S]*Parse[\s\S]*Score[\s\S]*Fetch/);
		expect(body).toMatch(/data-severity="lossy"[\s\S]*Retry settings were rounded\./);
		// The reason sits above the details, wrapping, never in a column to scroll to.
		expect(body.indexOf('Python code cannot run here.')).toBeLessThan(body.indexOf('n8n-nodes-base.code'));
		expect(body).toContain('wrap-anywhere');
		expect(body).not.toContain('<table');
	});

	it('names at most six nodes and counts the rest', () => {
		const rows = Array.from({ length: 9 }, (_, index) => codeRow(`n${String(index)}`, `Code ${String(index + 1)}`));
		const body = html(rows);
		expect(body).toContain('9 nodes:');
		expect(body).toContain('Code 6');
		expect(body).not.toMatch(/>Code 7</);
		expect(body).toContain('+3 more');
		expect(body).toContain('title="Code 7, Code 8, Code 9"');
	});

	it('keeps node names as plain text when the caller cannot show nodes', () => {
		const body = html([codeRow('a', 'Parse')]);
		expect(body).not.toContain('data-diagnostic-node=');
		expect(body).toContain('Parse');
	});

	it('makes a node name a button only for a node that is still there', () => {
		const body = html([codeRow('a', 'Parse'), codeRow('gone', 'Deleted since')], {
			onSelectNode: () => {},
			canSelectNode: (id: string) => id === 'a'
		});
		expect(body).toContain('data-diagnostic-node="a"');
		expect(body).toContain('aria-label="Show Parse on the canvas"');
		expect(body).not.toContain('data-diagnostic-node="gone"');
		expect(body).toContain('Deleted since');
	});

	it('shows no version for an entry with no type', () => {
		const body = html([{ severity: 'lossy', reason: 'A connection was dropped.', typeVersion: 0, nodeName: 'Workflow' }]);
		expect(body).toContain('A connection was dropped.');
		expect(body).not.toContain('v0');
	});

	it('shows the version n8n wrote for a translator and a connection issue, and never v0', () => {
		const body = html([
			{
				severity: 'dropped',
				reason: 'The option bogusOption was not carried.',
				type: 'n8n-nodes-base.httpRequest',
				typeVersion: 4.2,
				nodeId: 'b',
				nodeName: 'Fetch'
			},
			{
				severity: 'lossy',
				reason: 'A connection on ai_weird was dropped.',
				type: 'n8n-nodes-base.manualTrigger',
				typeVersion: 1,
				nodeName: 'Manual'
			},
			// A node that named no version: the type, and no version at all.
			{ severity: 'lossy', reason: 'The Set option bogus was not carried.', type: 'n8n-nodes-base.set', nodeId: 'c', nodeName: 'Shape' },
			// A report from an older server stamped a zero beside a type.
			{ severity: 'lossy', reason: 'An old report.', type: 'n8n-nodes-base.if', typeVersion: 0, nodeId: 'd', nodeName: 'Check' },
			// About no node: neither type nor version.
			{ severity: 'dropped', reason: 'Tags were not carried.', field: 'tags' }
		]);
		expect(body).toContain('n8n-nodes-base.httpRequest v4.2');
		expect(body).toContain('n8n-nodes-base.manualTrigger v1');
		expect(body).toMatch(/n8n-nodes-base\.set(?! v)/);
		expect(body).toMatch(/n8n-nodes-base\.if(?! v)/);
		expect(body).not.toContain('v0');
	});

	it('gives a workflow-level entry no node button', () => {
		const body = html([{ severity: 'dropped', reason: 'Pin data was not carried.', field: 'pinData' }], { onSelectNode: () => {} });
		expect(body).not.toContain('data-diagnostic-node=');
		expect(body).toContain('pinData');
	});
});

import type { Document } from '#lib/api/generated/models/index.js';

/**
 * Whether marking a run as a test can change anything in this workflow: a node
 * pack sends the mark to its API, an expression or a script can read
 * `$execution.test`, and a workflow it calls may hold either.
 *
 * Every step of our own does the same in a test run, so for most workflows a
 * switch for it beside Execute is a second run button that does nothing.
 */
export function testModeMatters(document: Pick<Document, 'nodes'>): boolean {
	return (document.nodes ?? []).some(
		(node) =>
			!node.type.startsWith('kilasflow.') ||
			/^kilasflow\.(executeWorkflow|workflowTool)$/.test(node.type) ||
			/\$execution\b.{0,6}?\btest\b/.test(JSON.stringify(node.parameters ?? {}))
	);
}

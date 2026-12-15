/**
 * One import or export diagnostic, normalised so both envelopes render
 * through the one report section. `ImportIssue` and `ExportIssue` both fit:
 * everything but severity and reason is optional on each.
 */
export type DiagnosticRow = {
	severity: 'blocking' | 'lossy' | 'dropped';
	nodeName?: string;
	nodeId?: string;
	type?: string;
	typeVersion?: number;
	field?: string;
	reason: string;
};

/** A node a diagnostic group names, as the report shows it. */
export type DiagnosticNode = { id?: string; name?: string };

/**
 * Issues that say the same thing about different nodes, read once.
 *
 * A template with five Telegram nodes used to list the same "needs a
 * telegramApi credential" paragraph five times. A group is one cause (the
 * severity, the source type, the field and the reason) and every node it
 * hit, in the order the report listed them.
 */
export type DiagnosticGroup = {
	severity: DiagnosticRow['severity'];
	reason: string;
	type?: string;
	/** The distinct source versions among the group's nodes, ascending. */
	versions: number[];
	field?: string;
	nodes: DiagnosticNode[];
	/** How many issues the group stands for, so the counts still add up. */
	count: number;
};

/**
 * Groups rows by cause, keeping the first appearance's order for both the
 * groups and their nodes. A node named twice for the same cause is listed
 * once. Rows that name no node (a workflow-level issue) group by cause too,
 * and the group then names no node.
 */
export function groupDiagnostics(rows: readonly DiagnosticRow[]): DiagnosticGroup[] {
	const groups = new Map<string, DiagnosticGroup>();
	for (const row of rows) {
		const key = JSON.stringify([row.severity, row.type ?? '', row.field ?? '', row.reason]);
		let group = groups.get(key);
		if (!group) {
			group = { severity: row.severity, reason: row.reason, type: row.type, versions: [], field: row.field, nodes: [], count: 0 };
			groups.set(key, group);
		}
		group.count++;
		if (row.typeVersion !== undefined && !group.versions.includes(row.typeVersion)) {
			group.versions.push(row.typeVersion);
			group.versions.sort((a, b) => a - b);
		}
		if (row.nodeId === undefined && !row.nodeName) continue;
		const seen = group.nodes.some((node) => (row.nodeId !== undefined ? node.id === row.nodeId : node.id === undefined && node.name === row.nodeName));
		if (!seen) group.nodes.push({ id: row.nodeId, name: row.nodeName || undefined });
	}
	return [...groups.values()];
}

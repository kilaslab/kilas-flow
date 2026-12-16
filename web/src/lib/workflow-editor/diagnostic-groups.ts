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
	/**
	 * What to use instead, for an import placeholder: the importer's advice,
	 * kept beside the reason rather than in it.
	 */
	replacement?: string;
	/**
	 * On an import issue saying a node arrived without its credential: the
	 * local credential types that can fill the gap, which the report offers
	 * to attach. Null or absent everywhere else.
	 */
	credentialTypes?: string[] | null;
};

/** A node a diagnostic group names, as the report shows it. */
export type DiagnosticNode = { id?: string; name?: string };

/**
 * Issues that say the same thing about different nodes, read once.
 *
 * A template with five Telegram nodes used to list the same "needs a
 * telegramApi credential" paragraph five times. A group is one cause (the
 * severity, the source type, the field, the reason and the suggestion) and
 * every node it hit, in the order the report listed them.
 */
export type DiagnosticGroup = {
	severity: DiagnosticRow['severity'];
	reason: string;
	/** The importer's suggestion for the group's nodes, when it made one. */
	replacement?: string;
	type?: string;
	/** The distinct source versions among the group's nodes, ascending. */
	versions: number[];
	field?: string;
	nodes: DiagnosticNode[];
	/** How many issues the group stands for, so the counts still add up. */
	count: number;
	/** The credential types the group's nodes can take to resolve it, when the importer named any. */
	credentialTypes?: string[];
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
		const key = JSON.stringify([row.severity, row.type ?? '', row.field ?? '', row.reason, row.replacement ?? '', row.credentialTypes ?? []]);
		let group = groups.get(key);
		if (!group) {
			group = { severity: row.severity, reason: row.reason, type: row.type, versions: [], field: row.field, nodes: [], count: 0 };
			if (row.replacement) group.replacement = row.replacement;
			if (row.credentialTypes && row.credentialTypes.length > 0) group.credentialTypes = [...row.credentialTypes];
			groups.set(key, group);
		}
		group.count++;
		// A version is a version of a type, and n8n has no version zero. The
		// importer stamps the node's type and version on every issue about a
		// node and leaves both off one about none; a report from an older
		// server carried a zero there, which read as "v0".
		if (row.type && row.typeVersion !== undefined && row.typeVersion > 0 && !group.versions.includes(row.typeVersion)) {
			group.versions.push(row.typeVersion);
			group.versions.sort((a, b) => a - b);
		}
		if (row.nodeId === undefined && !row.nodeName) continue;
		if (row.nodeId !== undefined) {
			if (group.nodes.some((node) => node.id === row.nodeId)) continue;
			// A connection row names its node without an id; the same node from
			// a row with an id is one node, and gets the id that makes it a link.
			const named = row.nodeName ? group.nodes.find((node) => node.id === undefined && node.name === row.nodeName) : undefined;
			if (named) named.id = row.nodeId;
			else group.nodes.push({ id: row.nodeId, name: row.nodeName || undefined });
		} else if (!group.nodes.some((node) => node.name === row.nodeName)) {
			group.nodes.push({ name: row.nodeName });
		}
	}
	return [...groups.values()];
}

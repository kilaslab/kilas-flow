import type { Document, Node } from '#lib/api/generated/models/index.js';

export type CanvasValidationIssue = {
	message: string;
	code?: string;
	nodeID?: string;
	connectionID?: string;
	/**
	 * The node parameter the issue is about, by key, when it is about one:
	 * the live required-field check sets it, and a server issue carries it in
	 * its location (`body/nodes/3/parameters/url`). Two issues about the same
	 * node and parameter say the same thing.
	 */
	parameter?: string;
	/** The credential type the issue is about, when a node lacks one (`body/nodes/3/credentials/postgres`). */
	credential?: string;
};

type ProblemError = {
	message?: unknown;
	location?: unknown;
	value?: unknown;
};

type ApiProblemError = {
	status?: unknown;
	problem?: { errors?: unknown };
};

/**
 * Turns the structured compiler problem returned by the API into canvas
 * locations. Keeping this at the HTTP boundary lets the editor stay generic:
 * it never needs node-type-specific validation rules.
 */
export function validationIssuesFromApiError(error: unknown): CanvasValidationIssue[] {
	if (!isApiProblemError(error) || error.status !== 422 || !Array.isArray(error.problem?.errors)) return [];

	return error.problem.errors.flatMap((detail) => {
		if (!isProblemError(detail) || typeof detail.message !== 'string' || detail.message === '') return [];
		const issue: CanvasValidationIssue = { message: detail.message };
		if (isIssueValue(detail.value)) {
			if (typeof detail.value.code === 'string') issue.code = detail.value.code;
			if (typeof detail.value.nodeId === 'string') issue.nodeID = detail.value.nodeId;
			if (typeof detail.value.connectionId === 'string') issue.connectionID = detail.value.connectionId;
		}
		const parameter = issue.nodeID ? parameterAt(detail.location) : undefined;
		if (parameter) issue.parameter = parameter;
		const credential = issue.nodeID && typeof detail.location === 'string' ? /^body\/nodes\/\d+\/credentials\/([^/]+)$/.exec(detail.location)?.[1] : undefined;
		if (credential) issue.credential = credential;
		// An issue about the workflow itself — no node, no connection, and for a
		// refused document no structured value at all — is still an issue.
		// Dropping it left the editor with nothing to show for a refusal the user
		// cannot see anywhere else.
		return [issue];
	});
}

/**
 * The parameter key a problem location points at: `body/nodes/3/parameters/url`
 * gives `url`. A location about the node's parameters as a whole, or about
 * anything else, gives none.
 */
function parameterAt(location: unknown): string | undefined {
	if (typeof location !== 'string') return undefined;
	const match = /^body\/nodes\/\d+\/parameters\/(.+)$/.exec(location);
	return match?.[1];
}

/**
 * Names the nodes an issue is about, where the server could only name an id.
 *
 * The compiler writes `node "ef4c6982-…" configuration is invalid…`, and a UUID
 * is not something a user can match to a tile on the canvas. The id is kept
 * when no node resolves it, because an unrecognised id is still evidence.
 */
export function withNodeNames(
	issues: CanvasValidationIssue[],
	nodes: Pick<Node, 'id' | 'name'>[] | null | undefined
): CanvasValidationIssue[] {
	if (!nodes || nodes.length === 0) return issues;
	const nameByID = new Map(nodes.filter((node) => node.id).map((node) => [node.id, node.name]));
	return issues.map((issue) => {
		const name = issue.nodeID ? nameByID.get(issue.nodeID) : undefined;
		if (!name) return issue;
		return { ...issue, message: replaceStandaloneID(issue.message, issue.nodeID!, name) };
	});
}

/**
 * The issues whose node or connection the document still has.
 *
 * A server answer is about the document it was given. A step deleted since is
 * not at fault any more, and an issue naming it pointed at nothing on the
 * canvas until the next save.
 */
export function issuesStillThere(issues: CanvasValidationIssue[], document: Pick<Document, 'nodes' | 'connections'>): CanvasValidationIssue[] {
	if (!issues.some((issue) => issue.nodeID || issue.connectionID)) return issues;
	const nodes = new Set((document.nodes ?? []).map((node) => node.id));
	const connections = new Set((document.connections ?? []).map((connection) => connection.id));
	return issues.filter(
		(issue) => (!issue.nodeID || nodes.has(issue.nodeID)) && (!issue.connectionID || connections.has(issue.connectionID))
	);
}

/**
 * Replaces an id only where it stands alone in the message: not preceded or
 * followed by a character an id or a word is made of. A node id is whatever the
 * author typed (`call` is one), so a plain substring replacement also rewrote
 * the `call` in `calls workflow` and in another node's name.
 */
function replaceStandaloneID(message: string, id: string, name: string): string {
	const escaped = id.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
	// A function replacement, so a `$&` or `$1` in the node's name stays text.
	return message.replace(new RegExp(`(?<![\\w.-])${escaped}(?![\\w.-])`, 'g'), () => name);
}

function isApiProblemError(value: unknown): value is ApiProblemError {
	return value !== null && typeof value === 'object';
}

function isProblemError(value: unknown): value is ProblemError {
	return value !== null && typeof value === 'object';
}

function isIssueValue(value: unknown): value is Record<string, unknown> {
	return value !== null && typeof value === 'object' && !Array.isArray(value);
}

/**
 * The workflow inside an n8n template download, or the value as it was.
 *
 * n8n's template site and its API hand a workflow back wrapped: the
 * template's own record (`{ id, name, workflow: { nodes, connections } }`),
 * sometimes inside one more `{ workflow: … }`. The importer reads `nodes` at
 * the top and answered "the workflow contains no nodes", although the file
 * holds a whole workflow. A value is unwrapped only while it has no `nodes`
 * of its own and its `workflow` is an object; anything else goes to the
 * importer unchanged, so the importer still judges what it is given.
 *
 * A list of one workflow, as n8n's own export command writes it, is that
 * workflow.
 *
 * The template's name is kept for a workflow that has none of its own, so a
 * template imports under its title instead of "Imported workflow".
 */
export function unwrapTemplate(value: unknown): { workflow: unknown; name: string | null } {
	// `n8n export:workflow --id` writes a list, of one.
	let current = Array.isArray(value) && value.length === 1 ? value[0] : value;
	let name: string | null = null;
	for (let depth = 0; depth < MAX_DEPTH && isEnvelope(current); depth++) {
		if (typeof current.name === 'string' && current.name.trim() !== '') name = current.name.trim();
		current = current.workflow;
	}
	if (current !== value && isRecord(current) && typeof current.name === 'string' && current.name.trim() !== '') {
		name = current.name.trim();
	}
	return { workflow: current, name: current === value ? null : name };
}

/** A template inside a response inside a file: more is not an envelope. */
const MAX_DEPTH = 3;

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isEnvelope(value: unknown): value is Record<string, unknown> & { workflow: Record<string, unknown> } {
	return isRecord(value) && !('nodes' in value) && isRecord(value.workflow);
}

import type { ImportAllCredential, ImportAllResource, ImportCredentialChoice, ImportFile } from '#lib/api/generated/models/index.js';

/**
 * What the import dialog does with an n8n export that holds several workflows:
 * it goes to the import that connects them, as it is. The browser only tells
 * whether there is more than one, for the server takes the files apart.
 */

/** Whether a parsed file is a list of workflows, in any form n8n writes one. */
export function holdsSeveral(value: unknown): boolean {
	if (Array.isArray(value)) return value.length !== 1 || holdsSeveral(value[0]);
	if (typeof value !== 'object' || value === null || 'nodes' in value) return false;
	return ('data' in value && Array.isArray(value.data)) || ('workflows' in value && Array.isArray(value.workflows));
}

/** A file as the import takes it. One that isn't JSON goes as its text, and the report says so. */
export function importFile(name: string | undefined, text: string): ImportFile {
	let content: unknown = text;
	try {
		content = JSON.parse(text.replace(/^\uFEFF/, ''));
	} catch {
		// Left as its text.
	}
	return { ...(name ? { name } : {}), content };
}

/** The key under which a pick for an n8n credential is kept. */
export function credentialKey(credential: Pick<ImportAllCredential, 'type' | 'name'>): string {
	return JSON.stringify([credential.type, credential.name]);
}

/** The picks as the request takes them, without those that were undone. */
export function credentialChoices(
	credentials: readonly Pick<ImportAllCredential, 'type' | 'name'>[],
	picked: Readonly<Record<string, string>>
): ImportCredentialChoice[] {
	return credentials.flatMap(({ type, name }) => {
		const credentialId = picked[credentialKey({ type, name })];
		return credentialId ? [{ type, name, credentialId }] : [];
	});
}

/** How many workflows were left out only because n8n has them archived. */
export function archivedCount(report: Pick<ImportAllResource, 'workflows'> | null): number {
	return (report?.workflows ?? []).filter((workflow) => workflow.archived && workflow.status === 'skipped').length;
}

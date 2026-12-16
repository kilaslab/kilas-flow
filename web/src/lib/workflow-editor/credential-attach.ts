import type { CredentialResource, Document } from '#lib/api/generated/models/index.js';

import type { DiagnosticGroup } from './diagnostic-groups.js';
import { updateNodeCredential } from './document.js';

/**
 * What an import report needs from the editor that owns the draft to attach
 * a credential to the nodes an entry names.
 *
 * The report never writes the document itself. Each call lands where a pick
 * in the node's own credential picker lands, so attaching from the report and
 * attaching from the node are one edit: undoable, unsaved until the draft is,
 * and limited to the credentials the picker would list. That list is what
 * the API answered for this session, which in an embedded editor is only what
 * the host lets it see.
 */
export type CredentialAttachHost = {
	/** The credentials the node pickers list for this session. */
	readonly credentials: readonly CredentialResource[];
	/** Whether the canvas takes edits; a read-only or previewed revision offers no action. */
	readonly locked: boolean;
	/** The credential types the node's own picker shows now, or null when the node is gone. */
	acceptedTypes(nodeID: string): readonly string[] | null;
	/** The credential id attached to the node for the type, or '' when none is. */
	attached(nodeID: string, typeID: string): string;
	/** The credential type's display name, falling back to its id. */
	typeName(typeID: string): string;
	/** Attaches the credential to each node for the type, as picking it in the node's picker does. */
	attach(nodeIDs: readonly string[], typeID: string, credentialID: string): void;
	/**
	 * Opens the editor's own "new credential" form for the type, and attaches
	 * what it makes to the nodes. Absent where the editor cannot make
	 * credentials in place (embedded, or before the types have loaded).
	 */
	create?: ((nodeIDs: readonly string[], typeID: string) => void) | null;
};

/** The credentials of one type an entry can attach, as its picker lists them. */
export type CredentialChoices = { typeID: string; typeName: string; credentials: CredentialResource[] };

/** What an entry can attach, and what it already has. */
export type CredentialAttachment = {
	/** The entry's nodes still on the canvas, which an attach writes to. */
	nodeIDs: string[];
	/** Each offered type with its listed credentials, in the importer's order. */
	choices: CredentialChoices[];
	/** Set once every node carries a credential of an offered type. */
	resolved: { typeID: string; credentialID: string; name: string } | null;
};

/**
 * The attach action for one report entry, or null when it has none.
 *
 * An entry offers it when the importer named the local types that fill the
 * gap and at least one of them is a type the nodes' own pickers show: the
 * report offers nothing a node's picker would not. A type every remaining
 * node shows is offered; nodes deleted since are left out, and an entry
 * whose nodes are all gone offers nothing.
 */
export function credentialAttachment(group: Pick<DiagnosticGroup, 'credentialTypes' | 'nodes'>, host: CredentialAttachHost | null): CredentialAttachment | null {
	if (!host || !group.credentialTypes?.length) return null;
	const nodeIDs: string[] = [];
	let types: string[] = [...new Set(group.credentialTypes)];
	for (const node of group.nodes) {
		if (!node.id || nodeIDs.includes(node.id)) continue;
		const accepted = host.acceptedTypes(node.id);
		if (accepted === null) continue;
		nodeIDs.push(node.id);
		types = types.filter((typeID) => accepted.includes(typeID));
	}
	if (nodeIDs.length === 0 || types.length === 0) return null;
	const choices = types.map((typeID) => ({
		typeID,
		typeName: host.typeName(typeID),
		credentials: host.credentials.filter((credential) => credential.type === typeID)
	}));
	return { nodeIDs, choices, resolved: resolvedBy(nodeIDs, types, host) };
}

function resolvedBy(nodeIDs: readonly string[], types: readonly string[], host: CredentialAttachHost): CredentialAttachment['resolved'] {
	let first: { typeID: string; credentialID: string } | null = null;
	for (const nodeID of nodeIDs) {
		const typeID = types.find((candidate) => host.attached(nodeID, candidate));
		if (!typeID) return null;
		first ??= { typeID, credentialID: host.attached(nodeID, typeID) };
	}
	if (!first) return null;
	const { credentialID } = first;
	const listed = host.credentials.find((credential) => credential.id === credentialID);
	return { ...first, name: listed?.name ?? credentialID };
}

/** The value of the picker entry that opens the "new credential" form for a type. */
export function newCredentialValue(typeID: string): string {
	return JSON.stringify([typeID, null]);
}

/** The value of the picker entry that attaches a credential. */
export function credentialValue(typeID: string, credentialID: string): string {
	return JSON.stringify([typeID, credentialID]);
}

/**
 * Acts on a pick from an entry's picker: attaches the credential, or opens
 * the form for a new one. A value that names a type the entry does not offer,
 * or a credential the session does not list, does nothing, so the report can
 * never attach what the node's own picker would not show.
 */
export function chooseCredential(value: string, attachment: CredentialAttachment, host: CredentialAttachHost): 'attached' | 'creating' | null {
	if (host.locked) return null;
	let parsed: unknown;
	try {
		parsed = JSON.parse(value);
	} catch {
		return null;
	}
	if (!Array.isArray(parsed) || parsed.length !== 2 || typeof parsed[0] !== 'string') return null;
	const [typeID, credentialID] = parsed as [string, unknown];
	const choice = attachment.choices.find((candidate) => candidate.typeID === typeID);
	if (!choice) return null;
	if (credentialID === null) {
		if (!host.create) return null;
		host.create(attachment.nodeIDs, typeID);
		return 'creating';
	}
	if (typeof credentialID !== 'string' || !choice.credentials.some((credential) => credential.id === credentialID)) return null;
	host.attach(attachment.nodeIDs, typeID, credentialID);
	return 'attached';
}

/**
 * The document with the credential attached to each node for the type, as a
 * pick in the node's picker leaves it. A node whose picker offers more than
 * one type signs in one way at a time, so choosing this type there detaches
 * the credentials of its other types; the same happens here. Nodes no longer
 * in the document are skipped.
 */
export function attachCredentialToNodes(
	document: Document,
	nodeIDs: readonly string[],
	typeID: string,
	credentialID: string,
	acceptedTypes: (nodeID: string) => readonly string[] | null
): Document {
	let next = document;
	for (const nodeID of nodeIDs) {
		const node = (next.nodes ?? []).find((candidate) => candidate.id === nodeID);
		if (!node) continue;
		const accepted = acceptedTypes(nodeID) ?? [];
		if (accepted.length > 1) {
			for (const other of accepted) {
				if (other !== typeID && (node.credentials as Record<string, string> | undefined)?.[other]) {
					next = updateNodeCredential(next, nodeID, other, '');
				}
			}
		}
		next = updateNodeCredential(next, nodeID, typeID, credentialID);
	}
	return next;
}

import { describe, expect, it, vi } from 'vitest';

import type { CredentialResource, Document } from '#lib/api/generated/models/index.js';

import {
	attachCredentialToNodes,
	chooseCredential,
	credentialAttachment,
	credentialValue,
	newCredentialValue,
	type CredentialAttachHost
} from './credential-attach.js';

/**
 * "Attach credential" on an import report entry: what it offers, what a pick
 * does, and when the entry reads as resolved. The host stands in for the
 * editor that owns the draft, holding the node credentials as a picker would.
 */

const credential = (id: string, type: string, name = id): CredentialResource => ({
	id,
	type,
	name,
	allowedDomains: null,
	createdAt: '2026-12-01T10:00:00Z',
	updatedAt: '2026-12-01T10:00:00Z',
	fields: {}
});

type Draft = Record<string, { accepts: string[]; credentials: Record<string, string> }>;

function host(draft: Draft, listed: CredentialResource[], options: { create?: boolean; locked?: boolean } = {}) {
	const attach = vi.fn((nodeIDs: readonly string[], typeID: string, credentialID: string) => {
		for (const nodeID of nodeIDs) draft[nodeID].credentials = { [typeID]: credentialID };
	});
	const create = vi.fn();
	const value: CredentialAttachHost = {
		credentials: listed,
		locked: options.locked ?? false,
		acceptedTypes: (nodeID) => draft[nodeID]?.accepts ?? null,
		attached: (nodeID, typeID) => draft[nodeID]?.credentials[typeID] ?? '',
		typeName: (typeID) => ({ telegramApi: 'Telegram', httpBearerAuth: 'HTTP Bearer Auth' })[typeID] ?? typeID,
		attach,
		create: options.create === false ? null : create
	};
	return { value, attach, create };
}

const listed = [credential('c_bot', 'telegramApi', 'Bot'), credential('c_bearer', 'httpBearerAuth', 'Bearer'), credential('c_bot2', 'telegramApi', 'Other bot')];
const entry = (nodes: string[], credentialTypes: string[] | undefined = ['telegramApi']) => ({
	credentialTypes,
	nodes: nodes.map((id) => ({ id, name: id }))
});

describe('credentialAttachment', () => {
	it('lists only the credentials of the type the importer named', () => {
		const { value } = host({ send: { accepts: ['telegramApi'], credentials: {} } }, listed);
		const attachment = credentialAttachment(entry(['send']), value);
		expect(attachment?.choices).toHaveLength(1);
		expect(attachment?.choices[0].typeID).toBe('telegramApi');
		expect(attachment?.choices[0].typeName).toBe('Telegram');
		expect(attachment?.choices[0].credentials.map((listedCredential) => listedCredential.id)).toEqual(['c_bot', 'c_bot2']);
		expect(attachment?.resolved).toBeNull();
	});

	it("offers a named type only where the node's own picker shows it", () => {
		// The model's picker shows the bearer credential but not the native type.
		const { value } = host({ model: { accepts: ['httpBearerAuth', 'openAiApi'], credentials: {} } }, listed);
		const attachment = credentialAttachment(entry(['model'], ['googlePalmApi', 'httpBearerAuth']), value);
		expect(attachment?.choices.map((choice) => choice.typeID)).toEqual(['httpBearerAuth']);
		// A node whose picker shows none of them offers nothing.
		const none = host({ model: { accepts: ['openAiApi'], credentials: {} } }, listed);
		expect(credentialAttachment(entry(['model'], ['googlePalmApi']), none.value)).toBeNull();
	});

	it('offers nothing without named types, without a host, or once every node is gone', () => {
		const { value } = host({ send: { accepts: ['telegramApi'], credentials: {} } }, listed);
		expect(credentialAttachment(entry(['send'], []), value)).toBeNull();
		expect(credentialAttachment(entry(['send']), null)).toBeNull();
		expect(credentialAttachment(entry(['deleted']), value)).toBeNull();
		// A node deleted since is left out; the others still attach.
		expect(credentialAttachment(entry(['deleted', 'send']), value)?.nodeIDs).toEqual(['send']);
	});

	it('lists only what the session lists, as an embedded picker does', () => {
		const { value } = host({ send: { accepts: ['telegramApi'], credentials: {} } }, [credential('c_host', 'telegramApi')], { create: false });
		const attachment = credentialAttachment(entry(['send']), value);
		expect(attachment?.choices[0].credentials.map((listedCredential) => listedCredential.id)).toEqual(['c_host']);
	});
});

describe('attaching from the report', () => {
	it('attaches the picked credential to every node of the entry, and the entry then reads as resolved', () => {
		const draft: Draft = { a: { accepts: ['telegramApi'], credentials: {} }, b: { accepts: ['telegramApi'], credentials: {} } };
		const { value, attach } = host(draft, listed);
		const before = credentialAttachment(entry(['a', 'b']), value)!;
		expect(chooseCredential(credentialValue('telegramApi', 'c_bot'), before, value)).toBe('attached');
		expect(attach).toHaveBeenCalledWith(['a', 'b'], 'telegramApi', 'c_bot');
		const after = credentialAttachment(entry(['a', 'b']), value);
		expect(after?.resolved).toEqual({ typeID: 'telegramApi', credentialID: 'c_bot', name: 'Bot' });
	});

	it('is not resolved while one of its nodes still has no credential', () => {
		const draft: Draft = { a: { accepts: ['telegramApi'], credentials: { telegramApi: 'c_bot' } }, b: { accepts: ['telegramApi'], credentials: {} } };
		expect(credentialAttachment(entry(['a', 'b']), host(draft, listed).value)?.resolved).toBeNull();
	});

	it("opens the editor's own new-credential form for the type, for the entry's nodes", () => {
		const { value, create, attach } = host({ send: { accepts: ['telegramApi'], credentials: {} } }, []);
		const attachment = credentialAttachment(entry(['send']), value)!;
		expect(chooseCredential(newCredentialValue('telegramApi'), attachment, value)).toBe('creating');
		expect(create).toHaveBeenCalledWith(['send'], 'telegramApi');
		expect(attach).not.toHaveBeenCalled();
		// Where the editor makes no credentials (embedded), the entry cannot either.
		const embedded = host({ send: { accepts: ['telegramApi'], credentials: {} } }, [], { create: false });
		expect(chooseCredential(newCredentialValue('telegramApi'), credentialAttachment(entry(['send']), embedded.value)!, embedded.value)).toBeNull();
	});

	it('refuses a credential the session does not list, a type the entry does not offer, and a locked canvas', () => {
		const { value, attach } = host({ send: { accepts: ['telegramApi', 'httpBearerAuth'], credentials: {} } }, listed);
		const attachment = credentialAttachment(entry(['send']), value)!;
		expect(chooseCredential(credentialValue('telegramApi', 'c_elsewhere'), attachment, value)).toBeNull();
		expect(chooseCredential(credentialValue('httpBearerAuth', 'c_bearer'), attachment, value)).toBeNull();
		expect(chooseCredential('not json', attachment, value)).toBeNull();
		const locked = host({ send: { accepts: ['telegramApi'], credentials: {} } }, listed, { locked: true });
		expect(chooseCredential(credentialValue('telegramApi', 'c_bot'), credentialAttachment(entry(['send']), locked.value)!, locked.value)).toBeNull();
		expect(attach).not.toHaveBeenCalled();
		expect(locked.attach).not.toHaveBeenCalled();
	});
});

describe('attachCredentialToNodes', () => {
	const document: Document = {
		name: 'Imported',
		nodes: [
			{ id: 'a', name: 'A', type: 'kilasflow.telegram', typeVersion: 1.2, position: [0, 0], parameters: {} },
			{ id: 'm', name: 'M', type: 'kilasflow.chatModel', typeVersion: 1, position: [0, 0], parameters: {}, credentials: { openAiApi: 'c_old' } }
		],
		connections: []
	} as unknown as Document;

	it("writes each node's credential as its picker does, one way at a time", () => {
		const accepts: Record<string, string[]> = { a: ['telegramApi'], m: ['openAiApi', 'httpBearerAuth'] };
		const next = attachCredentialToNodes(document, ['a', 'm', 'gone'], 'httpBearerAuth', 'c_bearer', (nodeID) => accepts[nodeID] ?? null);
		const nodes = Object.fromEntries((next.nodes ?? []).map((node) => [node.id, node.credentials]));
		expect(nodes.a).toEqual({ httpBearerAuth: 'c_bearer' });
		// The model signs in one way at a time, so its other credential goes.
		expect(nodes.m).toEqual({ httpBearerAuth: 'c_bearer' });
		expect(document.nodes?.[1].credentials).toEqual({ openAiApi: 'c_old' });
	});
});

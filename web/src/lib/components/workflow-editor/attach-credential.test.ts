import type { ComponentProps } from 'svelte';
import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { CredentialResource } from '#lib/api/generated/models/index.js';
import type { DiagnosticRow } from '#lib/workflow-editor/diagnostic-groups.js';
import { credentialAttachment, type CredentialAttachHost } from '#lib/workflow-editor/credential-attach.js';

import AttachCredential from './attach-credential.svelte';
import DiagnosticsSection from './diagnostics-section.svelte';

/**
 * The "Attach credential" action on an import report entry, as the report
 * renders it: the button, the picker it opens, and the entry once resolved.
 */

const credential = (id: string, type: string, name: string): CredentialResource => ({
	id,
	type,
	name,
	allowedDomains: null,
	createdAt: '2026-12-01T10:00:00Z',
	updatedAt: '2026-12-01T10:00:00Z',
	fields: {}
});

const listed = [credential('c_bot', 'telegramApi', 'Support bot'), credential('c_slack', 'slackApi', 'Workspace Slack'), credential('c_bot2', 'telegramApi', 'Alerts bot')];

function host(attached: Record<string, string> = {}, options: { create?: boolean; locked?: boolean; credentials?: CredentialResource[] } = {}): CredentialAttachHost {
	return {
		credentials: options.credentials ?? listed,
		locked: options.locked ?? false,
		acceptedTypes: (nodeID) => (nodeID === 'send' || nodeID === 'reply' ? ['telegramApi'] : null),
		attached: (nodeID, typeID) => (typeID === 'telegramApi' ? (attached[nodeID] ?? '') : ''),
		typeName: (typeID) => (typeID === 'telegramApi' ? 'Telegram' : typeID),
		attach() {},
		create: options.create === false ? null : () => {}
	};
}

const group = { credentialTypes: ['telegramApi'], nodes: [{ id: 'send', name: 'Send' }] };

function html(props: Partial<ComponentProps<typeof AttachCredential>> & { host: CredentialAttachHost }): string {
	const attachment = credentialAttachment(group, props.host);
	if (!attachment) throw new Error('no attachment');
	return render(AttachCredential, { props: { attachment, nodesLabel: 'Send', ...props } }).body.replace(/<!--.*?-->/g, '');
}

describe('attach credential', () => {
	it('offers the action as a button until it is pressed', () => {
		const markup = html({ host: host() });
		expect(markup).toContain('data-testid="attach-credential"');
		expect(markup).toContain('Attach credential');
		expect(markup).toContain('aria-label="Attach a credential to Send"');
		expect(markup).toContain('aria-expanded="false"');
		expect(markup).not.toContain('<select');
	});

	it('lists only credentials of the matching type, then the editor\'s own "new" entry', () => {
		const markup = html({ host: host(), open: true });
		expect(markup).toMatch(/<label[^>]*>Credential to attach<\/label>/);
		expect(markup).toContain('Support bot');
		expect(markup).toContain('Alerts bot');
		expect(markup).not.toContain('Workspace Slack');
		expect(markup).toContain('data-testid="attach-credential-new"');
		expect(markup).toContain('New Telegram credential…');
		expect(markup.indexOf('Alerts bot')).toBeLessThan(markup.indexOf('New Telegram credential…'));
	});

	it('offers no "new" entry where the editor makes no credentials, as in an embed', () => {
		const markup = html({ host: host({}, { create: false }), open: true });
		expect(markup).toContain('Support bot');
		expect(markup).not.toContain('data-testid="attach-credential-new"');
	});

	it('points to the create flow when the session has no credential of the type', () => {
		const markup = html({ host: host({}, { credentials: [] }), open: true });
		expect(markup).toContain('No Telegram credential yet.');
		expect(markup).toContain('data-testid="attach-credential-create"');
		const embedded = html({ host: host({}, { credentials: [], create: false }), open: true });
		expect(embedded).toContain('No Telegram credential yet.');
		expect(embedded).not.toContain('data-testid="attach-credential-create"');
	});

	it('reads as resolved once the node carries a credential of the type', () => {
		const markup = html({ host: host({ send: 'c_bot' }) });
		expect(markup).toContain('data-credential-resolved');
		expect(markup).toContain('Support bot is attached. Save the workflow to keep it.');
		expect(markup).toContain('Change');
		expect(markup).not.toContain('data-testid="attach-credential"');
	});

	it('offers no action on a locked canvas, and still says what is attached', () => {
		expect(html({ host: host({}, { locked: true }) })).not.toContain('<button');
		const resolved = html({ host: host({ send: 'c_bot' }, { locked: true }) });
		expect(resolved).toContain('Support bot is attached.');
		expect(resolved).not.toContain('<button');
	});
});

describe('the report entry with an attach action', () => {
	const unbound = (id: string, name: string): DiagnosticRow => ({
		severity: 'blocking',
		nodeId: id,
		nodeName: name,
		type: 'n8n-nodes-base.telegram',
		typeVersion: 1.2,
		field: 'credentials',
		reason: 'this node used telegramApi "bot" in n8n.',
		credentialTypes: ['telegramApi']
	});

	function section(credentialHost: CredentialAttachHost | null): string {
		return render(DiagnosticsSection, { props: { issues: [unbound('send', 'Send'), unbound('reply', 'Reply')], emptyNote: '', credentialHost } }).body.replace(/<!--.*?-->/g, '');
	}

	it('offers the action only where the report sits beside an editable draft', () => {
		expect(section(host())).toContain('data-testid="attach-credential"');
		expect(section(null)).not.toContain('data-credential-attach');
	});

	it('marks the entry resolved once every node it names has the credential', () => {
		const half = section(host({ send: 'c_bot' }));
		expect(half).not.toContain('data-resolved');
		const all = section(host({ send: 'c_bot', reply: 'c_bot2' }));
		expect(all).toContain('data-resolved="true"');
		expect(all).toContain('data-diagnostic-resolved');
		expect(all).toContain('Resolved');
	});
});

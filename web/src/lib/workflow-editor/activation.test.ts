import { describe, expect, it } from 'vitest';

import { setLocale } from '#lib/i18n/locale.svelte.js';

import type { ActivationNotice, Node } from '#lib/api/generated/models/index.js';
import { ApiError, ServerUnreachableError } from '#lib/api/http.js';
import {
	activationFailure,
	activationNotices,
	copyableURL,
	dismissNotice,
	hasUnpublishedChanges
} from './activation';

// The exact sentence packs/waha/manifest-202502.json declares, with the route
// substituted in the way GatedLifecycle.ActivationNotice substitutes it.
const wahaNotice: ActivationNotice = {
	nodeId: 'trigger',
	nodeType: 'kilasflow.waha.trigger',
	message:
		'WAHA is not configured to deliver here yet. Add https://flows.example.test/webhook/abc123 to this session\'s webhook configuration, or turn on "Register this URL with WAHA" and activate again.'
};

const nodes: Node[] = [
	{
		id: 'trigger',
		name: 'WhatsApp message received',
		type: 'kilasflow.waha.trigger',
		typeVersion: 202502,
		position: { x: 0, y: 0 }
	}
];

describe('activationNotices', () => {
	it('names the notice after the node the user named on the canvas', () => {
		const [notice] = activationNotices([wahaNotice], nodes);
		expect(notice.nodeName).toBe('WhatsApp message received');
	});

	it('says a data table notice in the language of the editor, the column type included', () => {
		const notice = {
			nodeId: 'trigger',
			nodeType: 'kilasflow.datastore',
			message: 'the column "tanggal" takes a date, and the text "besok" is not that: change it, or this step fails each time it runs'
		};
		setLocale('id');
		expect(activationNotices([notice], nodes)[0].message).toBe('Kolom "tanggal" harus berisi tanggal, dan teks "besok" tidak cocok. Ganti isinya, kalau tidak langkah ini gagal setiap kali jalan');
		setLocale('en');
		expect(activationNotices([notice], nodes)[0].message).toBe('The column "tanggal" takes a date, and the text "besok" does not fit. Change it, or this step fails each time it runs');
	});

	it('falls back to the node ID when the notice is about a node the document does not hold', () => {
		const [notice] = activationNotices([{ ...wahaNotice, nodeId: 'trigger_2' }], nodes);
		expect(notice.nodeName).toBe('trigger_2');
	});

	it('falls back to the node type when the server named no node at all', () => {
		const [notice] = activationNotices([{ ...wahaNotice, nodeId: '' }], nodes);
		expect(notice.nodeName).toBe('kilasflow.waha.trigger');
	});

	it('offers the URL a WAHA notice tells the user to paste', () => {
		const [notice] = activationNotices([wahaNotice], nodes);
		expect(notice.url).toBe('https://flows.example.test/webhook/abc123');
	});

	it('shows nothing for a workflow whose triggers needed nothing', () => {
		expect(activationNotices([], nodes)).toEqual([]);
	});

	it('shows nothing when the response omitted the notices array', () => {
		expect(activationNotices(null, nodes)).toEqual([]);
		expect(activationNotices(undefined, nodes)).toEqual([]);
	});

	it('reads a document that carries no nodes without failing', () => {
		const [notice] = activationNotices([wahaNotice], null);
		expect(notice.nodeName).toBe('trigger');
	});

	it('gives two notices from the same node keys that can be dismissed apart', () => {
		const both = activationNotices([wahaNotice, { ...wahaNotice, message: 'Something else.' }], nodes);
		expect(new Set(both.map((notice) => notice.key)).size).toBe(2);
	});
});

describe('dismissNotice', () => {
	it('leaves the other notices from the same activation standing', () => {
		const both = activationNotices([wahaNotice, { ...wahaNotice, message: 'Something else.' }], nodes);
		const remaining = dismissNotice(both, both[0].key);
		expect(remaining).toHaveLength(1);
		expect(remaining[0].message).toBe('Something else.');
	});
});

describe('copyableURL', () => {
	it('pulls the URL out of the sentence the notice states it in', () => {
		expect(copyableURL('Add https://flows.example.test/webhook/abc123 to the session.')).toBe(
			'https://flows.example.test/webhook/abc123'
		);
	});

	it('drops the full stop from a URL that ends the sentence', () => {
		expect(copyableURL('Paste https://flows.example.test/webhook/abc123.')).toBe(
			'https://flows.example.test/webhook/abc123'
		);
	});

	it('drops the closing bracket from a URL stated inside one', () => {
		expect(copyableURL('The route (https://flows.example.test/webhook/abc123) is not registered.')).toBe(
			'https://flows.example.test/webhook/abc123'
		);
	});

	it('keeps a query string intact', () => {
		expect(copyableURL('Use https://flows.example.test/webhook/abc?token=xyz&mode=push now.')).toBe(
			'https://flows.example.test/webhook/abc?token=xyz&mode=push'
		);
	});

	it('offers nothing to copy when the notice names no URL', () => {
		expect(copyableURL('Connect a credential to this trigger before activating it.')).toBeNull();
	});

	it('offers nothing to copy for a bare scheme nobody could paste anywhere', () => {
		expect(copyableURL('Configure https:// somewhere else.')).toBeNull();
	});
});

describe('activationFailure', () => {
	it('says the workflow was left inactive when a trigger could not register', () => {
		const failure = activationFailure(new ApiError(502, 'waha: setWebhook returned 401'));
		expect(failure).toContain('left inactive');
		expect(failure).toContain('waha: setWebhook returned 401');
	});

	it('reports any other activation failure in the server\'s own sentence', () => {
		expect(activationFailure(new ApiError(404, 'Workflow not found'))).toBe('Workflow not found');
	});

	it('reports a failure that never reached the server', () => {
		expect(activationFailure(new ServerUnreachableError(new TypeError('Failed to fetch')))).toBe(
			'The server could not be reached. Check your connection and try again.'
		);
	});
});

describe('activationFailure for a refused document', () => {
	const nodes = ['Trigger', 'Reply', 'Save', 'Tag'].map((name, index) => ({ id: `n${index}`, name })) as unknown as Node[];
	const refused = (...ids: (string | undefined)[]) =>
		new ApiError(422, 'workflow validation failed', {
			errors: ids.map((nodeId) => ({ message: 'workflow graph must contain at least one trigger root', value: { code: 'graph.invalid_topology', nodeId } }))
		} as ConstructorParameters<typeof ApiError>[2]);

	it('names the steps to fix, each once', () => {
		const failure = activationFailure(refused('n1', 'n2', 'n1'), nodes);
		expect(failure).toContain('"Reply", "Save"');
		expect(failure).not.toContain('validation failed');
	});

	it('counts the steps past the third', () => {
		const failure = activationFailure(refused('n0', 'n1', 'n2', 'n3'), nodes);
		expect(failure).toContain('"Trigger", "Reply", "Save" and 1 more');
	});

	it('says what is wrong when it is about no step', () => {
		expect(activationFailure(refused(undefined), nodes)).toBe('This workflow needs a trigger to start it');
	});
});

describe('hasUnpublishedChanges', () => {
	const workflow = (active: boolean, serving: string | undefined, latest: string) =>
		({ active, activeVersion: serving ? { id: serving } : undefined, latestVersion: { id: latest } }) as unknown as Parameters<typeof hasUnpublishedChanges>[0];

	it('is true only of an active workflow that runs an older revision', () => {
		expect(hasUnpublishedChanges(workflow(true, 'v1', 'v2'))).toBe(true);
		expect(hasUnpublishedChanges(workflow(true, 'v2', 'v2'))).toBe(false);
		// A deactivated workflow keeps the revision it last ran.
		expect(hasUnpublishedChanges(workflow(false, 'v1', 'v2'))).toBe(false);
		expect(hasUnpublishedChanges(workflow(false, undefined, 'v1'))).toBe(false);
		expect(hasUnpublishedChanges(null)).toBe(false);
	});
});

import { readFileSync } from 'node:fs';

import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { CredentialResource, PropertyDefinition } from '#lib/api/generated/models/index.js';
import { credentialAttachment, type CredentialAttachHost } from '#lib/workflow-editor/credential-attach.js';

import AttachCredential from './attach-credential.svelte';
import PropertyField from './property-field.svelte';

/**
 * FEAT-f3hx3a in the editor: the inspector's selects, the workflow settings
 * dialog, the run data pager, the import report's credential picker and the
 * embed's run filters are the styled select (OptionSelect) the dashboard
 * uses, not native `<select>`s.
 *
 * Unlike property-field.test.ts, nothing is mocked here: this renders the
 * real trigger, which is what a reader and a test find on the page.
 */

/** Server-rendered markup, hydration markers removed. */
const html = (body: string) => body.replace(/<!--.*?-->/g, '');

const field = (property: PropertyDefinition, value: unknown) => html(render(PropertyField, { props: { property, value, onChange() {} } }).body);

/** The opening tag of the button that carries `attribute`. */
const trigger = (markup: string, attribute: string) => markup.match(new RegExp(`<button[^>]*${attribute}[^>]*>`))?.[0] ?? '';

const RESOURCE: PropertyDefinition = {
	key: 'resource',
	label: 'Resource',
	kind: 'options',
	required: false,
	options: [
		{ label: 'Message', value: 'message' },
		{ label: 'Mailbox', value: 'mailbox' }
	]
};

describe('an options property in the inspector', () => {
	it('is a combobox button named by the field\'s label, showing the chosen option and carrying its value', () => {
		const markup = field(RESOURCE, 'mailbox');
		expect(markup).not.toMatch(/<select[\s>]/);
		const target = markup.match(/<label[^>]*for="(property-[^"]+)"/)?.[1];
		expect(target).toBeDefined();
		const button = trigger(markup, `id="${target}"`);
		expect(button).toContain('role="combobox"');
		expect(button).toContain('aria-haspopup="listbox"');
		expect(button).toContain('aria-expanded="false"');
		expect(button).toContain('data-value="mailbox"');
		expect(markup).toMatch(/<span data-slot="select-value"[^>]*>Mailbox<\/span>/);
	});

	it('shows a stored value the list does not hold as itself, not as the first option', () => {
		const markup = field(RESOURCE, 'legacy');
		expect(trigger(markup, 'data-value="legacy"')).toContain('role="combobox"');
		expect(markup).toMatch(/<span data-slot="select-value"[^>]*>legacy<\/span>/);
	});

	// The canvas library deletes the selected nodes on Backspace and Delete
	// from a window listener that spares only native fields and `.nokey`.
	it('keeps Backspace and Delete from the canvas, as a native select did', () => {
		const button = trigger(field(RESOURCE, 'mailbox'), 'role="combobox"');
		expect(button).toMatch(/class="[^"]*\bnokey\b/);
	});

	it('mounts no list while closed: the inspector pays for its options only once one is opened', () => {
		const markup = field(RESOURCE, 'mailbox');
		expect(markup).not.toContain('role="listbox"');
		expect(markup).not.toContain('role="option"');
		expect(markup).not.toContain('Message');
	});
});

describe('the other selects a property draws', () => {
	it('a conditions row: the combinator, the type and the operator, each named and holding its value', () => {
		const CONDITIONS: PropertyDefinition = { key: 'conditions', label: 'Conditions', kind: 'conditions', required: false };
		const markup = field(CONDITIONS, { combinator: 'or', conditions: [{ leftValue: '={{ $json.n }}', operator: { type: 'number', operation: 'gt' }, rightValue: '1' }], options: { caseSensitive: true } });
		expect(markup).not.toMatch(/<select[\s>]/);
		expect(trigger(markup, 'aria-label="Conditions combinator"')).toContain('data-value="or"');
		expect(trigger(markup, 'aria-label="Conditions type 1"')).toContain('data-value="number"');
		expect(trigger(markup, 'aria-label="Conditions operator 1"')).toContain('data-value="gt"');
	});

	it('a Set row: the type and a boolean value', () => {
		const FIELDS: PropertyDefinition = { key: 'fields', label: 'Fields', kind: 'assignmentCollection', required: false };
		const markup = field(FIELDS, { assignments: [{ id: 'a', name: 'paid', type: 'boolean', value: true }] });
		expect(markup).not.toMatch(/<select[\s>]/);
		expect(trigger(markup, 'aria-label="Fields field type"')).toContain('data-value="boolean"');
		expect(trigger(markup, 'aria-label="Fields field value"')).toContain('data-value="true"');
	});

	it('a resource locator: the mode, and the value picked from a list', () => {
		const TABLE: PropertyDefinition = {
			key: 'table',
			label: 'Table',
			kind: 'resourceLocator',
			required: true,
			modes: [
				{ name: 'list', label: 'From list', kind: 'options', placeholder: 'Choose a table' },
				{ name: 'name', label: 'By name', kind: 'string' }
			]
		};
		const markup = field(TABLE, { __rl: true, mode: 'list', value: '' });
		expect(markup).not.toMatch(/<select[\s>]/);
		expect(trigger(markup, 'aria-label="Table mode"')).toContain('data-value="list"');
		const target = markup.match(/<label[^>]*for="(property-[^"]+)"/)?.[1];
		const value = trigger(markup, `id="${target}"`);
		expect(value).toContain('data-value=""');
		// The empty choice is a value, shown by its label, not a placeholder.
		expect(markup).toMatch(/<span data-slot="select-value"[^>]*>Choose a table<\/span>/);
	});

	it('a collection\'s "Add option", which shows that label whatever was added', () => {
		const OPTIONS: PropertyDefinition = {
			key: 'options',
			label: 'Options',
			kind: 'collection',
			required: false,
			fields: [
				{ key: 'connectionTimeout', label: 'Connection timeout', kind: 'number', required: false, default: 30 },
				{ key: 'queryBatching', label: 'Query batching', kind: 'string', required: false }
			]
		};
		const markup = field(OPTIONS, { connectionTimeout: 10 });
		expect(markup).not.toMatch(/<select[\s>]/);
		expect(trigger(markup, 'aria-label="Add Options"')).toContain('data-value=""');
		expect(markup).toMatch(/<span data-slot="select-value"[^>]*>\+ Add option<\/span>/);
	});
});

describe('the import report\'s credential picker', () => {
	const credential = (id: string, name: string): CredentialResource => ({
		id,
		type: 'telegramApi',
		name,
		allowedDomains: null,
		createdAt: '2026-12-01T10:00:00Z',
		updatedAt: '2026-12-01T10:00:00Z',
		fields: {}
	});
	const host: CredentialAttachHost = {
		credentials: [credential('c_bot', 'Support bot')],
		locked: false,
		acceptedTypes: () => ['telegramApi'],
		attached: () => '',
		typeName: () => 'Telegram',
		attach() {},
		create: () => {}
	};

	it('is a combobox its label names, on "Choose a credential…"', () => {
		const attachment = credentialAttachment({ credentialTypes: ['telegramApi'], nodes: [{ id: 'send', name: 'Send' }] }, host);
		if (!attachment) throw new Error('no attachment');
		const markup = html(render(AttachCredential, { props: { attachment, host, nodesLabel: 'Send', open: true } }).body);
		expect(markup).not.toMatch(/<select[\s>]/);
		const target = markup.match(/<label[^>]*for="([^"]+)"[^>]*>Credential to attach<\/label>/)?.[1];
		expect(target).toBeDefined();
		const button = trigger(markup, `id="${target}"`);
		expect(button).toContain('role="combobox"');
		expect(button).toContain('data-testid="attach-credential-select"');
		expect(button).toContain('data-value=""');
		expect(markup).toMatch(/<span data-slot="select-value"[^>]*>Choose a credential…<\/span>/);
	});
});

// The components whose selects are not reachable by a server render (a
// dialog's content, the embed's route state, the run data pane's pager) are
// held by their source: no native select left, the styled one in its place.
describe('no native select is left in the editor or the embed', () => {
	const converted = [
		'./workflow-settings-dialog.svelte',
		'./run-data-pane.svelte',
		'./property-field.svelte',
		'./properties-panel.svelte',
		'./attach-credential.svelte',
		'../../embed/embed-executions.svelte'
	];

	it.each(converted)('%s draws the styled select', (path) => {
		const source = readFileSync(new URL(path, import.meta.url), 'utf8');
		expect(source).not.toMatch(/<select[\s>]/);
		expect(source).toContain('<OptionSelect');
	});

	it('keeps the settings dialog\'s ids, so each label still names its select', () => {
		const source = readFileSync(new URL('./workflow-settings-dialog.svelte', import.meta.url), 'utf8');
		for (const id of ['workflow-setting-error-workflow', 'workflow-setting-timezone']) {
			expect(source).toContain(`<label for="${id}"`);
			expect(source).toMatch(new RegExp(`<OptionSelect id="${id}"`));
		}
		expect(source.match(/<OptionSelect id="workflow-setting-\{row\.field\}"/g)).toHaveLength(2);
	});

	it('keeps the embed filters\' ids, which its labels and specs name', () => {
		const source = readFileSync(new URL('../../embed/embed-executions.svelte', import.meta.url), 'utf8');
		expect(source).toMatch(/<OptionSelect id="embed-run-status"/);
		expect(source).toMatch(/<OptionSelect id="embed-run-trigger"/);
	});

	it('raises the import report picker\'s list above the report\'s credential dialog', () => {
		const source = readFileSync(new URL('./attach-credential.svelte', import.meta.url), 'utf8');
		expect(source).toContain("const POPUP_ABOVE_REPORT = 'z-[70]';");
		expect(source).toMatch(/<OptionSelect[^/]*contentClass="\{POPUP_ABOVE_REPORT\} max-w-96"/);
	});
});

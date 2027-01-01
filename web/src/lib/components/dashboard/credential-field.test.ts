import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { Field } from '#lib/api/generated/models/index.js';

import CredentialField from './credential-field.svelte';

// A file of its own: the closest test, workflow-editor/property-field.test.ts,
// renders the node parameter field, a different component with a different
// value type; the credential form had no component test to extend.

/** The field's server-rendered markup, hydration markers removed. */
function html(field: Field, value: string, extra: { stored?: boolean; error?: string } = {}): string {
	const rendered = render(CredentialField, { props: { field, value, onChange() {}, ...extra } });
	return rendered.body.replace(/<!--.*?-->/g, '');
}

const base = { required: false, secret: false } as const;

describe('a credential field renders the control its kind names (FEAT-wcr6en)', () => {
	// FEAT-f3hx3a: the select is the dashboard's styled one (OptionSelect), a
	// combobox button the label names, so its list follows the dark theme.
	const sslMode: Field = {
		...base,
		key: 'sslMode',
		label: 'SSL mode',
		kind: 'options',
		default: 'verify-full',
		options: [
			{ label: 'verify-full', value: 'verify-full' },
			{ label: 'disable', value: 'disable' }
		]
	};
	const trigger = (markup: string) => markup.match(/<button[^>]*>/)?.[0] ?? '';
	const shown = (markup: string) => markup.match(/<span data-slot="select-value"[^>]*>([^<]*)<\/span>/)?.[1];

	it('renders an options field as a labelled styled select showing the stored value', () => {
		const markup = html(sslMode, 'disable');
		expect(markup).toMatch(/<label[^>]*for="credential-field-sslMode"/);
		expect(markup).not.toContain('<select');
		expect(trigger(markup)).toContain('id="credential-field-sslMode"');
		expect(trigger(markup)).toContain('role="combobox"');
		expect(trigger(markup)).toContain('data-value="disable"');
		expect(shown(markup)).toBe('disable');
		expect(markup).not.toContain('type="text"');
	});

	it('shows the default for an empty options field, and keeps a stored value the list does not name', () => {
		const field: Field = { ...sslMode, options: [{ label: 'verify-full', value: 'verify-full' }] };
		expect(trigger(html(field, ''))).toContain('data-value="verify-full"');
		const legacy = html(field, 'prefer');
		expect(trigger(legacy)).toContain('data-value="prefer"');
		expect(shown(legacy)).toBe('prefer (saved value)');
	});

	it('offers an empty "Choose…" only while a field with no default has nothing chosen', () => {
		const noDefault: Field = { ...sslMode, default: undefined };
		const empty = html({ ...noDefault, required: true }, '');
		expect(trigger(empty)).toContain('data-value=""');
		expect(shown(empty)).toBe('Choose…');
		// Shown as a value, not as a placeholder: the prefix keeps it chosen.
		expect(trigger(empty)).not.toMatch(/\sdata-placeholder(=|\s|>)/);
		const chosen = html({ ...noDefault, required: true }, 'disable');
		expect(shown(chosen)).toBe('disable');
	});

	it('ties required, the refusal and the description to the select trigger', () => {
		const markup = html({ ...sslMode, required: true, description: 'How the connection is encrypted.' }, '', { error: 'Choose SSL mode.' });
		const button = trigger(markup);
		expect(button).toContain('aria-required="true"');
		expect(button).toContain('aria-invalid="true"');
		expect(button).toContain('aria-describedby="credential-field-sslMode-error credential-field-sslMode-description"');
		const optional = trigger(html(sslMode, ''));
		expect(optional).not.toMatch(/\saria-required=/);
		expect(optional).not.toMatch(/\saria-invalid=/);
	});

	it('renders a number field as a number input', () => {
		const markup = html({ ...base, key: 'port', label: 'Port', kind: 'number', default: '5432' }, '6543');
		expect(markup).toMatch(/<input[^>]*type="number"/);
		expect(markup).toMatch(/<input[^>]*value="6543"/);
	});

	it('renders a boolean field as a switch named by its label, on for the default an empty field means', () => {
		const field: Field = { ...base, key: 'secure', label: 'SSL/TLS', kind: 'boolean', default: 'true' };
		const markup = html(field, '');
		expect(markup).toMatch(/role="switch"/);
		expect(markup).toMatch(/aria-labelledby="credential-field-secure-label"/);
		expect(markup).toMatch(/aria-checked="true"/);
		expect(html(field, 'false')).toMatch(/aria-checked="false"/);
	});

	it('renders a JSON field as a readable multi-line editor even when it is a secret', () => {
		const markup = html(
			{ key: 'json', label: 'JSON', kind: 'json', required: true, secret: true, masked: true },
			'{"headers":{}}'
		);
		expect(markup).toContain('<textarea');
		expect(markup).not.toContain('type="password"');
		expect(markup).toMatch(/role="group"[^>]*aria-labelledby="credential-field-json-label"/);
	});

	it('says a stored JSON secret is stored without showing it', () => {
		const markup = html({ key: 'json', label: 'JSON', kind: 'json', required: true, secret: true }, '', { stored: true });
		expect(markup).toContain('A value is stored and is not shown.');
		expect(markup).toMatch(/aria-describedby="[^"]*credential-field-json-stored/);
	});

	it('renders a multi-line field as a text area', () => {
		const markup = html({ ...base, key: 'publicKey', label: 'Public key', kind: 'multiline' }, '-----BEGIN PUBLIC KEY-----');
		expect(markup).toMatch(/<textarea[^>]*id="credential-field-publicKey"/);
	});

	it('draws a secret multi-line field as dots, in a box that keeps its line breaks', () => {
		const key: Field = { key: 'privateKey', label: 'Private key', kind: 'multiline', required: true, secret: true, masked: true };
		const box = (markup: string) => /<textarea[^>]*>/.exec(markup)?.[0] ?? '';
		expect(box(html(key, 'a\nb'))).toContain('-webkit-text-security:disc');
		expect(box(html(key, '', { stored: true }))).toContain('Stored — type to replace');
		// What is no secret stays readable: a certificate is checked by eye.
		expect(box(html({ ...base, key: 'ca', label: 'CA', kind: 'multiline' }, 'a\nb'))).not.toContain('text-security');
	});

	it('keeps a secret single-line field masked, with the stored placeholder', () => {
		const markup = html({ key: 'password', label: 'Password', kind: 'string', required: true, secret: true, masked: true }, '', {
			stored: true
		});
		expect(markup).toMatch(/<input[^>]*type="password"/);
		expect(markup).toContain('Stored — type to replace');
	});

	it('ties an error and the description to the control', () => {
		const markup = html(
			{ ...base, key: 'host', label: 'Host', kind: 'string', required: true, description: 'Where the database is.' },
			'',
			{ error: 'Enter Host.' }
		);
		expect(markup).toMatch(/<input[^>]*aria-invalid="true"/);
		// FEAT-tjcr13: the dashboard's one recipe. The refusal is read before
		// the hint, and it is not a live region: the field takes focus and
		// names it, which reads it once.
		expect(markup).toMatch(/aria-describedby="credential-field-host-error credential-field-host-description"/);
		expect(markup).toMatch(/<p id="credential-field-host-error" data-field-error[^>]*>.*Enter Host\.<\/span><\/p>/s);
		expect(markup).not.toContain('role="alert"');
	});

	it('shows no error line, and no invalid state, for a field that is not refused', () => {
		const markup = html({ ...base, key: 'host', label: 'Host', kind: 'string', required: true }, 'db.example.test');
		expect(markup).not.toContain('data-field-error');
		expect(markup).not.toContain('aria-invalid="');
	});
});

import { QueryClient } from '@tanstack/svelte-query';
import { render } from 'svelte/server';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { CredentialResource, Definition, Node, WebhookRouteResource } from '#lib/api/generated/models/index.js';
import { credentialPresenceKey } from '#lib/workflow-editor/credentials.js';
import { getListWorkflowWebhooksQueryKey } from '#lib/api/generated/workflows/workflows.js';

import Harness from './panel-query-harness.svelte';

// The styled select mounts its list only when opened, so these server
// renders read the options each select is given through a stand-in that
// lists them (option-select-double.svelte). The real trigger is tested,
// unmocked, in editor-styled-selects.test.ts.
vi.mock('#lib/components/dashboard/option-select.svelte', async (importOriginal) => ({
	...(await importOriginal<object>()),
	default: (await import('#lib/components/dashboard/option-select-double.svelte')).default
}));

/**
 * The panel's webhook address, rendered the way the editor mounts it.
 *
 * The address used to be `/webhook/<path>`, built from what the user typed,
 * which the server answers 404 because the live route is minted. These pin
 * what the panel shows instead. SSR is enough: the lookup's answer is seeded
 * into the query cache the way a completed fetch leaves it, and nothing here
 * depends on an effect running.
 */

const WORKFLOW = 'wf-1';
const ORIGIN = 'https://flow.example.com';
const MINTED_ROUTE = '3225f5b5373e2bc0d5ba95b12512469f';

const WEBHOOK_DEFINITION: Definition = {
	category: 'trigger',
	displayName: 'Webhook',
	group: ['trigger'],
	inputs: [],
	outputs: [],
	// A node with no parameters opens on its Settings tab, where the address is
	// not shown, so the fixture carries the one parameter a webhook always has.
	parameters: [{ key: 'path', label: 'Path', kind: 'string', required: true }],
	sharedSettings: [],
	source: 'builtin',
	type: 'kilasflow.webhook',
	version: 1,
	webhook: { name: 'default', pathParameter: 'path' }
};

function webhookNode(path: string): Node {
	return {
		id: 'node-1',
		name: 'Webhook',
		type: 'kilasflow.webhook',
		typeVersion: 1,
		position: { x: 0, y: 0 },
		parameters: { path }
	};
}

function seededClient(bindings?: WebhookRouteResource[]): QueryClient {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	if (bindings) {
		// Keyed by node as well as workflow, as the panel keys it.
		client.setQueryData([...getListWorkflowWebhooksQueryKey(WORKFLOW), 'node-1'], {
			status: 200,
			data: bindings,
			headers: new Headers()
		});
	}
	return client;
}

const BOUND: WebhookRouteResource[] = [
	{ nodeId: 'node-1', method: 'POST', path: 'orders', url: `/webhook/${MINTED_ROUTE}` }
];

function html(options: {
	client: QueryClient;
	node?: Node;
	savedNode?: Node | null;
	active?: boolean;
	readOnly?: boolean;
	pinned?: boolean;
	definition?: Definition;
	credentials?: CredentialResource[];
	credentialsLoaded?: boolean;
	onCreateCredential?: (typeID: string) => void;
}): string {
	const node = options.node ?? webhookNode('orders');
	const rendered = render(Harness, {
		props: {
			client: options.client,
			panel: {
				node,
				definition: options.definition ?? WEBHOOK_DEFINITION,
				credentials: options.credentials ?? [],
				credentialsLoaded: options.credentialsLoaded ?? true,
				onCredentialChange() {},
				onCreateCredential: options.onCreateCredential,
				workflowID: WORKFLOW,
				savedNode: options.savedNode === undefined ? node : options.savedNode,
				active: options.active ?? false,
				readOnly: options.readOnly ?? false,
				pinned: options.pinned ?? false,
				onChange() {}
			}
		}
	});
	// SSR leaves hydration markers between elements; they are not markup.
	return rendered.body.replace(/<!--.*?-->/g, '');
}

afterEach(() => vi.unstubAllGlobals());

describe('a webhook node the server has bound', () => {
	it('shows the minted URL with its host, and a copy button', () => {
		vi.stubGlobal('location', { origin: ORIGIN });

		const markup = html({ client: seededClient(BOUND), active: true });

		expect(markup).toContain(`${ORIGIN}/webhook/${MINTED_ROUTE}`);
		expect(markup).toContain('Copy URL');
		expect(markup).toContain('Live');
	});

	it('never shows the path the user typed as if it were the address', () => {
		vi.stubGlobal('location', { origin: ORIGIN });

		const markup = html({ client: seededClient(BOUND), active: true });

		expect(markup).not.toContain('/webhook/orders');
	});

	it('shows the same URL before activation, marked as not live yet', () => {
		vi.stubGlobal('location', { origin: ORIGIN });

		const markup = html({ client: seededClient(BOUND), active: false });

		expect(markup).toContain(`${ORIGIN}/webhook/${MINTED_ROUTE}`);
		expect(markup).toContain('Not live yet');
	});

	it('keeps the address readable and copyable when the editor is read-only', () => {
		vi.stubGlobal('location', { origin: ORIGIN });

		const markup = html({ client: seededClient(BOUND), active: true, readOnly: true });

		// Everything after `inert` is out of reach of a keyboard and a
		// selection, so the address has to come before it.
		expect(markup).toContain('inert');
		expect(markup.indexOf(MINTED_ROUTE)).toBeGreaterThan(-1);
		expect(markup.indexOf(MINTED_ROUTE)).toBeLessThan(markup.indexOf('inert'));
		expect(markup.indexOf('Copy URL')).toBeLessThan(markup.indexOf('inert'));
	});

	it('leaves the editable fields alone when the editor is not read-only', () => {
		vi.stubGlobal('location', { origin: ORIGIN });

		expect(html({ client: seededClient(BOUND) })).not.toContain('inert');
	});
});

describe('a webhook node with no address yet', () => {
	it('says to save the workflow, and shows no URL, when the node was never saved', () => {
		const markup = html({ client: seededClient(), savedNode: null });

		expect(markup).toContain('Save the workflow to get this node');
		expect(markup).not.toContain('/webhook/');
		expect(markup).not.toContain('Copy URL');
	});

	it('says to save the workflow when the path was typed after the last save', () => {
		const markup = html({ client: seededClient(), savedNode: webhookNode('') });

		expect(markup).toContain('Save the workflow to get this node');
		expect(markup).not.toContain('/webhook/');
	});

	it('asks for a path before anything else when the canvas node has none', () => {
		const empty = webhookNode('');
		const markup = html({ client: seededClient(), node: empty, savedNode: empty });

		expect(markup).toContain('Set the path below');
		expect(markup).not.toContain('/webhook/');
	});

	it('says it is looking while the lookup is in flight', () => {
		const markup = html({ client: seededClient() });

		expect(markup).toContain('Looking up the public URL');
		expect(markup).not.toContain('/webhook/');
	});
});

/**
 * A node that names a credential the server has deleted.
 *
 * "Deleted" is decided by the server answering 404 for that id (the probe's
 * seeded verdict here), never by the id's absence from the credential list:
 * an embed session's list is confined to its grant and the dashboard's can fail
 * to load, and in neither case does a missing row mean a deleted credential.
 */
const HTTP_DEFINITION: Definition = {
	category: 'action',
	displayName: 'HTTP Request',
	group: ['action'],
	inputs: [],
	outputs: [],
	parameters: [{ key: 'url', label: 'URL', kind: 'string', required: true }],
	sharedSettings: [],
	source: 'builtin',
	type: 'kilasflow.http',
	version: 1,
	credentials: [{ type: 'httpHeaderAuth' }]
};

function httpNode(credentialID: string): Node {
	return {
		id: 'node-2',
		name: 'Call API',
		type: 'kilasflow.http',
		typeVersion: 1,
		position: { x: 0, y: 0 },
		parameters: { url: 'https://example.com' },
		credentials: { httpHeaderAuth: credentialID }
	};
}

const LISTED = { id: 'cred_live', name: 'Live header', type: 'httpHeaderAuth' } as CredentialResource;
const FLAG = 'Credential deleted — pick another';

function probed(verdicts: Record<string, 'present' | 'deleted' | 'unknown'>): QueryClient {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	client.setQueryData(credentialPresenceKey(Object.keys(verdicts)), verdicts);
	return client;
}

describe('a node whose credential the server deleted', () => {
	it('flags the credential and keeps the picker open for another', () => {
		const markup = html({ client: probed({ cred_gone: 'deleted' }), definition: HTTP_DEFINITION, node: httpNode('cred_gone'), credentials: [LISTED] });

		expect(markup).toContain(FLAG);
		expect(markup).toContain('role="alert"');
		expect(markup).toContain('Live header');
	});

	it('stops offering Test for a credential that is gone', () => {
		const markup = html({ client: probed({ cred_gone: 'deleted' }), definition: HTTP_DEFINITION, node: httpNode('cred_gone'), credentials: [LISTED] });

		expect(markup).not.toContain('>Test<');
	});

	it('does not flag a credential that is merely absent from the list', () => {
		// No verdict yet (the probe has not answered), or it could not tell:
		// an embed session's confined list lacks credentials that exist.
		for (const client of [new QueryClient({ defaultOptions: { queries: { retry: false } } }), probed({ cred_far: 'unknown' }), probed({ cred_far: 'present' })]) {
			const markup = html({ client, definition: HTTP_DEFINITION, node: httpNode('cred_far'), credentials: [LISTED] });

			expect(markup).not.toContain(FLAG);
		}
	});

	it('does not flag a credential that is in the list', () => {
		const markup = html({ client: probed({ cred_live: 'deleted' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [LISTED] });

		expect(markup).not.toContain(FLAG);
	});
});

describe('credentials that share a name', () => {
	const first = { id: 'cred_live', name: 'Header auth', type: 'httpHeaderAuth', allowedDomains: ['api.partner.test'], createdAt: '2026-12-01T09:00:00Z' } as CredentialResource;
	const second = { id: 'cred_stage', name: 'Header auth', type: 'httpHeaderAuth', allowedDomains: ['staging.partner.test'], createdAt: '2026-12-02T09:00:00Z' } as CredentialResource;

	it('offers each one under a label that tells it apart', () => {
		const markup = html({ client: probed({ cred_live: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [first, second] });

		expect(markup).toContain('>Header auth · api.partner.test</option>');
		expect(markup).toContain('>Header auth · staging.partner.test</option>');
		expect(markup).not.toContain('>Header auth</option>');
	});

	it('names the chosen one in full on the picker, for a label the select cuts short', () => {
		const markup = html({ client: probed({ cred_stage: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_stage'), credentials: [first, second] });

		expect(markup).toMatch(/<option-select[^>]*title="Header auth · staging\.partner\.test"[^>]*data-testid="credential-select"/);
	});

	it('leaves a name that appears once as it is', () => {
		const markup = html({ client: probed({ cred_live: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [first] });

		expect(markup).toContain('>Header auth</option>');
	});

	it('keeps the credential block to the panel width however long a name is', () => {
		const markup = html({ client: probed({ cred_live: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [first] });

		expect(markup).toMatch(/class="grid grid-cols-\[minmax\(0,1fr\)\][^"]*"[^>]*data-credential-block/);
		// The trigger fills the block and cuts its label short (the styled
		// select's own span truncates; editor-styled-selects.test.ts).
		expect(markup).toMatch(/<option-select[^>]*data-testid="credential-select"[^>]*data-class="[^"]*\bw-full\b[^"]*"/);
	});

	it('truncates a name at the server cap and keeps it whole in the title and the option', () => {
		// 120 characters, the most the server accepts for a new name.
		const longName = `Production partner header auth ${'x'.repeat(89)}`;
		expect(longName).toHaveLength(120);
		const long = { ...first, name: longName } as CredentialResource;
		const markup = html({ client: probed({ cred_live: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [long] });

		const select = markup.match(/<option-select[^>]*data-testid="credential-select"[^>]*>/)?.[0] ?? '';
		expect(select).toContain(`data-value="cred_live"`);
		expect(select).toContain(`title="${longName}"`);
		expect(markup).toContain(`>${longName}</option>`);
	});
});

describe('which credentials the panel asks the server about', () => {
	/** The ids the panel keyed its probe by, read from the query it registered. */
	function probedKeys(client: QueryClient): unknown[] {
		return client
			.getQueryCache()
			.findAll({ queryKey: ['credential-presence'] })
			.map((query) => query.queryKey);
	}

	const BASIC_DEFINITION: Definition = {
		...HTTP_DEFINITION,
		credentials: [{ type: 'httpHeaderAuth' }, { type: 'httpBasicAuth', visibleWhen: [{ key: 'authentication', equals: 'basicAuth' }] }]
	};

	it('probes an unlisted id of a rendered type', () => {
		const client = new QueryClient();
		html({ client, definition: HTTP_DEFINITION, node: httpNode('cred_far'), credentials: [LISTED] });

		expect(probedKeys(client)).toEqual([credentialPresenceKey(['cred_far'])]);
	});

	it('does not probe a listed id, an id of a hidden type, or a list that has not loaded', () => {
		const attached = { ...httpNode('cred_live'), credentials: { httpHeaderAuth: 'cred_live', httpBasicAuth: 'cred_hidden' } };
		const client = new QueryClient();
		html({ client, definition: BASIC_DEFINITION, node: attached, credentials: [LISTED] });
		expect(probedKeys(client)).toEqual([credentialPresenceKey([])]);

		const early = new QueryClient();
		html({ client: early, definition: HTTP_DEFINITION, node: httpNode('cred_far'), credentials: [], credentialsLoaded: false });
		expect(probedKeys(early)).toEqual([credentialPresenceKey([])]);
	});

	it('probes a shared id once', () => {
		const shared = { ...httpNode('cred_far'), credentials: { httpHeaderAuth: 'cred_far', httpBasicAuth: 'cred_far' } };
		const both: Definition = { ...BASIC_DEFINITION, credentials: [{ type: 'httpHeaderAuth' }, { type: 'httpBasicAuth' }] };
		const client = new QueryClient();
		html({ client, definition: both, node: shared, credentials: [LISTED] });

		expect(probedKeys(client)).toEqual([credentialPresenceKey(['cred_far'])]);
	});
});

describe('a node that can sign in more than one way', () => {
	const MULTI: Definition = { ...HTTP_DEFINITION, credentials: [{ type: 'httpBasicAuth' }, { type: 'httpHeaderAuth' }] };
	const bare: Node = { ...httpNode(''), credentials: {} };

	it('asks for the way first and shows no credential picker until one is chosen', () => {
		const markup = html({ client: probed({}), definition: MULTI, node: bare, credentials: [LISTED] });
		expect(markup).toMatch(/<option-select[^>]*data-testid="credential-auth-type"/);
		expect(markup).not.toMatch(/id="credential-httpBasicAuth"/);
		expect(markup).not.toMatch(/id="credential-httpHeaderAuth"/);
	});

	it('shows only the attached way', () => {
		const markup = html({ client: probed({ cred_live: 'present' }), definition: MULTI, node: httpNode('cred_live'), credentials: [LISTED] });
		expect(markup).toMatch(/id="credential-httpHeaderAuth"/);
		expect(markup).not.toMatch(/id="credential-httpBasicAuth"/);
	});

	it('asks the HTTP Request once, where its Authentication setting is', () => {
		const generic = [{ key: 'authentication', equals: 'genericCredentialType' }];
		const choice = (key: string, values: string[], visibleWhen?: typeof generic) => ({ key, label: key, kind: 'options' as const, required: false, options: values.map((value) => ({ label: value, value })), default: values[0], visibleWhen });
		const real: Definition = {
			...HTTP_DEFINITION,
			credentials: ['httpBasicAuth', 'httpHeaderAuth'].map((type) => ({ type, visibleWhen: generic })),
			credentialTypeParameter: { parameter: 'nodeCredentialType', visibleWhen: [{ key: 'authentication', equals: 'predefinedCredentialType' }] },
			parameters: [
				...(HTTP_DEFINITION.parameters ?? []),
				choice('authentication', ['none', 'genericCredentialType', 'predefinedCredentialType']),
				choice('genericAuthType', ['httpBasicAuth', 'httpHeaderAuth'], generic),
				choice('nodeCredentialType', ['openAiApi'], [{ key: 'authentication', equals: 'predefinedCredentialType' }]),
				{ key: 'last', label: 'Last', kind: 'string', required: false }
			]
		};
		const markup = html({ client: probed({}), definition: real, node: bare, credentials: [LISTED] });
		expect(markup.match(/data-testid="credential-auth-type"/g)).toHaveLength(1);
		for (const replaced of ['authentication', 'genericAuthType', 'nodeCredentialType']) expect(markup).not.toContain(`data-field="${replaced}"`);
		expect(markup.indexOf('data-field="url"')).toBeLessThan(markup.indexOf('credential-auth-type'));
		expect(markup.indexOf('credential-auth-type')).toBeLessThan(markup.indexOf('data-field="last"'));

		const chosen = html({ client: probed({ cred_live: 'present' }), definition: real, node: { ...httpNode('cred_live'), parameters: { authentication: 'genericCredentialType', genericAuthType: 'httpHeaderAuth' } }, credentials: [LISTED] });
		expect(chosen).toMatch(/id="credential-httpHeaderAuth"/);
		expect(chosen).not.toMatch(/id="credential-httpBasicAuth"/);
	});

	it('keeps a single-way node as it was, with no way to choose', () => {
		const markup = html({ client: probed({ cred_live: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [LISTED] });
		expect(markup).not.toMatch(/data-testid="credential-auth-type"/);
		expect(markup).toMatch(/id="credential-httpHeaderAuth"/);
	});
});

describe('making a credential from the picker', () => {
	it('offers a new credential of the type when the host can make one', () => {
		const markup = html({ client: probed({ cred_live: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [LISTED], onCreateCredential() {} });
		expect(markup).toMatch(/data-testid="credential-new-option"/);
	});

	it('lists "None", the credentials, then "New …" last, and stays on the attached one when "New …" is picked', () => {
		const markup = html({ client: probed({ cred_live: 'present' }), definition: HTTP_DEFINITION, node: httpNode('cred_live'), credentials: [LISTED], onCreateCredential() {} });
		const picker = markup.match(/<option-select[^>]*data-testid="credential-select"[^>]*>([\s\S]*?)<\/option-select>/);
		expect(picker?.[0]).toContain('data-controlled=""');
		const rows = [...(picker?.[1] ?? '').matchAll(/<option value="([^"]*)"[^>]*>([^<]*)<\/option>/g)].map((match) => [match[1], match[2]]);
		expect(rows).toEqual([
			['', 'None'],
			['cred_live', 'Live header'],
			[':new-credential', 'New httpHeaderAuth credential…']
		]);
		expect(picker?.[1]).toMatch(/<option value="cred_live" selected="">/);
	});

	it('turns the empty hint into a button that makes one here', () => {
		const markup = html({ client: probed({}), definition: HTTP_DEFINITION, node: httpNode(''), credentials: [], onCreateCredential() {} });
		expect(markup).toMatch(/data-testid="credential-create-here"/);
		expect(markup).not.toMatch(/Add a credential for .* under Credentials/);
	});

	it('keeps pointing at the Credentials page when the host cannot make one', () => {
		const markup = html({ client: probed({}), definition: HTTP_DEFINITION, node: httpNode(''), credentials: [] });
		expect(markup).not.toMatch(/data-testid="credential-new-option"/);
		expect(markup).not.toMatch(/data-testid="credential-create-here"/);
		expect(markup).toMatch(/Add a credential for .* under Credentials/);
	});
});

describe('a node that does not run on this server', () => {
	it('says why, and nothing where it runs', () => {
		const reason = 'its operator switched commands off';
		expect(html({ client: seededClient(), definition: { ...WEBHOOK_DEFINITION, unavailable: reason } })).toContain(`This node does not run on this server: ${reason}`);
		expect(html({ client: seededClient() })).not.toContain('data-node-unavailable');
	});

	it('marks an experiment as one, whether it runs or not', () => {
		expect(html({ client: seededClient(), definition: { ...WEBHOOK_DEFINITION, trial: true } })).toContain('data-testid="trial-badge"');
		expect(html({ client: seededClient() })).not.toContain('data-testid="trial-badge"');
	});
});

describe('a required field left empty', () => {
	it('is outlined and says it is required, on the Parameters tab', () => {
		const empty = webhookNode('');
		const markup = html({ client: seededClient(), node: empty, savedNode: empty });

		expect(markup).toContain('data-testid="property-required-empty"');
		expect(markup).toContain('Required. The node can’t run until this is filled in.');
		expect(markup).toMatch(/<input[^>]*aria-invalid="true"/);
	});

	it('counts a path of spaces as empty', () => {
		const blank = webhookNode('   ');
		expect(html({ client: seededClient(), node: blank, savedNode: blank })).toContain('data-testid="property-required-empty"');
	});

	it('counts an expression with nothing typed as empty, and one with a body as filled', () => {
		const withPath = (path: unknown): Node => ({ ...webhookNode(''), parameters: { path } });
		const blankExpression = withPath({ mode: 'expression', value: ' ' });
		expect(html({ client: seededClient(), node: blankExpression, savedNode: blankExpression })).toContain('data-testid="property-required-empty"');
		const expression = withPath({ mode: 'expression', value: '{{ $json.path }}' });
		expect(html({ client: seededClient(), node: expression, savedNode: expression })).not.toContain('property-required-empty');
	});

	it('says nothing once it holds a value', () => {
		const markup = html({ client: seededClient(BOUND) });

		expect(markup).not.toContain('property-required-empty');
		expect(markup).not.toContain('aria-invalid="');
	});

	it('says nothing on a disabled node, which never runs', () => {
		const disabled = { ...webhookNode(''), disabled: true };
		expect(html({ client: seededClient(), node: disabled, savedNode: disabled })).not.toContain('property-required-empty');
	});

	it('says nothing on a pinned node, which emits its pin instead of running', () => {
		const empty = webhookNode('');
		const markup = html({ client: seededClient(), node: empty, savedNode: empty, pinned: true });
		expect(markup).not.toContain('property-required-empty');
		expect(markup).not.toContain('aria-invalid="');
	});
});

/**
 * An API Endpoint node, declared the way the server declares it: each
 * credential shows only for the Authentication mode that uses it.
 */
describe('an API endpoint node', () => {
	const ENDPOINT_DEFINITION: Definition = {
		...WEBHOOK_DEFINITION,
		displayName: 'API Endpoint',
		type: 'kilasflow.apiEndpoint',
		credentials: [
			{ type: 'httpBasicAuth', visibleWhen: [{ key: 'authentication', equals: 'basicAuth' }] },
			{ type: 'httpHeaderAuth', visibleWhen: [{ key: 'authentication', equals: 'headerAuth' }] },
			{ type: 'jwtAuth', visibleWhen: [{ key: 'authentication', equals: 'jwtAuth' }] },
			{ type: 'hmacAuth', visibleWhen: [{ key: 'authentication', equals: 'hmacAuth' }] }
		]
	};
	function endpointNode(authentication: string): Node {
		return { ...webhookNode('orders'), name: 'Orders', type: 'kilasflow.apiEndpoint', parameters: { path: 'orders', authentication } };
	}
	const BASIC = { id: 'cred_basic', name: 'Partner login', type: 'httpBasicAuth' } as CredentialResource;

	it('names its address the endpoint URL', () => {
		const markup = html({ client: seededClient(BOUND), definition: ENDPOINT_DEFINITION, node: endpointNode('apiKey') });
		expect(markup).toContain('Endpoint URL');
		expect(markup).not.toContain('Webhook URL');
	});

	it('shows no credential picker for API key or no authentication', () => {
		for (const mode of ['apiKey', 'none']) {
			const markup = html({ client: seededClient(BOUND), definition: ENDPOINT_DEFINITION, node: endpointNode(mode), credentials: [BASIC] });
			expect(markup).not.toMatch(/data-testid="credential-auth-type"/);
			expect(markup).not.toMatch(/id="credential-(httpBasicAuth|httpHeaderAuth|jwtAuth|hmacAuth)"/);
		}
	});

	it('shows only the picker of the chosen mode, with no second way to choose', () => {
		const markup = html({ client: seededClient(BOUND), definition: ENDPOINT_DEFINITION, node: endpointNode('basicAuth'), credentials: [BASIC] });
		expect(markup).not.toMatch(/data-testid="credential-auth-type"/);
		expect(markup).toMatch(/id="credential-httpBasicAuth"/);
		expect(markup).not.toMatch(/id="credential-(httpHeaderAuth|jwtAuth|hmacAuth)"/);
	});

	it('leaves a plain webhook named as one', () => {
		const markup = html({ client: seededClient(BOUND) });
		expect(markup).toContain('Webhook URL');
		expect(markup).not.toContain('Endpoint URL');
	});
});

describe('what the node is', () => {
	const DESCRIBED: Definition = { ...HTTP_DEFINITION, description: 'Calls an external HTTP API and returns its response as one item, or one per element of a list.' };

	it('is said in full at the end of the panel, with the type id', () => {
		const markup = html({ client: probed({}), definition: DESCRIBED, node: httpNode('') });
		const about = markup.slice(markup.indexOf('data-testid="panel-about"'));

		expect(about).toContain(DESCRIBED.description);
		expect(about).not.toContain('truncate');
		expect(about).toContain('kilasflow.http@1');
		expect(markup.slice(0, markup.indexOf('role="tablist"'))).not.toContain('kilasflow.http');
	});

	it('is said under a name of its own, and its category under its default name', () => {
		const kind = (name: string) => html({ client: probed({}), definition: DESCRIBED, node: { ...httpNode(''), name } }).match(/data-testid="panel-node-kind">([^<]*)</)?.[1];
		expect(kind('Call API')).toBe('HTTP Request');
		expect(kind('HTTP Request 2')).toBe('action');
	});
});

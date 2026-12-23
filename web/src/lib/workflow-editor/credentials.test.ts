import { describe, expect, it } from 'vitest';

import { ApiError } from '#lib/api/http.js';
import type { CredentialResource, Definition } from '#lib/api/generated/models/index.js';

import { SIGN_IN_WITH_SERVICE, credentialGate, credentialIdsToProbe, credentialPresenceKey, credentialTypesFor, loaderCredentialId, onlyFittingCredential, probeCredentials, signInParameters, signInWay } from './credentials';

function definition(): Definition {
	return {
		category: 'Core',
		displayName: 'Webhook',
		group: [],
		inputs: [],
		outputs: [],
		source: 'test',
		type: 'kilasflow.webhook',
		version: 1,
		parameters: [],
		sharedSettings: [],
		credentials: [
			{ type: 'httpBasicAuth', visibleWhen: [{ key: 'authentication', equals: 'basicAuth' }] },
			{ type: 'httpHeaderAuth', visibleWhen: [{ key: 'authentication', equals: 'headerAuth' }] },
			{ type: 'openAiApi' }
		]
	};
}

describe('credentialTypesFor', () => {
	it('shows only the credential matching the chosen auth mode', () => {
		expect(credentialTypesFor(definition(), { authentication: 'basicAuth' })).toEqual(['httpBasicAuth', 'openAiApi']);
		expect(credentialTypesFor(definition(), { authentication: 'headerAuth' })).toEqual(['httpHeaderAuth', 'openAiApi']);
	});

	it('hides both gated credentials while authentication is none', () => {
		expect(credentialTypesFor(definition(), { authentication: 'none' })).toEqual(['openAiApi']);
	});

	it('lists everything when no parameters are given', () => {
		expect(credentialTypesFor(definition())).toEqual(['httpBasicAuth', 'httpHeaderAuth', 'openAiApi']);
	});

	// FEAT-c81kp3: the HTTP Request's Authentication modes.
	function httpRequest(): Definition {
		return {
			...definition(),
			type: 'kilasflow.httpRequest',
			parameters: [
				{ key: 'authentication', label: 'Authentication', kind: 'options', default: 'genericCredentialType' },
				{ key: 'nodeCredentialType', label: 'Credential type', kind: 'options' }
			] as Definition['parameters'],
			credentials: [
				{ type: 'httpBearerAuth', visibleWhen: [{ key: 'authentication', equals: 'genericCredentialType' }] },
				{ type: 'oAuth2Api', visibleWhen: [{ key: 'authentication', equals: 'genericCredentialType' }] }
			],
			credentialTypeParameter: {
				parameter: 'nodeCredentialType',
				visibleWhen: [{ key: 'authentication', equals: 'predefinedCredentialType' }]
			}
		};
	}

	it('reads an unset parameter as its default, so a node saved before it existed keeps its picker', () => {
		expect(credentialTypesFor(httpRequest(), {})).toEqual(['httpBearerAuth', 'oAuth2Api']);
	});

	it('offers exactly the type a predefined mode names', () => {
		expect(
			credentialTypesFor(httpRequest(), { authentication: 'predefinedCredentialType', nodeCredentialType: 'googleSheetsOAuth2Api' })
		).toEqual(['googleSheetsOAuth2Api']);
		expect(credentialTypesFor(httpRequest(), { authentication: 'predefinedCredentialType' })).toEqual([]);
		expect(
			credentialTypesFor(httpRequest(), { authentication: 'predefinedCredentialType', nodeCredentialType: '={{ $json.type }}' })
		).toEqual([]);
	});

	it('offers nothing while authentication is none', () => {
		expect(credentialTypesFor(httpRequest(), { authentication: 'none', nodeCredentialType: 'openAiApi' })).toEqual([]);
	});
});

function sheets(): Definition {
	return {
		...definition(),
		type: 'kilasflow.googleSheets',
		parameters: [
			{
				key: 'authentication',
				label: 'Authentication',
				kind: 'options',
				default: 'oAuth2',
				options: [
					{ label: 'Service Account', value: 'serviceAccount' },
					{ label: 'OAuth2 (recommended)', value: 'oAuth2' }
				]
			}
		] as Definition['parameters'],
		credentials: [
			{ type: 'googleSheetsOAuth2Api', required: true, visibleWhen: [{ key: 'authentication', equals: 'oAuth2' }] },
			{ type: 'googleApi', required: true, visibleWhen: [{ key: 'authentication', equals: 'serviceAccount' }] }
		]
	};
}

describe('credentialTypesFor with an Authentication default', () => {
	it('reads an unstored Authentication as its default, as an imported node has none', () => {
		expect(credentialTypesFor(sheets(), {})).toEqual(['googleSheetsOAuth2Api']);
	});

	it('offers the service account once Authentication says so', () => {
		expect(credentialTypesFor(sheets(), { authentication: 'serviceAccount' })).toEqual(['googleApi']);
	});
});

describe('loaderCredentialId', () => {
	const both = { googleSheetsOAuth2Api: 'cred_oauth', googleApi: 'cred_robot' };

	it('reads with the credential of the Authentication the node is set to', () => {
		expect(loaderCredentialId(sheets(), { authentication: 'serviceAccount' }, both)).toBe('cred_robot');
		expect(loaderCredentialId(sheets(), {}, both)).toBe('cred_oauth');
	});

	it('falls back to whatever is attached, and to nothing', () => {
		expect(loaderCredentialId(sheets(), { authentication: 'serviceAccount' }, { googleSheetsOAuth2Api: 'cred_oauth' })).toBe('cred_oauth');
		expect(loaderCredentialId(sheets(), {}, undefined)).toBeUndefined();
	});
});

describe('probeCredentials', () => {
	const found = { status: 200, data: { id: 'cred_here' } as CredentialResource, headers: new Headers() };

	it('calls a credential deleted only when the server answers 404 for that id', async () => {
		const read = async (id: string) => {
			if (id === 'cred_gone') throw new ApiError(404, 'credential not found');
			return found;
		};

		expect(await probeCredentials(['cred_here', 'cred_gone'], read)).toEqual({ cred_here: 'present', cred_gone: 'deleted' });
	});

	it('never reads a refusal or an outage as a deletion', async () => {
		// An embed session is refused this endpoint outright (403), and its
		// credential listing is confined, so neither "not listed" nor "refused"
		// says the credential is gone.
		const refusals = [new ApiError(403, 'This embed session cannot use this endpoint.'), new ApiError(503, 'credential storage unavailable'), new ApiError(401, 'sign in'), new TypeError('network down')];
		for (const failure of refusals) {
			const read = async () => {
				throw failure;
			};
			expect(await probeCredentials(['cred_x'], read)).toEqual({ cred_x: 'unknown' });
		}
	});

	it('keys the answer by the ids probed, in a stable order', () => {
		expect(credentialPresenceKey(['b', 'a'])).toEqual(credentialPresenceKey(['a', 'b']));
	});
});

describe('credentialIdsToProbe', () => {
	const listed = [{ id: 'cred_live' }];
	const base = { types: ['httpHeaderAuth'], attached: { httpHeaderAuth: 'cred_far' }, listed, shown: true, listLoaded: true };

	it('probes an attached id the list does not hold', () => {
		expect(credentialIdsToProbe(base)).toEqual(['cred_far']);
	});

	it('does not probe an id the list already holds', () => {
		expect(credentialIdsToProbe({ ...base, attached: { httpHeaderAuth: 'cred_live' } })).toEqual([]);
	});

	it('does not probe the id of a credential type the panel does not render', () => {
		// httpBasicAuth is hidden while Authentication is not basicAuth.
		const attached = { httpHeaderAuth: 'cred_far', httpBasicAuth: 'cred_hidden' };
		expect(credentialIdsToProbe({ ...base, attached })).toEqual(['cred_far']);
	});

	it('probes an id shared by two rendered types once', () => {
		const attached = { httpHeaderAuth: 'cred_far', openAiApi: 'cred_far' };
		expect(credentialIdsToProbe({ ...base, types: ['httpHeaderAuth', 'openAiApi'], attached })).toEqual(['cred_far']);
	});

	it('probes nothing while the credential section is not shown, or before the list has loaded', () => {
		expect(credentialIdsToProbe({ ...base, shown: false })).toEqual([]);
		expect(credentialIdsToProbe({ ...base, listLoaded: false })).toEqual([]);
	});

	it('ignores an empty reference and a node with no credentials', () => {
		expect(credentialIdsToProbe({ ...base, attached: { httpHeaderAuth: '' } })).toEqual([]);
		expect(credentialIdsToProbe({ ...base, attached: undefined })).toEqual([]);
	});
});

describe('probeCredentials cancellation', () => {
	it('hands the query signal to every read', async () => {
		const controller = new AbortController();
		const seen: (AbortSignal | undefined)[] = [];
		await probeCredentials(['a', 'b'], async (_id, signal) => void seen.push(signal), controller.signal);
		expect(seen).toEqual([controller.signal, controller.signal]);
	});
});

describe('how a node that calls any service signs in', () => {
	const http = {
		...definition(),
		parameters: [
			{ key: 'authentication', label: 'Authentication', kind: 'options', default: 'genericCredentialType' },
			{ key: 'genericAuthType', label: 'Generic auth type', kind: 'options' },
			{ key: 'nodeCredentialType', label: 'Credential type', kind: 'options' }
		] as Definition['parameters'],
		credentials: ['httpBasicAuth', 'httpHeaderAuth'].map((type) => ({ type, visibleWhen: [{ key: 'authentication', equals: 'genericCredentialType' }] })),
		credentialTypeParameter: { parameter: 'nodeCredentialType', visibleWhen: [{ key: 'authentication', equals: 'predefinedCredentialType' }] }
	} as Definition;
	const way = (parameters: Record<string, unknown>, attached?: Record<string, string>) => signInWay(http, parameters, attached)?.way;

	it('is one answer over three parameters and an attached credential', () => {
		expect(way({})).toBe('');
		expect(way({ authentication: 'none', genericAuthType: 'httpBasicAuth' })).toBe('');
		expect(way({ genericAuthType: 'httpBasicAuth' })).toBe('httpBasicAuth');
		// Saved before the type had a parameter: the attached one signs.
		expect(way({}, { httpHeaderAuth: 'cred_1' })).toBe('httpHeaderAuth');
		expect(way({ authentication: 'predefinedCredentialType' })).toBe(SIGN_IN_WITH_SERVICE);
	});

	it.each(['', 'httpHeaderAuth', SIGN_IN_WITH_SERVICE])('reads back what picking %s writes', (picked) => {
		expect(way({ authentication: 'genericCredentialType', genericAuthType: 'httpBasicAuth', ...signInParameters(picked) })).toBe(picked);
	});

	it('leaves the fields to a node whose answer is an expression, and to one without them', () => {
		expect(signInWay(http, { genericAuthType: { mode: 'expression', value: '{{ $json.auth }}' } })).toBeNull();
		expect(signInWay(definition(), {})).toBeNull();
	});
});

describe('the setting that decides a node\u2019s credential', () => {
	const gated = (credentials: unknown, parameters: unknown) => credentialGate({ ...definition(), credentials, parameters } as Definition);
	const AUTH = [{ key: 'authentication', label: 'Authentication', kind: 'options' }];

	it('is the one all its credentials follow, and none otherwise', () => {
		const slack = [{ type: 'slackApi', visibleWhen: [{ key: 'authentication', equals: 'accessToken' }] }, { type: 'slackOAuth2Api', visibleWhen: [{ key: 'authentication', equals: 'oAuth2' }] }];
		expect(gated(slack, AUTH)).toBe('authentication');
		expect(gated([...slack, { type: 'openAiApi' }], AUTH)).toBeNull();
		expect(gated([{ type: 'telegramApi' }], AUTH)).toBeNull();
		expect(gated(slack, [])).toBeNull();
	});
});

describe('onlyFittingCredential', () => {
	const chat = (credentials: Definition['credentials'], parameters: Definition['parameters'] = []) =>
		({ type: 'pack.chat', version: 1, displayName: 'Chat', category: 'Test', group: [], source: 'pack', inputs: [], outputs: [], sharedSettings: [], parameters, credentials }) as unknown as Definition;
	const listed = [
		{ id: 'c1', type: 'chatApi' },
		{ id: 'c2', type: 'otherApi' }
	];

	it('is the one credential a required type has', () => {
		expect(onlyFittingCredential(chat([{ type: 'chatApi', required: true }]), {}, listed)?.id).toBe('c1');
	});

	it('is nothing when two fit, of one type or of two the node accepts', () => {
		expect(onlyFittingCredential(chat([{ type: 'chatApi', required: true }]), {}, [...listed, { id: 'c3', type: 'chatApi' }])).toBeNull();
		expect(onlyFittingCredential(chat([{ type: 'chatApi', required: true }, { type: 'otherApi', required: true }]), {}, listed)).toBeNull();
	});

	it('is nothing when none fits, and never one that is not listed', () => {
		expect(onlyFittingCredential(chat([{ type: 'missingApi', required: true }]), {}, listed)).toBeNull();
		expect(onlyFittingCredential(chat([{ type: 'chatApi', required: true }]), {}, [])).toBeNull();
	});

	it('is nothing for a credential the node can do without, or does not ask for as it is set', () => {
		expect(onlyFittingCredential(chat([{ type: 'chatApi', required: false }]), {}, listed)).toBeNull();
		expect(onlyFittingCredential(chat([]), {}, listed)).toBeNull();
		expect(onlyFittingCredential(undefined, {}, listed)).toBeNull();
		const conditional = chat([{ type: 'chatApi', required: true, visibleWhen: [{ key: 'auth', equals: 'on' }] }] as Definition['credentials'], [
			{ key: 'auth', label: 'Auth', kind: 'string', default: 'off' }
		] as unknown as Definition['parameters']);
		expect(onlyFittingCredential(conditional, {}, listed)).toBeNull();
		expect(onlyFittingCredential(conditional, { auth: 'on' }, listed)?.id).toBe('c1');
	});
});

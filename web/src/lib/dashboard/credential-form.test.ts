import { describe, expect, it } from 'vitest';

import {
	booleanValue,
	connectedAccount,
	connectionState,
	fieldControl,
	fieldPath,
	fieldProblems,
	isGoogleOAuthType,
	isMicrosoftOAuthType,
	jsonProblem,
	OAUTH2_TYPE,
	readFromPaste,
	REDDIT_OAUTH_TYPE,
	redirectReach,
	selectOptions,
	serverWrittenField,
	SLACK_OAUTH_TYPE,
	SUPABASE_OAUTH_TYPE,
	shownFields,
	usesConnect
} from './credential-form';

// A file of its own: the closest tests, credential-test.test.ts and
// credential-scope.test.ts, each cover one other module of the credential
// form (the test verdict, the default scope) and import nothing from this one.

describe('the control a credential field is edited with (FEAT-wcr6en)', () => {
	it('follows the kind the catalogue names', () => {
		expect(fieldControl({ kind: 'number', secret: false })).toBe('number');
		expect(fieldControl({ kind: 'boolean', secret: false })).toBe('switch');
		expect(fieldControl({ kind: 'options', secret: false })).toBe('select');
		expect(fieldControl({ kind: 'multiline', secret: false })).toBe('textarea');
		expect(fieldControl({ kind: 'string', secret: false })).toBe('text');
	});

	it('masks a single-line secret or masked field', () => {
		expect(fieldControl({ kind: 'string', secret: true, masked: true })).toBe('password');
		expect(fieldControl({ kind: 'string', secret: false, masked: true })).toBe('password');
	});

	it('masks a secret of several lines without giving up its line breaks', () => {
		expect(fieldControl({ kind: 'multiline', secret: true, masked: true })).toBe('secret-textarea');
	});

	// HTTP Custom Auth's JSON is a secret, and a masked single line was the
	// defect: the template could not be read while it was typed.
	it('gives a secret JSON field an editor, not a masked line', () => {
		expect(fieldControl({ kind: 'json', secret: true, masked: true })).toBe('json');
	});
});

describe('what a pasted key file fills in', () => {
	const file = JSON.stringify({ type: 'service_account', private_key: 'x', client_email: 'sheets@example.iam.gserviceaccount.com' });

	it("reads the account's address from Google's JSON key file", () => {
		expect(readFromPaste('googleApi', 'privateKey', `\n${file}\n`)).toEqual({ email: 'sheets@example.iam.gserviceaccount.com' });
	});

	it('fills in nothing from a key alone, half a file, another field or another type', () => {
		expect(readFromPaste('googleApi', 'privateKey', '-----BEGIN PRIVATE KEY-----')).toEqual({});
		expect(readFromPaste('googleApi', 'privateKey', file.slice(0, 40))).toEqual({});
		expect(readFromPaste('googleApi', 'privateKey', '{"client_email":""}')).toEqual({});
		expect(readFromPaste('googleApi', 'region', file)).toEqual({});
		expect(readFromPaste('jwtAuth', 'privateKey', file)).toEqual({});
	});
});

describe('the choices of an options field', () => {
	const sslMode = { options: [{ label: 'verify-full', value: 'verify-full' }, { label: 'disable', value: 'disable' }] };

	it('offers the declared options for a value among them, or none', () => {
		expect(selectOptions(sslMode, 'disable').unlisted).toBeNull();
		expect(selectOptions(sslMode, '').unlisted).toBeNull();
	});

	// These fields were free text, so a stored credential can hold a value the
	// list does not name; dropping it would save a different mode.
	it('keeps a stored value the list does not name', () => {
		expect(selectOptions(sslMode, 'prefer')).toEqual({ options: sslMode.options, unlisted: 'prefer' });
	});

	it('reads a field with no options as an empty list', () => {
		expect(selectOptions({}, '')).toEqual({ options: [], unlisted: null });
	});
});

describe('a boolean field', () => {
	it('reads the spellings the server reads as on', () => {
		for (const on of ['true', 'TRUE', ' 1 ', 'yes', 'on']) expect(booleanValue(on)).toBe(true);
		for (const off of ['false', '0', '', 'no', undefined]) expect(booleanValue(off)).toBe(false);
	});
});

describe('what keeps a credential form from saving', () => {
	const fields = [
		{ key: 'host', kind: 'string', required: true },
		{ key: 'password', kind: 'string', required: true },
		{ key: 'json', kind: 'json', required: false }
	] as const;

	it('names a required field left empty', () => {
		expect(fieldProblems(fields, { host: '  ', password: 'x' }, () => false)).toEqual({ host: { kind: 'required' } });
	});

	it('lets an untouched stored secret keep its value', () => {
		expect(fieldProblems(fields, { host: 'db' }, (key) => key === 'password')).toEqual({});
	});

	it('names a JSON field that does not parse, and accepts one that does or is empty', () => {
		const problems = fieldProblems(fields, { host: 'db', password: 'x', json: '{"headers":' }, () => false);
		expect(problems.json?.kind).toBe('json');
		expect(fieldProblems(fields, { host: 'db', password: 'x', json: '{"headers":{}}' }, () => false)).toEqual({});
		expect(jsonProblem('')).toBeNull();
		expect(jsonProblem('{')).not.toBeNull();
	});
});

describe('who can reach an OAuth redirect URL (FEAT-fqmh01)', () => {
	it('reads localhost and 127.0.0.0/8 as loopback', () => {
		for (const url of [
			'http://127.0.0.1:18080/oauth/callback',
			'http://localhost:8080/oauth/callback',
			'http://flow.localhost/oauth/callback',
			'http://[::1]:8080/oauth/callback'
		]) {
			expect(redirectReach(url)).toBe('loopback');
		}
	});

	it('reads private ranges and network-only names as private', () => {
		for (const url of [
			'http://10.0.0.5:8080/oauth/callback',
			'http://172.16.4.1/oauth/callback',
			'http://192.168.1.20:8080/oauth/callback',
			'http://169.254.1.1/oauth/callback',
			'http://[fd12:3456::1]/oauth/callback',
			'http://kilasflow:8080/oauth/callback',
			'https://flow.internal/oauth/callback'
		]) {
			expect(redirectReach(url)).toBe('private');
		}
	});

	it('reads a public name or address as public', () => {
		for (const url of [
			'https://flow.example.com/oauth/callback',
			'https://flow.example.com/base/oauth/callback',
			'http://172.32.0.1/oauth/callback',
			'http://8.8.8.8/oauth/callback',
			'http://[2001:db8::1]/oauth/callback'
		]) {
			expect(redirectReach(url)).toBe('public');
		}
	});

	it('says nothing about an address it cannot read', () => {
		expect(redirectReach('')).toBe('public');
	});
});

describe('whether an OAuth credential has an account signed in', () => {
	it('follows the flag the server sends', () => {
		expect(connectionState({ connected: true })).toBe('connected');
		expect(connectionState({ connected: false })).toBe('not-connected');
	});

	it('is not a question for a type the server sends no flag for', () => {
		expect(connectionState({})).toBeNull();
		expect(connectionState(null)).toBeNull();
	});

	// FEAT-fqmh01: "Connected as …" needs an address; without one the
	// credential still reads as connected, and never as connected to nobody.
	it('names the account only for a connected credential the server has an address for', () => {
		expect(connectedAccount({ connected: true, connectedAs: 'ada@example.test' })).toBe('ada@example.test');
		expect(connectedAccount({ connected: true })).toBeNull();
		expect(connectedAccount({ connected: true, connectedAs: '  ' })).toBeNull();
		expect(connectedAccount({ connected: false, connectedAs: 'ada@example.test' })).toBeNull();
		expect(connectedAccount(null)).toBeNull();
	});
});

describe('the fields a form shows for the values it holds', () => {
	// The JWT type as the catalogue describes it.
	const jwt = [
		{ key: 'keyType', default: 'passphrase' },
		{ key: 'secret', visibleWhen: [{ key: 'keyType', equals: 'passphrase' }] },
		{ key: 'publicKey', visibleWhen: [{ key: 'keyType', equals: 'pemKey' }] },
		{ key: 'privateKey', visibleWhen: [{ key: 'keyType', equals: 'pemKey' }] },
		{ key: 'algorithm', default: 'HS256' }
	];
	const keys = (values: Record<string, string>) => shownFields(jwt, values).map((field) => field.key);

	it('shows only the key fields of the chosen key type', () => {
		expect(keys({ keyType: 'passphrase' })).toEqual(['keyType', 'secret', 'algorithm']);
		expect(keys({ keyType: 'pemKey' })).toEqual(['keyType', 'publicKey', 'privateKey', 'algorithm']);
	});

	it('reads an empty field as its default, as the select showing it does', () => {
		expect(keys({})).toEqual(['keyType', 'secret', 'algorithm']);
		expect(keys({ keyType: '' })).toEqual(['keyType', 'secret', 'algorithm']);
	});

	it('takes entries for one key as alternatives and asks every key named to match', () => {
		const fields = [
			{ key: 'mode' },
			{ key: 'region' },
			{ key: 'either', visibleWhen: [{ key: 'mode', equals: 'a' }, { key: 'mode', equals: 'b' }] },
			{ key: 'both', visibleWhen: [{ key: 'mode', equals: 'a' }, { key: 'region', equals: 'eu' }] }
		];
		const shown = (values: Record<string, string>) => shownFields(fields, values).map((field) => field.key);
		expect(shown({ mode: 'b', region: 'eu' })).toEqual(['mode', 'region', 'either']);
		expect(shown({ mode: 'a', region: 'eu' })).toEqual(['mode', 'region', 'either', 'both']);
		expect(shown({ mode: 'c' })).toEqual(['mode', 'region']);
	});

	it('shows every field of a type with no rules', () => {
		expect(shownFields([{ key: 'host' }, { key: 'port', visibleWhen: null }], {})).toHaveLength(2);
	});
});

describe('where a credential field sits in the request', () => {
	it('is the path the server locates a refusal on', () => {
		expect(fieldPath('host')).toBe('fields.host');
	});
});

describe('which credentials sign in through Connect (FEAT-c81kp3)', () => {
	it('connects every Google type and a generic OAuth2 credential that signs a person in', () => {
		expect(usesConnect('gmailOAuth2', {})).toBe(true);
		expect(usesConnect(OAUTH2_TYPE, {})).toBe(true);
		expect(usesConnect(OAUTH2_TYPE, { grantType: 'authorizationCode' })).toBe(true);
		expect(usesConnect(OAUTH2_TYPE, { grantType: 'pkce' })).toBe(true);
	});

	it('has no Connect for client credentials, whose token the server fetches, or for other types', () => {
		expect(usesConnect(OAUTH2_TYPE, { grantType: 'clientCredentials' })).toBe(false);
		expect(usesConnect('httpBearerAuth', {})).toBe(false);
	});

	it('never shows a field the server writes, on a Google or a generic OAuth2 credential', () => {
		for (const key of ['access_token', 'refresh_token', 'expiry']) {
			expect(serverWrittenField(OAUTH2_TYPE, key)).toBe(true);
			expect(serverWrittenField('googleDriveOAuth2Api', key)).toBe(true);
		}
		expect(serverWrittenField(OAUTH2_TYPE, 'clientSecret')).toBe(false);
		expect(serverWrittenField('httpHeaderAuth', 'access_token')).toBe(false);
	});

	it('connects the Slack OAuth2 type and never shows the bot or user tokens Connect writes on it', () => {
		expect(usesConnect(SLACK_OAUTH_TYPE, {})).toBe(true);
		for (const key of ['access_token', 'refresh_token', 'expiry', 'account', 'user_access_token', 'user_refresh_token', 'user_expiry']) {
			expect(serverWrittenField(SLACK_OAUTH_TYPE, key)).toBe(true);
		}
		for (const key of ['clientId', 'clientSecret', 'scope', 'userScope', 'signatureSecret']) {
			expect(serverWrittenField(SLACK_OAUTH_TYPE, key)).toBe(false);
		}
		expect(serverWrittenField(OAUTH2_TYPE, 'user_access_token')).toBe(false);
		expect(usesConnect('slackApi', {})).toBe(false);
	});

	it('says Google only for a Google type', () => {
		expect(isGoogleOAuthType('googleSheetsTriggerOAuth2Api')).toBe(true);
		expect(isGoogleOAuthType(OAUTH2_TYPE)).toBe(false);
	});

	it('connects the Outlook type with Microsoft and never shows the fields Connect writes on it', () => {
		expect(usesConnect('microsoftOutlookOAuth2Api', {})).toBe(true);
		expect(isMicrosoftOAuthType('microsoftOutlookOAuth2Api')).toBe(true);
		expect(isGoogleOAuthType('microsoftOutlookOAuth2Api')).toBe(false);
		expect(isMicrosoftOAuthType(OAUTH2_TYPE)).toBe(false);
		for (const key of ['access_token', 'refresh_token', 'expiry', 'account']) {
			expect(serverWrittenField('microsoftOutlookOAuth2Api', key)).toBe(true);
		}
		expect(serverWrittenField('microsoftOutlookOAuth2Api', 'tenantId')).toBe(false);
	});

	it('connects the Reddit type with Reddit, as neither Google nor Microsoft, and never shows the fields Connect writes on it', () => {
		expect(usesConnect(REDDIT_OAUTH_TYPE, {})).toBe(true);
		expect(isGoogleOAuthType(REDDIT_OAUTH_TYPE)).toBe(false);
		expect(isMicrosoftOAuthType(REDDIT_OAUTH_TYPE)).toBe(false);
		for (const key of ['access_token', 'refresh_token', 'expiry', 'account']) {
			expect(serverWrittenField(REDDIT_OAUTH_TYPE, key)).toBe(true);
		}
		expect(serverWrittenField(REDDIT_OAUTH_TYPE, 'clientId')).toBe(false);
		expect(serverWrittenField(REDDIT_OAUTH_TYPE, 'scope')).toBe(false);
	});

	it('connects the Supabase account type with Supabase, not the pasted-key one, and never shows the fields Connect writes on it', () => {
		expect(usesConnect(SUPABASE_OAUTH_TYPE, {})).toBe(true);
		expect(usesConnect('supabaseApi', {})).toBe(false);
		expect(isGoogleOAuthType(SUPABASE_OAUTH_TYPE)).toBe(false);
		for (const key of ['access_token', 'refresh_token', 'expiry', 'account']) {
			expect(serverWrittenField(SUPABASE_OAUTH_TYPE, key)).toBe(true);
		}
		for (const key of ['clientId', 'clientSecret']) {
			expect(serverWrittenField(SUPABASE_OAUTH_TYPE, key)).toBe(false);
		}
	});

	it('connects Google Analytics and YouTube like the other Google types, and hides what Connect writes', () => {
		for (const typeID of ['googleAnalyticsOAuth2Api', 'youTubeOAuth2Api']) {
			expect(isGoogleOAuthType(typeID)).toBe(true);
			expect(usesConnect(typeID, {})).toBe(true);
			expect(serverWrittenField(typeID, 'refresh_token')).toBe(true);
		}
	});

	it('connects the generic Google and Google Ads types, and lets the owner edit their scope and developer token', () => {
		for (const typeID of ['googleOAuth2Api', 'googleAdsOAuth2Api']) {
			expect(isGoogleOAuthType(typeID)).toBe(true);
			expect(usesConnect(typeID, {})).toBe(true);
			expect(serverWrittenField(typeID, 'access_token')).toBe(true);
			expect(serverWrittenField(typeID, 'scope')).toBe(false);
		}
		expect(serverWrittenField('googleAdsOAuth2Api', 'developerToken')).toBe(false);
	});
});

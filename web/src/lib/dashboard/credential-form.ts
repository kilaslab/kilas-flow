import type { CredentialResource, Field, PropertyOption } from '#lib/api/generated/models/index.js';

/**
 * The control one credential field is edited with.
 *
 * The catalogue names a kind per field; this is that kind read together with
 * masking. A JSON template is written by hand and has to be seen to be
 * written, so it is never masked: a secret one is simply not sent back once it
 * is stored. A secret of several lines, a PEM key say, is pasted, and no
 * password input keeps its line breaks, so it is a text box drawn as dots.
 */
export type FieldControl = 'text' | 'password' | 'number' | 'select' | 'switch' | 'json' | 'textarea' | 'secret-textarea';

export function fieldControl(field: Pick<Field, 'kind' | 'secret' | 'masked'>): FieldControl {
	switch (field.kind) {
		case 'number':
			return 'number';
		case 'boolean':
			return 'switch';
		case 'options':
			return 'select';
		case 'json':
			return 'json';
		case 'multiline':
			return field.secret || field.masked ? 'secret-textarea' : 'textarea';
		default:
			return field.secret || field.masked ? 'password' : 'text';
	}
}

/**
 * The choices a select offers: the declared ones, plus the value the
 * credential already holds when that is not among them.
 *
 * These fields were free text before they had options, so a stored credential
 * can hold a value the list does not name. Offering it keeps the select from
 * showing, and then saving, a different value than the one stored.
 */
export function selectOptions(
	field: Pick<Field, 'options'>,
	current: string
): { options: PropertyOption[]; unlisted: string | null } {
	const options = field.options ?? [];
	if (current === '' || options.some((option) => option.value === current)) return { options, unlisted: null };
	return { options, unlisted: current };
}

/**
 * A stored boolean field read the way the server reads it (dialtest.go's
 * boolField), so the switch shows what a connection will actually do.
 */
export function booleanValue(value: string | undefined): boolean {
	return ['true', '1', 'yes', 'on'].includes((value ?? '').trim().toLowerCase());
}

/**
 * What a pasted value says about the form's other fields. Google's JSON key
 * file names its account, so pasting the file fills in the account's address,
 * over the address of another account too: the two are refused together.
 */
export function readFromPaste(typeID: string, key: string, value: string): Record<string, string> {
	if (typeID !== 'googleApi' || key !== 'privateKey' || !value.trimStart().startsWith('{')) return {};
	try {
		const email = (JSON.parse(value) as { client_email?: unknown }).client_email;
		return typeof email === 'string' && email.trim() !== '' ? { email: email.trim() } : {};
	} catch {
		// Not the whole file yet, or not one: the server says what is wrong with it.
		return {};
	}
}

/** Why a JSON field's text does not parse, or null when it does or is empty. */
export function jsonProblem(text: string): string | null {
	if (text.trim() === '') return null;
	try {
		JSON.parse(text);
		return null;
	} catch (cause) {
		return cause instanceof Error ? cause.message : String(cause);
	}
}

/**
 * What a form cannot be saved with, per field key: a required field left
 * empty, or a JSON field that does not parse. A stored secret left untouched
 * is not empty: it keeps its stored value.
 */
export type FieldProblem = { kind: 'required' } | { kind: 'json'; detail: string };

export function fieldProblems(
	fields: readonly Pick<Field, 'key' | 'kind' | 'required'>[],
	values: Record<string, string>,
	keepsStored: (key: string) => boolean
): Record<string, FieldProblem> {
	const problems: Record<string, FieldProblem> = {};
	for (const field of fields) {
		const value = values[field.key] ?? '';
		if (keepsStored(field.key)) continue;
		if (field.required && value.trim() === '') {
			problems[field.key] = { kind: 'required' };
			continue;
		}
		if (field.kind === 'json') {
			const detail = jsonProblem(value);
			if (detail !== null) problems[field.key] = { kind: 'json', detail };
		}
	}
	return problems;
}

/**
 * The path a credential field has in the request body, which is where the
 * server locates a refusal about it (`body.fields.host`) and so the name the
 * form's errors are kept under.
 */
export function fieldPath(key: string): `fields.${string}` {
	return `fields.${key}`;
}

/**
 * The fields a form shows for the values it holds: a field with a
 * `visibleWhen` rule appears only while the fields it names hold the values
 * it names. Entries for one key are alternatives and every key named must
 * match, the rule node parameters follow.
 *
 * A field left empty is read as its default, the way the server and the
 * select reading it do, so a JWT credential with no stored key type shows the
 * passphrase field its default key type asks for.
 */
export function shownFields<Shown extends Pick<Field, 'key' | 'default' | 'visibleWhen'>>(
	fields: readonly Shown[],
	values: Record<string, string>
): Shown[] {
	const valueOf = (key: string) => values[key] || fields.find((field) => field.key === key)?.default || '';
	return fields.filter((field) => {
		const accepted = new Map<string, string[]>();
		for (const condition of field.visibleWhen ?? []) {
			accepted.set(condition.key, [...(accepted.get(condition.key) ?? []), String(condition.equals)]);
		}
		return [...accepted].every(([key, wanted]) => wanted.includes(valueOf(key)));
	});
}

/**
 * Who can reach an OAuth redirect URL.
 *
 * The URL is built from the address the dashboard was opened at when no
 * public URL is configured, so on a laptop or a LAN it names a place the
 * provider's sign-in cannot return to from anywhere else. `loopback` works
 * only in a browser on the server's own machine; `private` is an address
 * Google refuses as a redirect URI outright.
 */
export type RedirectReach = 'public' | 'loopback' | 'private';

export function redirectReach(redirectUrl: string): RedirectReach {
	let host: string;
	try {
		host = new URL(redirectUrl).hostname.toLowerCase();
	} catch {
		return 'public';
	}
	host = host.replace(/^\[|\]$/g, '');
	if (host === 'localhost' || host.endsWith('.localhost') || host === '::1' || /^127(\.\d{1,3}){3}$/.test(host)) {
		return 'loopback';
	}
	const octets = /^(\d{1,3})\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(host);
	if (octets) {
		const [first, second] = [Number(octets[1]), Number(octets[2])];
		const privateRange =
			first === 10 || (first === 172 && second >= 16 && second <= 31) || (first === 192 && second === 168) || (first === 169 && second === 254);
		return privateRange ? 'private' : 'public';
	}
	// Unique-local and link-local IPv6, and the names that only resolve
	// inside a network.
	if (/^f[cd][0-9a-f]{2}:/.test(host) || /^fe[89ab][0-9a-f]:/.test(host)) return 'private';
	const bareName = !host.includes('.') && !host.includes(':');
	if (host.endsWith('.local') || host.endsWith('.internal') || host.endsWith('.lan') || bareName) return 'private';
	return 'public';
}

/**
 * Whether an OAuth credential has an account signed in, or null for a type
 * that does not sign in through OAuth (the server leaves the flag out).
 */
export function connectionState(credential: Pick<CredentialResource, 'connected'> | null | undefined): 'connected' | 'not-connected' | null {
	if (!credential || credential.connected === undefined) return null;
	return credential.connected ? 'connected' : 'not-connected';
}

/**
 * The account a connected OAuth credential is signed in as, or null: for one
 * that is not connected, and for one the server has no address for (connected
 * before addresses were recorded, or the provider did not name the account).
 * Those read as plain "Connected".
 */
export function connectedAccount(credential: Pick<CredentialResource, 'connected' | 'connectedAs'> | null | undefined): string | null {
	if (!credential?.connected) return null;
	return credential.connectedAs?.trim() || null;
}

/** The Google credential types, which sign in through Connect with Google's own endpoints. */
const GOOGLE_OAUTH_TYPES = new Set([
	'googleDriveOAuth2Api',
	'gmailOAuth2',
	'googleSheetsOAuth2Api',
	'googleSheetsTriggerOAuth2Api',
	'googleCalendarOAuth2Api',
	'googleDocsOAuth2Api',
	'googleAnalyticsOAuth2Api',
	'googleTasksOAuth2Api',
	'youTubeOAuth2Api',
	'googleOAuth2Api',
	'googleAdsOAuth2Api'
]);

/** The Microsoft credential types, which sign in through Connect with the tenant's Microsoft identity platform endpoints. */
const MICROSOFT_OAUTH_TYPES = new Set(['microsoftOutlookOAuth2Api', 'microsoftExcelOAuth2Api']);

/** n8n's Reddit credential, which signs in through Connect with Reddit's own endpoints. */
export const REDDIT_OAUTH_TYPE = 'redditOAuth2Api';

/** n8n's generic OAuth2 credential, whose endpoints are its own fields. */
export const OAUTH2_TYPE = 'oAuth2Api';

/** Slack's OAuth2 credential, which signs in through Connect with Slack's own endpoints. */
export const SLACK_OAUTH_TYPE = 'slackOAuth2Api';

/** n8n's Supabase account credential, which signs in through Connect with Supabase's own endpoints. */
export const SUPABASE_OAUTH_TYPE = 'supabaseOAuth2Api';

/** The provider-fixed Connect types that are neither Google's nor Microsoft's and write the usual fields. */
const OTHER_CONNECT_TYPES = new Set([REDDIT_OAUTH_TYPE, SUPABASE_OAUTH_TYPE]);

/** The fields the server writes itself, from Connect or a token request, and the form never shows. */
const SERVER_WRITTEN_FIELDS = new Set(['access_token', 'refresh_token', 'expiry', 'account']);

/** Slack's user token, granted beside the bot token for the user scopes, which the server writes too. */
const SLACK_SERVER_WRITTEN_FIELDS = new Set([...SERVER_WRITTEN_FIELDS, 'user_access_token', 'user_refresh_token', 'user_expiry']);

export function isGoogleOAuthType(typeID: string): boolean {
	return GOOGLE_OAUTH_TYPES.has(typeID);
}

export function isMicrosoftOAuthType(typeID: string): boolean {
	return MICROSOFT_OAUTH_TYPES.has(typeID);
}

/**
 * Whether a credential of this type, holding these values, signs in through
 * the Connect popup: every Google and Microsoft type, Reddit's, Slack's, Supabase's, and a generic OAuth2
 * credential whose grant is authorization code or PKCE. A client-credentials one has nobody to
 * sign in: the server fetches its token. Mirrors credentials.UsesConnect.
 */
export function usesConnect(typeID: string, values: Record<string, string>): boolean {
	if (isGoogleOAuthType(typeID) || isMicrosoftOAuthType(typeID) || OTHER_CONNECT_TYPES.has(typeID) || typeID === SLACK_OAUTH_TYPE) return true;
	return typeID === OAUTH2_TYPE && (values.grantType?.trim() || 'authorizationCode') !== 'clientCredentials';
}

/** Whether a field of this type holds what the server writes, a token or the signed-in account, so it is never typed. */
export function serverWrittenField(typeID: string, key: string): boolean {
	if (typeID === SLACK_OAUTH_TYPE) return SLACK_SERVER_WRITTEN_FIELDS.has(key);
	return (isGoogleOAuthType(typeID) || isMicrosoftOAuthType(typeID) || OTHER_CONNECT_TYPES.has(typeID) || typeID === OAUTH2_TYPE) && SERVER_WRITTEN_FIELDS.has(key);
}

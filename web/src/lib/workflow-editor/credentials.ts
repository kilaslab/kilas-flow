import { getCredential } from '#lib/api/generated/credentials/credentials.js';
import type { Definition } from '#lib/api/generated/models/index.js';
import { ApiError } from '#lib/api/http.js';
import { withDefaults } from './visibility';

/**
 * Which credential types a node can authenticate with, read from the node's own
 * declaration.
 *
 * This used to be a map keyed by node type with `[]` as its default, and that
 * default was not cosmetic: the properties panel renders the credential picker
 * only when this returns something, so a node absent from the map got **no
 * credential selector at all** — not an empty one, not a disabled one, the
 * block simply did not render. A generated pack's node would have had no way to
 * attach the API key it needs.
 *
 * It remains a presentation-side hint: the server re-checks the type and the
 * credential's host scope before a secret is applied, so a client sending an
 * unsupported pairing is rejected at execution rather than trusted.
 */
export function credentialTypesFor(
	definition: Definition | undefined,
	parameters?: Record<string, unknown>
): string[] {
	const requirements = definition?.credentials ?? [];
	if (!parameters) return requirements.map((requirement) => requirement.type);
	// Read against the defaults the server applies too: an HTTP Request saved
	// before it had an Authentication parameter still signs with its generic
	// credential, so its picker must still show.
	const filled = withDefaults(definition?.parameters ?? [], parameters);
	const types = requirements.filter((requirement) => credentialRequirementVisible(requirement, filled)).map((requirement) => requirement.type);
	const named = namedCredentialType(definition, filled);
	if (named && !types.includes(named)) types.push(named);
	return types;
}

/**
 * The credential type a node names in one of its own parameters, when its
 * definition says it does: the HTTP Request's "Credential type" under
 * Predefined Credential Type. The type is the user's pick, so it cannot be
 * declared up front; the server admits exactly that one type. A value written
 * as an expression is only known at run time, so it offers no picker.
 */
function namedCredentialType(definition: Definition | undefined, parameters: Record<string, unknown>): string | undefined {
	const declared = definition?.credentialTypeParameter;
	if (!declared?.parameter) return undefined;
	if (!credentialRequirementVisible(declared, parameters)) return undefined;
	const value = parameters[declared.parameter];
	if (typeof value !== 'string') return undefined;
	const trimmed = value.trim();
	return trimmed && !trimmed.startsWith('=') ? trimmed : undefined;
}

/**
 * The credential an options or columns loader should read with: the one
 * attached for a type the node's current settings use, so a node switched
 * from OAuth2 to a service account does not keep reading with the credential
 * it no longer runs with. Falls back to any attached credential, as before.
 */
export function loaderCredentialId(
	definition: Definition | undefined,
	parameters: Record<string, unknown>,
	attached: Record<string, string> | undefined
): string | undefined {
	for (const typeID of credentialTypesFor(definition, parameters)) {
		const id = attached?.[typeID];
		if (id) return id;
	}
	return Object.values(attached ?? {})[0];
}

/**
 * Whether one credential requirement applies to the node's current
 * parameters. A requirement without a visibleWhen rule always applies; one
 * with entries follows the same OR-within-a-key, AND-across-keys rule as
 * property visibility, so the webhook panel does not offer basicAuth and
 * headerAuth while Authentication is None.
 */
function credentialRequirementVisible(
	requirement: { visibleWhen?: { key: string; equals: unknown }[] | null },
	parameters: Record<string, unknown>
): boolean {
	const shorthand = requirement.visibleWhen ?? [];
	if (shorthand.length === 0) return true;
	const merged: Record<string, unknown[]> = {};
	for (const condition of shorthand) {
		(merged[condition.key] ??= []).push(condition.equals);
	}
	return Object.entries(merged).every(([key, values]) => values.some((candidate) => parameters[key] === candidate));
}

/**
 * The credential a new node starts with: the only one it could use.
 *
 * A node that cannot run without a credential used to arrive with none
 * selected, also where there was nothing to choose, so a workflow built from
 * scratch failed on its first run. It is attached only when the node requires
 * one, as it is configured now, and exactly one listed credential fits any
 * type it accepts. Two that fit are a choice, and an optional credential is a
 * decision to send a secret, so both stay with the person.
 *
 * `listed` is what the node's picker shows. In an embedded editor the server
 * lists only what the session was granted.
 */
export function onlyFittingCredential<Listed extends { id: string; type: string }>(
	definition: Definition | undefined,
	parameters: Record<string, unknown> | undefined,
	listed: readonly Listed[]
): Listed | null {
	const filled = withDefaults(definition?.parameters ?? [], parameters ?? {});
	const asked = (definition?.credentials ?? []).some((requirement) => requirement.required && credentialRequirementVisible(requirement, filled));
	if (!asked) return null;
	const types = credentialTypesFor(definition, parameters ?? {});
	const fitting = listed.filter((credential) => types.includes(credential.type));
	return fitting.length === 1 ? fitting[0] : null;
}

/** Whether a node cannot run without a credential attached. */
export function requiresCredential(definition: Definition | undefined): boolean {
	return (definition?.credentials ?? []).some((requirement) => requirement.required);
}

/**
 * What the server says about one credential id a node names.
 *
 * `deleted` is the only verdict that flags anything, and it comes from one
 * source: GET /credentials/{id} answering 404. It is never inferred from the id
 * missing out of the credential list, because that list proves nothing about
 * absence: an embed session's listing is confined to the credentials its grant
 * names (and the endpoint itself is refused to it, 403), and the dashboard's
 * list can fail to load or hold only the first page. Anything but a plain 404
 * — a refusal, an outage, a dropped connection — is `unknown`.
 */
export type CredentialPresence = 'present' | 'deleted' | 'unknown';

/** Cache key for the verdicts on a set of ids, independent of their order. */
export function credentialPresenceKey(ids: readonly string[]): readonly string[] {
	return ['credential-presence', ...[...ids].sort()];
}

/**
 * The credential ids worth asking the server about: the ones the panel is
 * showing a picker for right now.
 *
 * An id counts only when its type is one the panel renders (a hidden type's
 * reference is not on screen, so nothing would display its verdict), only while
 * the credential section is shown, and only once the list has loaded (an empty
 * list before the load finishes would send every attached id to the server).
 * Ids the list holds are known to exist, and one id attached under two types is
 * asked about once. Each probe that finds a live credential makes the server
 * run its usage scan, so the set is kept as small as the UI it feeds.
 */
export function credentialIdsToProbe(input: {
	types: readonly string[];
	attached: Record<string, string> | undefined;
	listed: readonly { id: string }[];
	shown: boolean;
	listLoaded: boolean;
}): string[] {
	if (!input.shown || !input.listLoaded) return [];
	const known = new Set(input.listed.map((credential) => credential.id));
	const ids = new Set<string>();
	for (const type of input.types) {
		const id = input.attached?.[type];
		if (id && !known.has(id)) ids.add(id);
	}
	return [...ids];
}

/** Asks the server about each id on its own, so one failure cannot taint another. */
export async function probeCredentials(
	ids: readonly string[],
	read: (id: string, signal?: AbortSignal) => Promise<unknown> = (id, signal) => getCredential(id, { signal }),
	signal?: AbortSignal
): Promise<Record<string, CredentialPresence>> {
	const verdicts = await Promise.all(
		[...new Set(ids)].map(async (id): Promise<[string, CredentialPresence]> => {
			try {
				await read(id, signal);
				return [id, 'present'];
			} catch (error) {
				return [id, error instanceof ApiError && error.status === 404 ? 'deleted' : 'unknown'];
			}
		})
	);
	return Object.fromEntries(verdicts);
}

/** Whether the server's verdict on this id is that the credential is gone. */
export function credentialGone(verdicts: Record<string, CredentialPresence> | undefined, id: string): boolean {
	return verdicts?.[id] === 'deleted';
}

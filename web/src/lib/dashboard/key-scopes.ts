import * as m from '#lib/paraglide/messages.js';

/**
 * What a key or a connected app may do, said in one line. The order is the one
 * the choices are offered in, so two that hold the same read the same.
 */
const MAY: [scope: string, says: () => string][] = [
	['workflow:read', m.settings_apps_may_read],
	['workflow:write', m.settings_apps_may_write],
	['workflow:run', m.settings_apps_may_run],
	['workflow:activate', m.settings_apps_may_activate],
	['datastore:read', m.settings_key_may_read_tables],
	['datastore:write', m.settings_key_may_write_tables]
];

/**
 * Reading comes with every other scope on the server, whether or not the key
 * names it, and "changes them" needs what it changes said first. A scope this
 * build does not know is shown as it is.
 */
export function describeScopes(scopes: readonly string[]): string {
	const held = new Set(scopes);
	for (const area of ['workflow', 'datastore']) {
		if (scopes.some((scope) => MAY.some(([known]) => known === scope) && scope.startsWith(`${area}:`))) held.add(`${area}:read`);
	}
	const said = MAY.filter(([scope]) => held.has(scope)).map(([, says]) => says());
	const unknown = scopes.filter((scope) => !MAY.some(([known]) => known === scope));
	return [...said, ...unknown].join(', ');
}

/** The same for an API key, which without scopes may do everything. */
export function describeKey(key: { scopes?: readonly string[] | null; workflowId?: string }): string {
	const may = key.scopes?.length ? describeScopes(key.scopes) : m.settings_key_may_everything();
	return key.workflowId ? `${may} ${m.settings_key_one_workflow()}` : may;
}

/** The boxes somebody ticks under "Only what I choose". Reading workflows is always part of it. */
export interface KeyChoice {
	write: boolean;
	run: boolean;
	activate: boolean;
	readTables: boolean;
	writeTables: boolean;
}

/** What an agent needs to build a workflow and try it. Switching it on stays with people. */
export const AGENT_CHOICE: KeyChoice = { write: true, run: true, activate: false, readTables: false, writeTables: false };
export const READ_ONLY_CHOICE: KeyChoice = { ...AGENT_CHOICE, write: false, run: false };

export function chosenScopes(choice: KeyChoice): string[] {
	const scopes = ['workflow:read'];
	if (choice.write) scopes.push('workflow:write');
	if (choice.run) scopes.push('workflow:run');
	// It reaches only the workflows the key made, so a key that makes none has no use for it.
	if (choice.write && choice.activate) scopes.push('workflow:activate');
	if (choice.readTables || choice.writeTables) scopes.push('datastore:read');
	if (choice.writeTables) scopes.push('datastore:write');
	return scopes;
}

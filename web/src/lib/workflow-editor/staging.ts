import type { CredentialResource, StageWorkflowInputBody, StagingNeedResource, StagingResource } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

/**
 * What the staging panel works out from the server's answer. The server is the
 * judge of all of it; this only keeps a request that it would refuse from
 * being sent, and says why.
 */

/** What was chosen for each need, by needKey. Empty is not chosen. */
export type StagingChoices = Record<string, string>;

/** A need's own key: an id is unique within its kind only. */
export function needKey(need: Pick<StagingNeedResource, 'kind' | 'id'>): string {
	return `${need.kind}:${need.id}`;
}

/**
 * The needs that have something to choose. One that an expression names while
 * it runs has no id, so there is nothing to put a counterpart beside.
 */
export function choosable(needs: readonly StagingNeedResource[] | null | undefined): StagingNeedResource[] {
	return (needs ?? []).filter((need) => need.id !== '');
}

/** The needs an expression names while the workflow runs. */
export function chosenByExpression(needs: readonly StagingNeedResource[] | null | undefined): StagingNeedResource[] {
	return (needs ?? []).filter((need) => need.id === '');
}

/** What a need is called by its kind. */
export function needKindName(need: Pick<StagingNeedResource, 'kind'>): string {
	switch (need.kind) {
		case 'credential':
			return m.staging_kind_credential();
		case 'dataTable':
			return m.staging_kind_data_table();
		case 'workflow':
			return m.staging_kind_workflow();
		default:
			return m.staging_kind_collection();
	}
}

/** What there is one of, as what a step does with it. */
export function sharedNeedName(need: Pick<StagingNeedResource, 'id'>): string {
	switch (need.id) {
		case 'files':
			return m.staging_shared_files();
		case 'commands':
			return m.staging_shared_commands();
		default:
			return m.staging_shared_workspace();
	}
}

type Named = { id: string; name: string };

/** What could stand in for a need: everything of its kind but production's own. A credential has to be of the same type. */
export function counterparts(need: StagingNeedResource, of: { credentials: readonly CredentialResource[]; tables: readonly Named[]; workflows: readonly Named[] }): Named[] {
	const all: readonly Named[] =
		need.kind === 'credential' ? of.credentials.filter((credential) => credential.type === need.credentialType) : need.kind === 'dataTable' ? of.tables : need.kind === 'workflow' ? of.workflows : [];
	return all.filter((candidate) => candidate.id !== need.id).map(({ id, name }) => ({ id, name }));
}

/** The kinds whose counterparts the panel has to ask the server for. */
export function needsTables(needs: readonly StagingNeedResource[]): boolean {
	return needs.some((need) => need.kind === 'dataTable');
}

export function needsWorkflows(needs: readonly StagingNeedResource[]): boolean {
	return needs.some((need) => need.kind === 'workflow');
}

/** Whether a new credential can be made for a need: its type has to be known. */
export function takesNewCredential(need: StagingNeedResource): boolean {
	return need.kind === 'credential' && Boolean(need.credentialType);
}

/** Whether a need is named by typing: a collection has no list of its own. */
export function isCollection(need: StagingNeedResource): boolean {
	return need.kind === 'collection';
}

/** What is chosen now, as the server has it. */
export function savedChoices(needs: readonly StagingNeedResource[] | null | undefined): StagingChoices {
	return Object.fromEntries(choosable(needs).map((need) => [needKey(need), need.using ?? '']));
}

/** The needs nobody has chosen anything for yet. */
export function unchosen(needs: readonly StagingNeedResource[] | null | undefined, choices: StagingChoices): StagingNeedResource[] {
	return choosable(needs).filter((need) => !choices[needKey(need)]?.trim());
}

/**
 * The request that puts a revision on staging with these choices. Only what the
 * revision uses is sent: the server keeps the rest as it was chosen before,
 * which covers a counterpart set from the CLI for something an expression names.
 */
export function stageRequest(versionId: string, needs: readonly StagingNeedResource[] | null | undefined, choices: StagingChoices): StageWorkflowInputBody {
	const body = { versionId, credentials: {}, dataTables: {}, workflows: {}, collections: {}, allow: [] } as Required<Omit<StageWorkflowInputBody, '$schema' | 'reason'>>;
	for (const need of choosable(needs)) {
		const using = (choices[needKey(need)] ?? '').trim();
		switch (need.kind) {
			case 'credential':
				body.credentials[need.id] = using;
				break;
			case 'dataTable':
				body.dataTables[need.id] = using;
				break;
			case 'workflow':
				body.workflows[need.id] = using;
				break;
			case 'collection':
				body.collections[need.id] = using;
				break;
			case 'shared':
				if (using) body.allow.push(need.id as (typeof body.allow)[number]);
		}
	}
	return body;
}

/** Whether staging would change: another revision, other choices, or nothing there now. */
export function stagingChanges(status: StagingResource, choices: StagingChoices): boolean {
	if (!status.active || status.staged?.id !== status.latest.id) return true;
	const saved = savedChoices(status.needs);
	return Object.keys(saved).some((key) => saved[key] !== (choices[key] ?? '').trim());
}

/** Whether promoting would change what production runs. */
export function canPromote(status: StagingResource): boolean {
	return status.active && status.staged !== undefined && status.staged.id !== status.production?.id;
}

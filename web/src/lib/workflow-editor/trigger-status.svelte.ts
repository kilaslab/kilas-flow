import { getContext, setContext } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';

import { WorkflowTriggerResourceProblem as Problem, type Node, type WorkflowTriggerResource } from '#lib/api/generated/models/index.js';
import { clockTime } from '#lib/dashboard/when.js';
import * as m from '#lib/paraglide/messages.js';

/**
 * How the triggers of an active workflow are doing: those that poll a service or
 * hold a connection open, which can fail without a run to show for it.
 *
 * The server names a problem by a code alone. The error itself can hold a host or
 * a login, and is in the server's log.
 */

/** What a trigger is to somebody who looks at the canvas. */
export type TriggerTone = 'ok' | 'pending' | 'warning' | 'failing';

export function triggerTone(trigger: WorkflowTriggerResource): TriggerTone {
	if (trigger.state === 'failing' || trigger.problem === Problem.over_limit) return 'failing';
	if (trigger.problem) return 'warning';
	return trigger.state === 'ok' ? 'ok' : 'pending';
}

const PROBLEMS: Record<Problem, () => string> = {
	unreachable: m.trigger_problem_unreachable,
	timeout: m.trigger_problem_timeout,
	tls: m.trigger_problem_tls,
	address_not_allowed: m.trigger_problem_address_not_allowed,
	login_refused: m.trigger_problem_login_refused,
	no_access: m.trigger_problem_no_access,
	not_found: m.trigger_problem_not_found,
	credential_missing: m.trigger_problem_credential_missing,
	credential_unusable: m.trigger_problem_credential_unusable,
	in_use: m.trigger_problem_in_use,
	too_large: m.trigger_problem_too_large,
	rate_limited: m.trigger_problem_rate_limited,
	service_error: m.trigger_problem_service_error,
	unexpected_answer: m.trigger_problem_unexpected_answer,
	queue_full: m.trigger_problem_queue_full,
	partition_offline: m.trigger_problem_partition_offline,
	over_limit: m.trigger_problem_over_limit,
	monthly_limit: m.trigger_problem_monthly_limit,
	other: m.trigger_problem_other
};

/** One or two sentences on a trigger, whatever its state. */
export function triggerStatusText(trigger: WorkflowTriggerResource, now = new Date()): string {
	if (trigger.problem) {
		const problem = fullProblem(trigger);
		const next = triggerTone(trigger) === 'warning' || trigger.problem === Problem.over_limit ? '' : nextTry(trigger, now);
		return next ? `${problem} ${next}` : problem;
	}
	if (trigger.kind === 'connection') {
		if (trigger.state === 'ok') return trigger.since ? m.trigger_connected_since({ time: clockTime(trigger.since, now) }) : m.trigger_connected();
		return trigger.state === 'waiting' ? m.trigger_waiting() : m.trigger_connecting();
	}
	if (!trigger.lastCheckAt) return m.trigger_first_check();
	return trigger.nextCheckAt && Date.parse(trigger.nextCheckAt) > now.getTime()
		? m.trigger_checked_next({ last: clockTime(trigger.lastCheckAt, now), next: clockTime(trigger.nextCheckAt, now) })
		: m.trigger_checked({ last: clockTime(trigger.lastCheckAt, now) });
}

/** A newer server may know a problem this page does not. */
function problemText(problem: Problem): string {
	return (PROBLEMS[problem] ?? PROBLEMS.other)();
}

/** What is wrong, with what a trigger has of its own beside a used up month. */
function fullProblem(trigger: WorkflowTriggerResource): string {
	const problem = problemText(trigger.problem ?? Problem.other);
	return trigger.ownProblem ? `${problem} ${m.trigger_own_problem({ problem: problemText(trigger.ownProblem) })}` : problem;
}

function nextTry(trigger: WorkflowTriggerResource, now: Date): string {
	if (trigger.problem === Problem.monthly_limit) return trigger.nextCheckAt ? m.trigger_starts_again({ time: clockTime(trigger.nextCheckAt, now) }) : '';
	if (trigger.kind === 'connection') return m.trigger_tries_again();
	return trigger.nextCheckAt && Date.parse(trigger.nextCheckAt) > now.getTime()
		? m.trigger_next_try({ time: clockTime(trigger.nextCheckAt, now) })
		: m.trigger_tries_now();
}

export type TriggerNote = { key: string; nodeID: string; name: string; tone: 'warning' | 'failing'; text: string; problem: string };

/**
 * The triggers worth a line above the canvas, those that start nothing first. The
 * key is the problem and not its wording, so that one that was dismissed stays
 * dismissed while its next try moves on, and comes back with another problem.
 */
export function triggerNotes(triggers: readonly WorkflowTriggerResource[], nodes: readonly Node[], now = new Date()): TriggerNote[] {
	const names = new Map(nodes.map((node) => [node.id, node.name]));
	return triggers
		.map((trigger) => ({ trigger, tone: triggerTone(trigger) }))
		.filter((entry): entry is { trigger: WorkflowTriggerResource; tone: 'warning' | 'failing' } => entry.tone === 'warning' || entry.tone === 'failing')
		.sort((left, right) => Number(right.tone === 'failing') - Number(left.tone === 'failing'))
		.map(({ trigger, tone }) => ({
			key: `${trigger.nodeId} ${trigger.problem} ${trigger.ownProblem ? `${trigger.ownProblem} ` : ''}${trigger.since ?? ''}`,
			nodeID: trigger.nodeId,
			name: names.get(trigger.nodeId) ?? m.trigger_removed_name(),
			tone,
			text: triggerStatusText(trigger, now),
			problem: fullProblem(trigger)
		}));
}

/**
 * When to ask the server again, in milliseconds: soon while a trigger is only
 * starting. A workflow whose triggers all wait to be called has none listed until
 * the workspace has used its runs for the month, so it asks now and then.
 */
export function triggerRefetchInterval(triggers: readonly WorkflowTriggerResource[] | undefined): number | false {
	if (!triggers) return false;
	if (triggers.length === 0) return 60_000;
	return triggers.some((trigger) => trigger.state === 'starting') ? 2_000 : 10_000;
}

const KEY = Symbol('kilasflow.trigger-status');

/** Keyed by node, and read by a tile through context: see run-overlay. */
export type TriggerStatuses = SvelteMap<string, WorkflowTriggerResource>;

export function createTriggerStatuses(): TriggerStatuses {
	const statuses: TriggerStatuses = new SvelteMap();
	setContext(KEY, statuses);
	return statuses;
}

/** Undefined on a canvas that shows no live workflow, such as a replay. */
export function getTriggerStatuses(): TriggerStatuses | undefined {
	return getContext<TriggerStatuses | undefined>(KEY);
}

/** Makes `held` say what the server said, writing only what changed. */
export function syncTriggerStatuses(held: Map<string, WorkflowTriggerResource>, next: readonly WorkflowTriggerResource[]): void {
	const wanted = new Map(next.map((trigger) => [trigger.nodeId, trigger]));
	for (const key of [...held.keys()]) if (!wanted.has(key)) held.delete(key);
	for (const [key, trigger] of wanted) if (JSON.stringify(held.get(key)) !== JSON.stringify(trigger)) held.set(key, trigger);
}

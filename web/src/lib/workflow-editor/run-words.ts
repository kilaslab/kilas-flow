import type { Component } from 'svelte';

import Ban from '@lucide/svelte/icons/ban';
import Check from '@lucide/svelte/icons/check';
import CircleDashed from '@lucide/svelte/icons/circle-dashed';
import Clock from '@lucide/svelte/icons/clock';
import Layers2 from '@lucide/svelte/icons/layers-2';
import History from '@lucide/svelte/icons/history';
import LoaderCircle from '@lucide/svelte/icons/loader-circle';
import Minus from '@lucide/svelte/icons/minus';
import PencilLine from '@lucide/svelte/icons/pencil-line';
import Pin from '@lucide/svelte/icons/pin';
import X from '@lucide/svelte/icons/x';

import { dateLocale } from '#lib/i18n/date-locale.js';
import * as m from '#lib/paraglide/messages.js';

// How a run's state, length and time read, apart from execution.ts: every
// list and status pill needs these, and that file brings the node catalogue's
// looks and ports along, which only a canvas or a trace needs.

export function executionDurationMs(execution: { startedAt: string; finishedAt?: string }): number | null {
	if (!execution.finishedAt) return null;
	const started = Date.parse(execution.startedAt);
	const finished = Date.parse(execution.finishedAt);
	if (Number.isNaN(started) || Number.isNaN(finished)) return null;
	return finished - started;
}

export function formatDuration(milliseconds: number | null | undefined): string {
	if (milliseconds === null || milliseconds === undefined || Number.isNaN(milliseconds)) {
		return m.executions_duration_unknown();
	}
	if (milliseconds < 1000) return m.executions_duration_milliseconds({ value: Math.round(milliseconds) });
	if (milliseconds < 60_000) {
		return m.executions_duration_seconds({ value: Math.round(milliseconds / 100) / 10 });
	}
	const minutes = Math.floor(milliseconds / 60_000);
	const seconds = Math.round((milliseconds % 60_000) / 1000);
	return m.executions_duration_minutes_seconds({ minutes, seconds });
}

/** A calendar day (2001-05-12), which has no time zone to be moved by. */
export function formatDay(value: string, locale?: string): string {
	return new Date(`${value}T00:00:00Z`).toLocaleDateString(locale ?? dateLocale(), { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' });
}

export function formatTimestamp(value: string | undefined, locale?: string): string {
	if (!value) return m.executions_timestamp_unknown();
	const date = new Date(value);
	// Year 1 is robfig/cron's zero time, not a real run: an impossible cron
	// used to have it stored as lastRunAt/nextRunAt and shown as "Jan 1,
	// 07:07:12" (BUG-g7ffj1). It reads the same as no timestamp at all.
	if (Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1) {
		return m.executions_timestamp_unknown();
	}
	// `locale` is the embed's: a host that named its editor's language wants
	// its dates in it too. Left out, the app's own language decides. The year
	// is there when it is another one: a data table's date may be long past.
	const year = date.getFullYear() === new Date().getFullYear() ? {} : ({ year: 'numeric' } as const);
	return date.toLocaleString(locale ?? dateLocale(), { ...year, month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

/**
 * The semantic register a status renders in (FEAT-r8ph93).
 *
 * The brand accent is reserved for the primary action, selection, focus and
 * links; a status — run state, workflow state, revision role — always speaks
 * in one of the four state hues or in neutral, whatever surface paints it.
 * `waiting` rides `info` because it is a run in flight that paused for input,
 * not a fault; `cancelled`/`cancelling` ride `warning` because a person
 * stopped them, which is news even when nothing failed.
 */
export type StatusToken = 'success' | 'danger' | 'warning' | 'info' | 'neutral';

/** The one status→token map every status-painting surface reads. */
export function statusToken(status: string): StatusToken {
	switch (status) {
		case 'succeeded':
		case 'published':
		case 'active':
			return 'success';
		case 'failed':
			return 'danger';
		case 'running':
		case 'queued':
		case 'waiting':
		case 'staged':
			return 'info';
		case 'cancelled':
		case 'cancelling':
		case 'unpublished':
		case 'unstaged':
			return 'warning';
		default:
			// skipped, pinned, reused, draft, paused, the server's trigger tokens and
			// anything unknown: neutral, never the accent.
			return 'neutral';
	}
}

/** Utility classes per register, on the *-subtle tokens the contrast pairs hold. */
const TONE_CLASSES: Record<StatusToken, string> = {
	success: 'bg-(--kf-success-subtle) text-(--kf-success) border-(--kf-success)/30',
	danger: 'bg-(--kf-danger-subtle) text-(--kf-danger) border-(--kf-danger)/30',
	warning: 'bg-(--kf-warning-subtle) text-(--kf-warning) border-(--kf-warning)/30',
	info: 'bg-(--kf-info-subtle) text-(--kf-info) border-(--kf-info)/30',
	neutral: 'bg-muted text-muted-foreground border-border'
};

/**
 * Tailwind classes per status, so list rows and canvas badges agree.
 *
 * Every register paints its text on its own subtle tint, which is the pair
 * tokens.contrast.test.ts holds at ≥4.5:1 in both themes — the failed text no
 * longer needs the old foreground mix-in, and running/waiting no longer borrow
 * the accent.
 */
export function statusTone(status: string): string {
	return TONE_CLASSES[statusToken(status)];
}

/**
 * The glyph a status renders with, or null for one this map does not know
 * (the caller draws a dot). A status never travels on colour alone.
 */
const STATUS_ICONS: Record<string, Component> = {
	succeeded: Check,
	published: Check,
	active: Check,
	failed: X,
	running: LoaderCircle,
	queued: Clock,
	waiting: Clock,
	cancelled: Ban,
	cancelling: CircleDashed,
	unpublished: Ban,
	staged: Layers2,
	unstaged: Ban,
	skipped: Minus,
	pinned: Pin,
	reused: History,
	draft: PencilLine
};

export function statusIcon(status: string): Component | null {
	return STATUS_ICONS[status] ?? null;
}

/**
 * The status labels the catalogs carry, including the client-only `skipped`.
 *
 * Declared rather than switched on, so every message keeps a reference the
 * tree-shaker can see, and a status with no entry (`manual`, `schedule` — the
 * server's trigger tokens) falls through to the capitalised token below.
 */
const STATUS_LABELS: Partial<Record<string, () => string>> = {
	queued: m.executions_status_queued,
	running: m.executions_status_running,
	cancelling: m.executions_status_cancelling,
	waiting: m.executions_status_waiting,
	succeeded: m.executions_status_succeeded,
	failed: m.executions_status_failed,
	cancelled: m.executions_status_cancelled,
	skipped: m.executions_status_skipped,
	pinned: m.executions_status_pinned,
	reused: m.executions_status_reused
};

/** Human label for a status, including the client-only `skipped`. */
export function statusLabel(status: string): string {
	return STATUS_LABELS[status]?.() ?? status.charAt(0).toUpperCase() + status.slice(1);
}

/**
 * The trigger tokens a run is recorded with, mirroring `execution.Trigger` in
 * internal/execution/records.go and the filter `parseExecutionTrigger`
 * accepts, in the order a filter offers them.
 */
export const EXECUTION_TRIGGERS = ['manual', 'webhook', 'schedule', 'poll', 'queue', 'hostEvent', 'tool', 'subworkflow'] as const;

export type ExecutionTrigger = (typeof EXECUTION_TRIGGERS)[number];

const TRIGGER_LABELS: Record<ExecutionTrigger, () => string> = {
	manual: m.executions_trigger_manual,
	webhook: m.executions_trigger_webhook,
	schedule: m.executions_trigger_schedule,
	poll: m.executions_trigger_poll,
	queue: m.executions_trigger_queue,
	hostEvent: m.executions_trigger_host_event,
	tool: m.executions_trigger_tool,
	subworkflow: m.executions_trigger_subworkflow
};

/**
 * Human label for a run's trigger, in the reader's language.
 *
 * A token this build does not know (a trigger added server-side later) falls
 * back to the token itself, capitalised.
 */
export function triggerLabel(trigger: string): string {
	return (TRIGGER_LABELS as Partial<Record<string, () => string>>)[trigger]?.() ?? statusLabel(trigger);
}

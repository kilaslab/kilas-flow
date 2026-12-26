<script lang="ts">
	import { onMount } from 'svelte';

	import ArrowLeft from '@lucide/svelte/icons/arrow-left';

	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import { localizeDefinitions } from '#lib/i18n/node-copy.js';
	import { message } from '#lib/api/http.js';
	import { createGetExecution, createGetExecutionDocument } from '#lib/api/generated/executions/executions.js';
	import { createListNodeTypes } from '#lib/api/generated/nodes/nodes.js';
	import type { Definition, ExecutionDocumentResource, ExecutionResource } from '#lib/api/generated/models/index.js';
	import ExecutionCustomData from '#lib/components/dashboard/execution-custom-data.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import ExecutionTrace from '#lib/components/workflow-editor/execution-trace.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { isTerminalStatus } from '#lib/workflow-editor/event-stream.svelte.js';
	import { executionDurationMs, formatDuration, formatTimestamp, triggerLabel } from '#lib/workflow-editor/execution.js';
	import { hasStatus } from '#lib/workflow-editor/save-feedback.js';
	import { SHOWN_RUN } from '#lib/workflow-editor/shown-run.js';
	import { actorName } from '#lib/workflow-editor/version-history.js';
	import EmbedBrandBar from './embed-brand-bar.svelte';
	import { traceRefetchInterval } from './executions';
	import { linkToHost, notifyHost } from './host-link.svelte';
	import type { EmbedSession } from './session.svelte';

	/**
	 * A read-only trace of one past run, inside the embed (FEAT-t58m89).
	 *
	 * It is the dashboard's execution page without anything that acts on the
	 * run: the same canvas with the run drawn over it, the same per-node
	 * inspector and AI calls (ExecutionTrace, shared), under a header that
	 * names the run's status, trigger and timing and offers no Stop, Retry or
	 * Delete. The server's ownership check is what confines it: a run of
	 * another workflow or tenant answers 404, and this frame says so in the
	 * host's language rather than showing a blank canvas.
	 *
	 * Mounted only after the handshake, like the editor, so every query here
	 * is created with the embed token already attached.
	 */
	let {
		session,
		executionId,
		onBack
	}: {
		session: EmbedSession;
		/** The run to show; null when the host's `?execution=` was not an execution id at all. */
		executionId: string | null;
		/** Shown as "All runs" when the trace was opened from the embedded run list. */
		onBack?: () => void;
	} = $props();

	linkToHost(() => session, 'trace', undefined, () => {
		if (execution.isError) void execution.refetch();
		if (version.isError) void version.refetch();
		if (nodeTypes.isError) void nodeTypes.refetch();
	});

	// Opened over the run list, the row that had focus is gone: the keyboard
	// goes on from the way back. A trace the host opened takes no focus.
	let back = $state<HTMLElement | null>(null);
	onMount(() => back?.focus());

	const execution = createGetExecution<ExecutionResource>(() => executionId ?? '', () => SHOWN_RUN, () => ({
		query: {
			enabled: executionId !== null,
			// The embed cannot follow a run over its event stream (an
			// EventSource sends no embed header), so a run that has not
			// finished is re-read until it has.
			refetchInterval: (query) => {
				const response = query.state.data;
				return response?.status === 200 ? traceRefetchInterval(response.data.status) : false;
			},
			select: (response) => {
				if (response.status !== 200) throw new Error(m.executions_unexpected_execution());
				return response.data;
			}
		}
	}));
	const nodeTypes = createListNodeTypes<Definition[]>(() => {
		// Read here, not in `select`: a change of language builds the list again.
		const locale = currentLocale();
		return {
			query: {
				select: (response) => {
					if (response.status !== 200) throw new Error(m.executions_unexpected_node_catalogue());
					return localizeDefinitions(response.data ?? [], locale);
				}
			}
		};
	});
	// The document the run executed, not the workflow's current draft: the
	// graph may have changed since. The same read the dashboard's page makes.
	const version = createGetExecutionDocument<ExecutionDocumentResource>(
		() => execution.data?.id ?? '',
		() => ({
			query: {
				enabled: Boolean(execution.data),
				select: (response) => {
					if (response.status !== 200) throw new Error(m.executions_unexpected_workflow_revision());
					return response.data;
				}
			}
		})
	);

	const status = $derived(execution.data?.status ?? 'queued');
	const runActor = $derived(actorName(execution.data?.actorKind, execution.data?.actorLabel));
	const duration = $derived(execution.data ? executionDurationMs(execution.data) : null);
	const missing = $derived(executionId === null || (execution.isError && hasStatus(execution.error, 404)));

	// A run that cannot be shown is the host's business too: the `error`
	// event is how a host learns the frame it mounted is showing a card
	// rather than a trace. Fired on the transition into failure.
	let announcedFailure = false;
	$effect(() => {
		const failed = executionId === null || (execution.isError && !execution.data);
		if (!failed) {
			announcedFailure = false;
			return;
		}
		if (announcedFailure) return;
		announcedFailure = true;
		notifyHost(session, 'error', {
			code: missing ? 'not-found' : 'load-failed',
			message: missing ? m.embed_execution_not_found() : message(execution.error)
		});
	});
</script>

<EmbedBrandBar branding={session.branding} readOnly />

<div class="min-h-0 flex-1 overflow-y-auto p-3">
	<section data-testid="embed-execution-trace" class="flex flex-col gap-3">
		{#if onBack}
			<div>
				<Button bind:ref={back} variant="ghost" onclick={onBack} data-testid="embed-back-to-runs"><ArrowLeft aria-hidden="true" />{m.embed_back_to_runs()}</Button>
			</div>
		{/if}

		{#if missing || (execution.isError && !execution.data)}
			<div class="grid place-items-center p-6">
				<div role="alert" class="max-w-md rounded-xl border border-destructive/25 bg-destructive/5 p-5 text-center">
					<h1 class="font-semibold">{m.embed_execution_load_failed()}</h1>
					<p class="mt-1 text-sm leading-6 text-muted-foreground">{missing ? m.embed_execution_not_found() : message(execution.error)}</p>
					{#if !missing}
						<Button class="mt-4" variant="outline" onclick={() => void execution.refetch()}>{m.common_try_again()}</Button>
					{/if}
				</div>
			</div>
		{:else if execution.isPending || !execution.data}
			<p aria-live="polite" class="grid place-items-center p-6 text-sm text-muted-foreground">{m.embed_execution_loading()}</p>
		{:else}
			<!-- A re-read that fails once the trace is on screen is a refresh
			     failure, not a reason to take the trace away. -->
			{#if execution.isError}
				<div role="alert" class="flex flex-wrap items-center gap-2 rounded-lg border border-destructive/25 bg-destructive/5 p-3">
					<p class="min-w-0 flex-1 text-xs leading-5 text-destructive">{m.executions_stale_refresh({ message: message(execution.error) })}</p>
					<Button variant="outline" onclick={() => void execution.refetch()}>{m.executions_refresh()}</Button>
				</div>
			{/if}
			<div class="flex flex-wrap items-start justify-between gap-3">
				<div class="min-w-0">
					<div class="flex flex-wrap items-center gap-2">
						<h1 class="text-base font-semibold tracking-tight">{m.embed_execution_heading()}</h1>
						<StatusBadge {status} />
					</div>
					{#if version.data?.document.name || execution.data.draft}
						<p class="mt-1 text-xs text-muted-foreground">
							{version.data?.document.name ?? ''}{#if execution.data.draft}{version.data?.document.name ? ' · ' : ''}{m.executions_draft_run()}{/if}
						</p>
					{/if}
					{#if Object.keys(execution.data.customData ?? {}).length > 0}
						<div class="mt-1"><ExecutionCustomData data={execution.data.customData} /></div>
					{/if}
					<!-- What a host's support asks for, and nobody else reads. -->
					<details class="mt-1 text-xs text-muted-foreground">
						<summary class="cursor-pointer underline-offset-4 hover:underline">{m.executions_technical_detail()}</summary>
						<p class="mt-1 font-mono break-all" data-testid="embed-execution-id">{execution.data.id}</p>
					</details>
				</div>
				<dl class="grid grid-cols-2 gap-x-6 gap-y-1 text-sm sm:grid-cols-4">
					<div>
						<dt class="text-xs text-muted-foreground">{m.executions_trigger()}</dt>
						<dd class="mt-1" data-testid="embed-execution-trigger">{triggerLabel(execution.data.trigger)}{#if runActor}{' · '}{runActor}{/if}</dd>
					</div>
					<div>
						<dt class="text-xs text-muted-foreground">{m.executions_started()}</dt>
						<dd class="mt-1">{formatTimestamp(execution.data.startedAt, session.locale)}</dd>
					</div>
					<div>
						<dt class="text-xs text-muted-foreground">{m.executions_finished_at()}</dt>
						<dd class="mt-1">{formatTimestamp(execution.data.finishedAt, session.locale)}</dd>
					</div>
					<div>
						<dt class="text-xs text-muted-foreground">{m.executions_duration()}</dt>
						<dd class="mt-1 tabular-nums">{formatDuration(duration)}</dd>
					</div>
				</dl>
			</div>

			<ExecutionTrace
				execution={execution.data}
				document={version.data?.document}
				definitions={nodeTypes.data}
				graphPending={version.isPending}
				graphError={version.isError ? version.error : nodeTypes.isError ? nodeTypes.error : null}
				onRetryGraph={() => { void version.refetch(); void nodeTypes.refetch(); }}
				running={!isTerminalStatus(status)}
				canvasClass="h-[28rem] lg:h-[calc(100dvh-11rem)] lg:min-h-[22rem]"
			/>
		{/if}
	</section>
</div>

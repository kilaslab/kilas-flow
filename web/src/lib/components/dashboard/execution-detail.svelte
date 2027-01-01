<script lang="ts">
	import { untrack } from 'svelte';

	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import Copy from '@lucide/svelte/icons/copy';

	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import { localizeDefinitions } from '#lib/i18n/node-copy.js';
	import { message } from '#lib/api/http.js';
	import { cancelExecution, createGetExecution, createGetExecutionDocument } from '#lib/api/generated/executions/executions.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import { createListNodeTypes } from '#lib/api/generated/nodes/nodes.js';
	import { ExecutionResourceActorKind, type Definition, type ExecutionDocumentResource, type ExecutionResource } from '#lib/api/generated/models/index.js';
	import ExecutionCustomData from '#lib/components/dashboard/execution-custom-data.svelte';
	import ExecutionDeleteDialog from '#lib/components/dashboard/execution-delete-dialog.svelte';
	import ExecutionDetailSkeleton from '#lib/components/dashboard/execution-detail-skeleton.svelte';
	import { Button, buttonVariants } from '#lib/components/ui/button/index.js';
	import * as Dropdown from '#lib/components/ui/dropdown-menu/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import ExecutionTrace from '#lib/components/workflow-editor/execution-trace.svelte';
	import { deleteRun, retryRun } from '#lib/dashboard/execution-actions.js';
	import { isFinishedStatus } from '#lib/dashboard/execution-list.js';
	import { exactly } from '#lib/dashboard/when.js';
	import { hasStatus } from '#lib/workflow-editor/save-feedback.js';
	import { SHOWN_RUN } from '#lib/workflow-editor/shown-run.js';
	import { actorName } from '#lib/workflow-editor/version-history.js';
	import * as m from '#lib/paraglide/messages.js';
	import { executionEvents, isTerminalStatus, latestExecutionStatus, startOverKey, startsOver, waitsForMemory } from '#lib/workflow-editor/event-stream.svelte.js';
	import { executionDurationMs, formatDuration, formatTimestamp, triggerLabel, waitingNotice } from '#lib/workflow-editor/execution.js';

	/**
	 * One run: its header (status, timings, Stop, Retry, Delete, Debug in
	 * editor) over the read-only trace. The execution page shows it alone; a
	 * workflow's Executions view shows it beside that workflow's run list, the
	 * way n8n previews the run picked in its list. `pane` drops what the list
	 * beside it already says (the workflow it belongs to) and links the full
	 * page instead.
	 */
	let {
		executionId,
		variant = 'page',
		onRetried,
		onDeleted,
		onNamed
	}: {
		executionId: string;
		variant?: 'page' | 'pane';
		/** The queued retry, which is the next thing to watch. */
		onRetried: (id: string) => void;
		onDeleted: () => void;
		/** The name of the workflow that ran, once it is known. */
		onNamed?: (name: string) => void;
	} = $props();
	const pane = $derived(variant === 'pane');

	const execution = createGetExecution<ExecutionResource>(() => executionId, () => SHOWN_RUN, () => ({
		query: {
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
	// Replay the document this execution ran, not the workflow's current
	// draft: the graph may have changed many times since the run. The server
	// answers with the revision the execution pinned, or, for a run of an
	// unsaved draft, with that draft, which no revision holds.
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

	// The run is known by the workflow it ran, under the name it had then.
	const workflowName = $derived(version.data?.document.name);
	const title = $derived(pane ? m.executions_execution() : (workflowName ?? m.executions_execution()));
	$effect(() => {
		if (workflowName) onNamed?.(workflowName);
	});

	let stopping = $state(false);
	let stopError = $state<string | null>(null);

	async function stop() {
		if (stopping || !execution.data) return;
		stopping = true;
		stopError = null;
		try {
			const response = await cancelExecution(execution.data.id);
			if (response.status !== 202 && response.status !== 200) throw new Error(m.executions_unexpected_cancel());
			await execution.refetch();
		} catch (error) {
			stopError = message(error);
		} finally {
			stopping = false;
		}
	}

	// Retry and delete act on a finished run only; the list offers the same two
	// under the same rule (isFinishedStatus).
	let retrying = $state(false);
	let actionError = $state<string | null>(null);
	let deleteOpen = $state(false);
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);

	async function retry(useCurrentRevision: boolean) {
		if (retrying || !execution.data) return;
		retrying = true;
		actionError = null;
		try {
			const queued = await retryRun(execution.data.id, useCurrentRevision);
			// The retry is a run of its own: watching it is the next thing to do.
			onRetried(queued.id);
		} catch (error) {
			actionError = m.executions_retry_failed({ message: message(error) });
		} finally {
			retrying = false;
		}
	}

	async function confirmDelete() {
		if (deleting || !execution.data) return;
		deleting = true;
		deleteError = null;
		try {
			await deleteRun(execution.data.id);
			deleteOpen = false;
			onDeleted();
		} catch (error) {
			deleteError = message(error);
		} finally {
			deleting = false;
		}
	}

	// The live feed advances what the fetched trace already showed. It never
	// replaces it: a refresh and a live update converge on the same picture.
	// Nothing is streamed before the trace arrives, and nothing at all for a
	// trace that is already terminal — opening on mount put a request on the
	// wire for every finished execution, whose stream was closed a moment later.
	const live = executionEvents(
		() => executionId,
		() => Boolean(execution.data) && !isTerminalStatus(execution.data?.status)
	);

	const liveStatus = $derived(latestExecutionStatus(live.events));
	const status = $derived(liveStatus ?? execution.data?.status ?? 'queued');
	const startedOver = $derived(live.events.findLast(startsOver));
	const forMemory = $derived(startedOver && waitsForMemory(startedOver) && status === 'queued');
	// The trace that was fetched still has what the run did before that.
	const startedOverAt = $derived(startedOver && startOverKey(startedOver));
	$effect(() => {
		if (startedOverAt !== undefined) untrack(() => void execution.refetch());
	});
	// Who queued a manual run or a retry, or which workflow started this one in
	// the background; other trigger-started runs name nobody.
	const runActor = $derived(actorName(execution.data?.actorKind, execution.data?.actorLabel));
	const startedByRun = $derived(execution.data?.actorKind === ExecutionResourceActorKind.workflow ? execution.data.actorId : undefined);
	const stoppable = $derived(status === 'running' || status === 'queued' || status === 'waiting' || status === 'cancelling');
	// Only an approval wait gets the approval page; a timer says when it resumes.
	const waiting = $derived(waitingNotice(execution.data ?? {}));
	const duration = $derived(execution.data ? executionDurationMs(execution.data) : null);

	/**
	 * Re-reads the durable trace once, the moment the live feed reports the run
	 * ended.
	 *
	 * Once, because the effect used to read the whole query object while it
	 * refetched, so every notify re-triggered it: a finished execution page sat
	 * in a 200/abort loop at ~900 requests a second, and the constant
	 * re-rendering is what kept a node click from ever opening the inspector.
	 * `untrack` keeps the call out of the dependency set, and the flag makes
	 * the false→true edge the only thing that fires it.
	 */
	let refetchedAfterFinish = false;
	$effect(() => {
		if (!live.finished) {
			refetchedAfterFinish = false;
			return;
		}
		if (refetchedAfterFinish) return;
		refetchedAfterFinish = true;
		untrack(() => void execution.refetch());
	});
</script>

<div class="flex min-w-0 flex-col gap-3 {pane ? '' : 'min-h-0 flex-1'}" data-testid="execution-detail">
	{#if execution.isPending}
		<ExecutionDetailSkeleton {pane} />
	{:else if execution.isError && !execution.data}
		<div class="max-w-xl rounded-lg border border-destructive/25 bg-destructive/5 p-3">
			<!-- A run that is not there will not come back on a retry, so a 404
			     says so and offers the way back instead. -->
			{#if hasStatus(execution.error, 404)}
				<h1 class="font-medium">{m.executions_not_found()}</h1>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.executions_not_found_body()}</p>
				{#if !pane}
					<Button class="mt-4" href="/executions">
						<ArrowLeft aria-hidden="true" class="size-3.5" />
						{m.executions_back_to_executions()}
					</Button>
				{/if}
			{:else}
				<h1 class="font-medium">{m.common_load_failed({ label: m.executions_execution() })}</h1>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{message(execution.error)}</p>
				<Button class="mt-4" variant="outline" onclick={() => void execution.refetch()}>{m.common_try_again()}</Button>
			{/if}
		</div>
	{:else if execution.data}
		<!-- A refetch that fails once the trace is already on screen is a
		     refresh failure, not a page failure: replacing the inspector with an
		     error card throws away the only view of the run the user has. -->
		{#if execution.isError}
			<div role="alert" class="flex flex-wrap items-center gap-2 rounded-lg border border-destructive/25 bg-destructive/5 p-3">
				<p class="min-w-0 flex-1 text-xs leading-5 text-destructive">{m.executions_stale_refresh({ message: message(execution.error) })}</p>
				<Button variant="outline" onclick={() => void execution.refetch()}>{m.executions_refresh()}</Button>
			</div>
		{/if}
		<!-- Three lines at most, so the graph starts high on the page: what ran and
		     what can be done with it, then how it went. -->
		<div class="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
			<div class="min-w-0 flex-1 basis-80">
				<svelte:element this={pane ? 'h2' : 'h1'} class="truncate text-base leading-7 font-semibold tracking-tight" title={title}>{title}</svelte:element>
				<div class="mt-1 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
					<span class="inline-flex items-center gap-2">
						<StatusBadge {status} />
						{#if live.connected && !live.finished}
							<span class="inline-flex items-center gap-2" aria-live="polite">
								<span aria-hidden="true" class="size-1.5 animate-pulse rounded-full bg-info motion-reduce:animate-none"></span>
								{m.executions_live()}
							</span>
						{/if}
					</span>
					<dl class="flex flex-wrap gap-x-4 gap-y-1">
						<div class="flex gap-1">
							<dt>{m.executions_started()}</dt>
							<dd class="text-foreground tabular-nums" title={exactly(execution.data.startedAt)}>{formatTimestamp(execution.data.startedAt)}</dd>
						</div>
						<div class="flex gap-1">
							<dt>{m.executions_duration()}</dt>
							<dd class="text-foreground tabular-nums">{formatDuration(duration)}</dd>
						</div>
						<div class="flex gap-1">
							<dt>{m.executions_trigger()}</dt>
							<dd class="text-foreground">{triggerLabel(execution.data.trigger)}{#if runActor}{' · '}{#if startedByRun}<a class="rounded text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2" href={`/executions/${startedByRun}`} data-testid="started-by-run">{runActor}</a>{:else}{runActor}{/if}{/if}</dd>
						</div>
					</dl>
					{#if execution.data.environment === 'staging'}<StatusBadge status="staged" label={m.staging_title()} />{/if}
					{#if execution.data.draft}<span>{m.executions_draft_run()}</span>{/if}
					{#if execution.data.retryOf}
						<span data-testid="retry-of">
							{m.executions_retry_of()}
							<a class="rounded text-(--kf-accent-text) underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2" href={`/executions/${execution.data.retryOf}`} title={execution.data.retryOf}>{m.executions_original_run()}</a>
						</span>
					{/if}
					{#if pane}
						<!-- Beside the workflow's own run list, the workflow goes without
						     saying; the run's own page is the one place left to go. -->
						<a class="rounded text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2" href={`/executions/${execution.data.id}`} data-testid="open-execution-page">{m.executions_open_full_page()}</a>
					{:else}
						<a class="rounded text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2" href={`/app/workflows/${execution.data.workflowId}`}>{m.executions_open_workflow()}</a>
					{/if}
					<button type="button" title={m.executions_copy_id()} class="inline-flex min-h-6 max-w-44 items-center gap-1 rounded font-mono text-2xs hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2" onclick={() => void copyToClipboard(executionId)}>
						<span class="truncate">{execution.data.id}</span>
						<Copy aria-hidden="true" class="size-3.5 shrink-0" />
					</button>
				</div>
				<!-- The labels of the run, each pair a link
				     to the other runs tagged with it. -->
				{#if execution.data.customData && Object.keys(execution.data.customData).length > 0}
					<div class="mt-2"><ExecutionCustomData data={execution.data.customData} linked /></div>
				{/if}
				{#if stopError}<p role="alert" class="mt-1 text-xs text-destructive">{m.executions_stop_failed({ message: stopError })}</p>{/if}
				{#if actionError}<p role="alert" class="mt-1 text-xs text-destructive">{actionError}</p>{/if}
			</div>
			<div class="flex flex-wrap items-center gap-2">
				{#if stoppable}
					<Button variant="outline" onclick={() => void stop()} disabled={stopping}>
						{stopping ? m.executions_stopping() : m.executions_stop()}
					</Button>
				{:else if isFinishedStatus(status)}
					<!-- The run's node outputs become pinned data on the canvas
					     (FEAT-ry8scj); nothing is saved until the user saves. -->
					<Button variant="outline" href={`/app/workflows/${execution.data.workflowId}?debug=${encodeURIComponent(execution.data.id)}`} data-testid="debug-in-editor">{m.executions_debug_in_editor()}</Button>
					<Dropdown.Root>
						<Dropdown.Trigger class={buttonVariants({ variant: 'outline' })} disabled={retrying} data-testid="retry-execution">
							{retrying ? m.executions_retrying() : m.executions_retry()}
							<ChevronDown aria-hidden="true" class="size-3.5" />
						</Dropdown.Trigger>
						<Dropdown.Content align="end" class="w-auto min-w-56">
							<Dropdown.Item onclick={() => void retry(false)}>{m.executions_retry_original()}</Dropdown.Item>
							<Dropdown.Item onclick={() => void retry(true)}>{m.executions_retry_current()}</Dropdown.Item>
						</Dropdown.Content>
					</Dropdown.Root>
					<Button variant="ghost" class="hover:text-destructive" onclick={() => { deleteError = null; deleteOpen = true; }} data-testid="delete-execution">{m.executions_delete()}</Button>
				{/if}
			</div>
		</div>

		{#if forMemory}
			<p class="rounded-xl border border-border bg-muted/40 p-4 text-sm" role="status" data-testid="waiting-memory">{m.executions_waiting_memory()}</p>
		{/if}
		{#if status === 'waiting'}
			{#if waiting.kind === 'question'}
				<div class="rounded-xl border border-info/30 bg-(--kf-info-subtle) p-4" data-testid="waiting-question">
					<h2 class="text-sm font-medium">{m.executions_waiting_question()}</h2>
					<p class="mt-2 max-h-60 overflow-y-auto whitespace-pre-wrap break-words text-sm">{waiting.question}</p>
					<p class="mt-2 text-xs leading-5 text-muted-foreground">{m.executions_waiting_question_body()}</p>
					<div class="mt-3 flex flex-wrap gap-2">
						{#if waiting.url}
							<Button href={waiting.url} target="_blank" rel="noopener">{m.executions_open_review_page()}</Button>
						{/if}
						{#if stoppable}
							<Button variant="outline" onclick={() => void stop()} disabled={stopping}>
								{stopping ? m.executions_stopping() : m.executions_stop_waiting()}
							</Button>
						{/if}
					</div>
				</div>
			{:else if waiting.kind === 'approval'}
				<div class="rounded-xl border border-info/30 bg-(--kf-info-subtle) p-4">
					<h2 class="text-sm font-medium">{m.executions_waiting_approval()}</h2>
					<p class="mt-1 text-xs leading-5 text-muted-foreground">
						{m.executions_waiting_approval_body()}
						{#if waiting.resumeAt}{m.executions_waiting_until({ time: formatTimestamp(waiting.resumeAt) })}.{/if}
					</p>
					<div class="mt-3 flex flex-wrap gap-2">
						<Button variant="outline" href={waiting.approvalUrl}>{m.executions_open_approval_page()}</Button>
						{#if stoppable}
							<Button variant="outline" onclick={() => void stop()} disabled={stopping}>
								{stopping ? m.executions_stopping() : m.executions_stop_waiting()}
							</Button>
						{/if}
					</div>
				</div>
			{:else if waiting.kind === 'form' || waiting.kind === 'chat'}
				<div class="rounded-xl border border-info/30 bg-(--kf-info-subtle) p-4" data-testid={`waiting-${waiting.kind}`}>
					<h2 class="text-sm font-medium">{waiting.kind === 'form' ? m.executions_waiting_form() : m.executions_waiting_chat()}</h2>
					{#if waiting.kind === 'chat' && waiting.question}
						<p class="mt-2 max-h-60 overflow-y-auto whitespace-pre-wrap break-words text-sm">{waiting.question}</p>
					{/if}
					<p class="mt-1 text-xs leading-5 text-muted-foreground">
						{waiting.kind === 'form' ? m.executions_waiting_form_body() : m.executions_waiting_chat_body()}
						{#if waiting.resumeAt}{m.executions_waiting_until({ time: formatTimestamp(waiting.resumeAt) })}.{/if}
					</p>
					<div class="mt-3 flex flex-wrap gap-2">
						{#if waiting.kind === 'form'}
							<Button href={waiting.url} target="_blank" rel="noopener">{m.executions_open_form()}</Button>
						{/if}
						{#if stoppable}
							<Button variant="outline" onclick={() => void stop()} disabled={stopping}>
								{stopping ? m.executions_stopping() : m.executions_stop_waiting()}
							</Button>
						{/if}
					</div>
				</div>
			{:else}
				<div class="rounded-xl border border-border bg-muted/40 p-4">
					<h2 class="text-sm font-medium">
						{waiting.kind === 'timer' ? m.executions_waiting_until({ time: formatTimestamp(waiting.resumeAt) }) : m.executions_waiting_resumes()}
					</h2>
					<p class="mt-1 text-xs leading-5 text-muted-foreground">
						{waiting.kind === 'timer' ? m.executions_waiting_until_body() : m.executions_waiting_resumes_body()}
						{#if stoppable}{m.executions_waiting_cancel_note()}{/if}
					</p>
					{#if waiting.kind === 'call' && waiting.url}
						<code class="mt-2 block rounded-lg border border-border bg-background px-2 py-1 font-mono text-xs leading-5 break-all select-all" data-testid="waiting-url">{#if waiting.method && waiting.method !== 'ANY'}<span class="mr-2 text-muted-foreground select-none">{waiting.method}</span>{/if}{waiting.url}</code>
					{/if}
					{#if stoppable}
						<Button class="mt-3" variant="outline" onclick={() => void stop()} disabled={stopping}>
							{stopping ? m.executions_stopping() : m.executions_stop_waiting()}
						</Button>
					{/if}
				</div>
			{/if}
		{/if}

		<!-- On its own page the trace fills the window: its last child is the canvas
		     and node rail, which take the height that is left. Beside a run list
		     it keeps its own height. -->
		<div class={pane ? 'contents' : 'flex min-h-0 flex-1 flex-col gap-3 lg:[&>:last-child]:min-h-80 lg:[&>:last-child]:flex-1 lg:[&>:last-child]:grid-rows-[minmax(0,1fr)]'}>
			<ExecutionTrace
				execution={execution.data}
				document={version.data?.document}
				definitions={nodeTypes.data}
				graphPending={version.isPending}
				graphError={version.isError ? version.error : nodeTypes.isError ? nodeTypes.error : null}
				onRetryGraph={() => { void version.refetch(); void nodeTypes.refetch(); }}
				events={live.events}
				running={!isTerminalStatus(status)}
				canvasClass={pane ? undefined : 'lg:h-full lg:min-h-0'}
			/>
		</div>
		<ExecutionDeleteDialog bind:open={deleteOpen} count={1} busy={deleting} error={deleteError} onConfirm={() => void confirmDelete()} />
	{/if}
</div>

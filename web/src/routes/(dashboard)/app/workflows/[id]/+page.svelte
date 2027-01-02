<script lang="ts">
	import { onDestroy, onMount, tick, untrack, type Snippet } from 'svelte';

	import { useQueryClient } from '@tanstack/svelte-query';

	import { beforeNavigate, goto, replaceState } from '$app/navigation';
	import { toast } from 'svelte-sonner';
	import { page } from '$app/state';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';

	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import { localizeDefinitions } from '#lib/i18n/node-copy.js';
	import { holdPage, message } from '#lib/api/http.js';
	import { authMode } from '#lib/dashboard/auth-mode.js';
	import { listCredentials } from '#lib/api/generated/credentials/credentials.js';
	import { createGetExpressionGrammar, createListNodeTypes } from '#lib/api/generated/nodes/nodes.js';
	import { cancelExecution, getExecution, replyToExecutionChat } from '#lib/api/generated/executions/executions.js';
	import { workflowDiagnostics } from '#lib/api/generated/interop/interop.js';
	import { activateWorkflow, deactivateWorkflow, runWorkflow, runWorkflowDraft } from '#lib/api/generated/workflow-lifecycle/workflow-lifecycle.js';
	import { followRun } from '#lib/workflow-editor/follow-run.js';
	import { SHOWN_RUN } from '#lib/workflow-editor/shown-run.js';
	import { createGetWorkflow, getWorkflow, updateWorkflow } from '#lib/api/generated/workflows/workflows.js';
	import type { ActivationResource, CredentialResource, Definition, ExecutionResource, ExpressionGrammar, WorkflowDiagnosticsResource, WorkflowDocumentInput, WorkflowResource } from '#lib/api/generated/models/index.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage } from '#lib/dashboard/cursor-page.js';
	import { activationFailure, activationNotices, dismissNotice, hasUnpublishedChanges, type ActivationNoticeView } from '#lib/workflow-editor/activation.js';
	import { cacheWorkflow } from '#lib/workflow-editor/workflow-cache.js';
	import { setExpressionGrammar } from '#lib/workflow-editor/expression-grammar.js';
	import { diagnosticSummaryLabel, summarizeDiagnostics, setImportDiagnostics } from '#lib/workflow-editor/import-diagnostics.js';
	import type WorkflowEditorComponent from '#lib/components/workflow-editor/workflow-editor.svelte';
	import type { RunSelection, WorkflowHistoryHost } from '#lib/components/workflow-editor/workflow-editor.svelte';
	import EditorSkeleton from '#lib/components/workflow-editor/editor-skeleton.svelte';
	import ExportDialog from './export-dialog.svelte';
	import ImportReportDrawer from '../import-report-drawer.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { hasStatus } from '#lib/workflow-editor/save-feedback.js';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import { runFailureLine } from '#lib/workflow-editor/execution.js';
	import { createRunStop } from '#lib/workflow-editor/run-stop.js';
	import { runRequest } from '#lib/workflow-editor/run-trigger.js';
	import { validationIssuesFromApiError, withNodeNames, type CanvasValidationIssue } from '#lib/workflow-editor/validation.js';
	import * as m from '#lib/paraglide/messages.js';

	const queryClient = useQueryClient();

	// The editor is most of the app's code. Fetched from here rather than with
	// the page, "Create workflow" lands on the editor's outline at once on a
	// slow line, and the workflow and the node list are asked for meanwhile.
	let WorkflowEditor = $state.raw<typeof WorkflowEditorComponent | null>(null);
	let editorFailed = $state(false);
	/** Whose test chat this tab keeps: the editor reads it once, so it is known first. */
	let chatOwner = $state<string | null>(null);
	async function loadEditor() {
		editorFailed = false;
		try {
			const [editorModule, caller] = await Promise.all([import('#lib/components/workflow-editor/workflow-editor.svelte'), authMode.callerId()]);
			chatOwner = caller;
			WorkflowEditor = editorModule.default;
		} catch {
			editorFailed = true;
		}
	}
	onMount(loadEditor);

	const workflow = createGetWorkflow<WorkflowResource>(() => page.params.id ?? '', () => ({
		query: {
			select: (response) => {
				if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow());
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
					if (response.status !== 200) throw new Error(m.workflows_unexpected_node_catalogue());
					return localizeDefinitions(response.data ?? [], locale);
				}
			}
		};
	});

	// The expression grammar is served rather than duplicated in the editor, so
	// a root added in Go needs no client change. A failure here is not fatal:
	// the hint simply stops validating roots rather than validating against a
	// stale local list, which is what it used to do.
	const grammar = createGetExpressionGrammar<ExpressionGrammar | undefined>(() => ({
		query: {
			staleTime: Infinity,
			select: (response) => (response.status === 200 ? response.data : undefined)
		}
	}));
	$effect(() => setExpressionGrammar(grammar.data));

	// Credential storage is optional, so a failure here must not block the
	// editor: the picker simply offers nothing to select. The listing is paged
	// by the server, so it is read to the end — a credential past the first
	// page is still one this workflow may select.
	let credentials = $state<CredentialResource[]>([]);
	// False until the listing has settled, so an empty list is not read as "no credentials".
	let credentialsLoaded = $state(false);
	onMount(async () => {
		try {
			credentials = await drainPages(async (cursor) => {
				const response = await listCredentials({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
				if (response.status !== 200) throw new Error(m.workflows_unexpected_credential_list());
				return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
			});
		} catch {
			credentials = [];
		} finally {
			credentialsLoaded = true;
		}
	});

	let currentWorkflow = $state<WorkflowResource | null>(null);
	let saving = $state(false);
	let running = $state(false);
	let saveError = $state<string | null>(null);
	let saveIssues = $state<CanvasValidationIssue[]>([]);
	let saveConflict = $state(false);
	let runError = $state<string | null>(null);
	let runIssues = $state<CanvasValidationIssue[]>([]);
	let activationIssues = $state<CanvasValidationIssue[]>([]);
	let runMessage = $state<string | null>(null);
	let lastExecutionId = $state<string | null>(null);
	let activating = $state(false);
	let notices = $state<ActivationNoticeView[]>([]);
	let activationError = $state<string | null>(null);
	/** Whether the canvas holds edits the server has not seen. */
	let editorDirty = $state(false);
	/**
	 * A newer revision the server reported while the canvas was dirty.
	 *
	 * It is held rather than adopted: taking the document a save did not come
	 * from would make the next save silently revert the other writer. Until the
	 * user picks, the canvas keeps the revision it was loaded from.
	 */
	let newerRevision = $state<WorkflowResource | null>(null);
	/**
	 * What the canvas was built from, as `id:revision`.
	 *
	 * It is the editor's remount key, and it moves on load and on restore —
	 * never on a save. A save that remounted the editor dropped the selection,
	 * the open inspector and the viewport on every save, which is what this
	 * page used to do by keying on `latestVersion.id` and then assigning the
	 * saved workflow to it.
	 */
	let canvasFrom = $state<string | null>(null);

	/**
	 * The revision the canvas is showing, which is the revision its import
	 * report belongs to.
	 *
	 * Deliberately the revision the canvas was built from rather than the newest
	 * one: a save appends a revision nobody imported, and a canvas still drawing
	 * the imported nodes must not lose the badges that say how each of them was
	 * translated. A restore or a reload moves `canvasFrom`, and the report
	 * follows it.
	 */
	const reportSource = $derived.by(() => {
		const [workflowID, versionID] = (canvasFrom ?? '').split(':');
		return workflowID && versionID ? { workflowID, versionID } : null;
	});

	/**
	 * What the import could not carry for that revision, read from the server.
	 *
	 * Not remembered from the import response: that response died with the
	 * dialog, and this is the copy that survives a reload, a different tab and a
	 * different person opening the workflow (BUG-f9frth).
	 *
	 * Read as a plain request rather than through a query-cache entry: the
	 * answer describes exactly one revision, and a stale one rendered against
	 * the revision the canvas moved on to would name nodes that are no longer
	 * there. The token drops an answer that arrived after the canvas moved.
	 */
	let importReport = $state<WorkflowDiagnosticsResource | null>(null);
	let reportToken = 0;
	$effect(() => {
		const source = reportSource;
		const token = ++reportToken;
		if (!source) {
			importReport = null;
			return;
		}
		void workflowDiagnostics(source.workflowID, { versionId: source.versionID })
			.then((response) => {
				if (token === reportToken) importReport = response.status === 200 ? response.data : null;
			})
			.catch(() => {
				// The report explains a revision; it is not a precondition for
				// editing one. A read that fails leaves the canvas exactly as it
				// was, with no badges and no report to open.
				if (token === reportToken) importReport = null;
			});
	});

	const importIssues = $derived(importReport?.issues ?? []);
	const importCounts = $derived(summarizeDiagnostics(importIssues));
	let reportOpen = $state(false);

	// What a node on the canvas can learn about the report. Nodes are rendered
	// by Svelte Flow, so context is the only path to a tile — see
	// `#lib/workflow-editor/import-diagnostics.js`.
	setImportDiagnostics(() => ({
		issues: importIssues,
		openReport: () => (reportOpen = true)
	}));

	let pollingRun = 0;

	/**
	 * What the canvas currently shows, kept deliberately outside `$state`.
	 *
	 * An effect that reads the state it writes re-runs on its own output, and
	 * this one both compares against the revision it adopted and assigns it.
	 * Plain variables are the honest type for it: nothing renders from them.
	 */
	let canvasRevision: string | null = null;
	let canvasWorkflowID: string | null = null;

	$effect(() => {
		const incoming = workflow.data;
		if (!incoming) return;
		const revision = `${incoming.id}:${incoming.latestVersion.id}`;
		if (revision === canvasRevision) return;

		// A dirty canvas keeps the revision it was loaded from. Adopting the
		// server's newer one would make the next save revert whoever wrote it,
		// so it is offered instead — Reload theirs / Keep mine.
		if (canvasWorkflowID === incoming.id && editorDirty) {
			newerRevision = incoming;
			return;
		}

		if (canvasWorkflowID !== incoming.id) {
			// A different workflow on the same route: the canvas has nothing in
			// common with it, so it is rebuilt from scratch.
			editorDirty = false;
			newerRevision = null;
		}
		canvasRevision = revision;
		canvasWorkflowID = incoming.id;
		currentWorkflow = incoming;
		canvasFrom = revision;
	});

	onDestroy(() => {
		pollingRun += 1;
	});

	/**
	 * The draft lives only in this tab, so leaving has to be a decision.
	 *
	 * `beforeunload` is the only thing that can interrupt a reload or a tab
	 * close, and it is deliberately not used for in-app navigation: the browser's
	 * prompt is not a UI this page can put a "save" button in.
	 */
	beforeNavigate((navigation) => {
		if (!editorDirty || leaving) return;
		// A full-page teardown — a reload, a tab close, an external link — is
		// the browser's prompt to own; see below.
		if (navigation.willUnload || !navigation.to) return;
		navigation.cancel();
		leaveTarget = navigation.to.url;
	});

	/**
	 * Where an in-app navigation was headed when unsaved edits stopped it.
	 *
	 * It opens the Save / Leave without saving / Cancel dialog, n8n's answer to
	 * the same question, in place of a native confirm that could only discard.
	 */
	let leaveTarget = $state<URL | null>(null);
	let leaveSaving = $state(false);
	/** Lets the navigation this page starts itself past the guard. Not state: nothing renders from it. */
	let leaving = false;
	/**
	 * Autosave waits while the leave dialog asks, and while the page leaves:
	 * "Leave without saving" must not find its edits saved behind its back.
	 */
	let leaveStarted = $state(false);
	const autosaveOn = $derived(leaveTarget === null && !leaveStarted);
	let editor = $state<ReturnType<typeof WorkflowEditorComponent>>();

	/**
	 * "Debug in editor" (FEAT-ry8scj): `?debug=<execution id>` loads that run's
	 * node outputs onto the canvas as pinned data, once. The parameter is taken
	 * off the address first, so a reload does not pin the run a second time
	 * over edits made since.
	 */
	let debugTaken = false;
	$effect(() => {
		const id = page.url.searchParams.get('debug');
		const target = editor;
		const current = currentWorkflow;
		if (!id || !target || !current || debugTaken) return;
		debugTaken = true;
		untrack(() => void loadDebug(id, target, current.id));
	});

	async function loadDebug(id: string, target: NonNullable<typeof editor>, workflowID: string) {
		const url = new URL(page.url.href);
		url.searchParams.delete('debug');
		replaceState(url, page.state);
		try {
			const response = await getExecution(id, SHOWN_RUN);
			if (response.status !== 200) throw new Error(m.workflows_unexpected_execution());
			if (response.data.workflowId !== workflowID) throw new Error(m.workflows_debug_other_workflow());
			if (!target.debugExecution(response.data)) throw new Error(m.workflows_debug_locked());
		} catch (error) {
			toast.error(m.workflows_debug_failed({ message: message(error) }));
		}
	}

	async function leave() {
		const target = leaveTarget;
		if (!target) return;
		leaveStarted = true;
		leaveTarget = null;
		leaving = true;
		try {
			await goto(`${target.pathname}${target.search}${target.hash}`);
		} finally {
			leaving = false;
			leaveStarted = false;
		}
	}

	async function saveAndLeave() {
		leaveSaving = true;
		try {
			await editor?.saveDraft();
			await tick();
		} finally {
			leaveSaving = false;
		}
		// A save that did not take leaves the user on the canvas, where the
		// conflict or save-failed banner says why; leaving would lose the edits.
		if (editorDirty) {
			leaveTarget = null;
			return;
		}
		await leave();
	}

	$effect(() => {
		if (!editorDirty) return;
		const onBeforeUnload = (event: BeforeUnloadEvent) => {
			event.preventDefault();
			// Safari only honours the deprecated assignment.
			event.returnValue = '';
		};
		window.addEventListener('beforeunload', onBeforeUnload);
		const letGo = holdPage();
		return () => {
			window.removeEventListener('beforeunload', onBeforeUnload);
			letGo();
		};
	});

	/**
	 * Rebuilds the canvas from whatever the server holds now.
	 *
	 * Only the two conflict answers call this: the user has either asked for
	 * the other writer's revision or has just been told theirs lost.
	 */
	function noteCanvasRevision(workflow: WorkflowResource) {
		canvasRevision = `${workflow.id}:${workflow.latestVersion.id}`;
		canvasWorkflowID = workflow.id;
	}

	function adoptFromServer(workflow: WorkflowResource) {
		noteCanvasRevision(workflow);
		currentWorkflow = workflow;
		canvasFrom = `${workflow.id}:${workflow.latestVersion.id}`;
		newerRevision = null;
		saveConflict = false;
		saveError = null;
		saveIssues = [];
		editorDirty = false;
		cacheWorkflow(queryClient, workflow);
	}

	async function reloadTheirs() {
		if (!currentWorkflow) return;
		saving = true;
		try {
			const response = await getWorkflow(currentWorkflow.id);
			if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow());
			adoptFromServer(response.data);
		} catch (error) {
			saveError = message(error);
		} finally {
			saving = false;
		}
	}

	/** Sends the draft without a base revision, which is what overwriting means. */
	async function overwriteTheirs(draft: WorkflowDocumentInput) {
		await save(draft, { force: true });
	}

	async function save(document: WorkflowDocumentInput, options: { force?: boolean } = {}) {
		if (!currentWorkflow) return;
		saving = true;
		saveError = null;
		saveIssues = [];
		saveConflict = false;
		runIssues = [];
		activationIssues = [];
		// Like the issues, about the revision this save replaces.
		activationError = null;
		try {
			const response = await updateWorkflow(currentWorkflow.id, {
				...document,
				// A forced overwrite names no base revision, which is the only
				// way to say "I know, write mine anyway" to the API.
				...(options.force ? {} : { baseVersionId: currentWorkflow.latestVersion.id })
			});
			if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow_save());
			// Adopted in place: the canvas keeps its viewport, its selection and
			// the open inspector, and the returned document becomes the new
			// baseline the editor compares its draft against. Recording the
			// revision is what stops the adoption effect below from treating the
			// save's own answer as a revision to rebuild from.
			noteCanvasRevision(response.data);
			currentWorkflow = response.data;
			// What was saved is the newest: there is nothing left to reload.
			newerRevision = null;
			cacheWorkflow(queryClient, response.data);
		} catch (error) {
			saveError = message(error);
			saveIssues = withNodeNames(validationIssuesFromApiError(error), currentWorkflow.latestVersion.document.nodes);
			saveConflict = isConflictError(error);
		} finally {
			saving = false;
		}
	}
	function isConflictError(error: unknown): boolean {
		return (
			typeof error === 'object' &&
			error !== null &&
			'status' in error &&
			(error as { status?: unknown }).status === 409
		);
	}

	async function activate() {
		if (!currentWorkflow) return;
		activating = true;
		activationError = null;
		activationIssues = [];
		// A fresh activation answer replaces the last one whole. A notice the
		// user dismissed last time is not a thing they have already done — the
		// server has just said it is still outstanding.
		notices = [];
		try {
			const response = await activateWorkflow(currentWorkflow.id);
			if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow_activate());
			noteCanvasRevision(response.data);
			currentWorkflow = response.data;
			cacheWorkflow(queryClient, response.data);
			notices = activationNotices(response.data.notices, response.data.latestVersion.document.nodes);
		} catch (error) {
			activationError = activationFailure(error, currentWorkflow.latestVersion.document.nodes);
			// The 422 names each node that blocked activation. Throwing that away
			// left the user with a bare "workflow validation failed" and no way to
			// find the node at fault.
			activationIssues = withNodeNames(validationIssuesFromApiError(error), currentWorkflow.latestVersion.document.nodes);
			// Only the server knows whether the rollback landed — a 502 rolls the
			// workflow back, a 500 may have left it active with a trigger that
			// registered nothing. Guessing either way reproduces the exact
			// mismatch the notices exist to prevent, so ask.
			await adoptActivation();
		} finally {
			activating = false;
		}
	}

	/**
	 * Reads back whether the workflow is active after an activation or a
	 * deactivation failed. The revision is the same, so the effect that adopts
	 * a newer one has nothing to do, and the switch kept saying "Active" about
	 * a workflow the server had just switched off again.
	 */
	async function adoptActivation() {
		const { data } = await workflow.refetch();
		if (!data || !currentWorkflow || data.id !== currentWorkflow.id || data.latestVersion.id !== currentWorkflow.latestVersion.id) return;
		currentWorkflow = data;
	}

	async function deactivate() {
		if (!currentWorkflow) return;
		activating = true;
		activationError = null;
		try {
			const response = await deactivateWorkflow(currentWorkflow.id);
			if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow_deactivate());
			noteCanvasRevision(response.data);
			currentWorkflow = response.data;
			cacheWorkflow(queryClient, response.data);
			// Nothing is outstanding once the triggers are unregistered.
			notices = [];
		} catch (error) {
			activationError = activationFailure(error, currentWorkflow.latestVersion.document.nodes);
			await adoptActivation();
		} finally {
			activating = false;
		}
	}

	/**
	 * What the version panel needs, rebuilt whenever the workflow changes.
	 *
	 * The dashboard is the owner's own surface, so it can restore and publish
	 * without further ceremony — the embed shell is the one that has to check
	 * a scope first.
	 */
	const history = $derived<WorkflowHistoryHost | null>(
		currentWorkflow
			? {
					workflowID: currentWorkflow.id,
					latestVersionID: currentWorkflow.latestVersion.id,
					canRestore: true,
					canPublish: true,
					canUnpublish: true,
					onRestored: applyRestore,
					onPublished: applyPublish,
					onUnpublished: applyUnpublish,
					onPromoted: applyPublish
				}
			: null
	);

	/**
	 * Takes the workflow a restore returned.
	 *
	 * A restore is the one answer that rebuilds the canvas: the draft has to be
	 * replaced by the revision that was restored. Moving `canvasFrom` is what
	 * says so — the panel refuses to restore while the canvas is dirty, so
	 * there is nothing left to discard.
	 */
	function applyRestore(workflow: WorkflowResource) {
		adoptFromServer(workflow);
		activationError = null;
		notices = [];
		toast.success(m.versions_restored_toast());
		// The panel that asked closed and the canvas was built again.
		void tick().then(() => document.querySelector<HTMLElement>('[data-testid="workflow-canvas"]')?.focus());
	}

	/**
	 * Takes the workflow a publish returned, and what it still needs. The
	 * notices are about the revision that now runs, which may not be the one
	 * on the canvas.
	 *
	 * Publishing an older revision must not disturb the canvas. It cannot change
	 * `latestVersion`, so `canvasFrom` stays where it was and the editor keeps
	 * its state — including any unsaved edits.
	 */
	function applyPublish(workflow: ActivationResource) {
		applyUnpublish(workflow);
		notices = activationNotices(workflow.notices, workflow.activeVersion?.document.nodes);
	}

	/** Takes the workflow an unpublish returned: nothing runs, so nothing is outstanding. */
	function applyUnpublish(workflow: WorkflowResource) {
		noteCanvasRevision(workflow);
		currentWorkflow = workflow;
		cacheWorkflow(queryClient, workflow);
		activationError = null;
		notices = [];
	}

	/** Stops the run being followed. One that ended meanwhile (409) needs no stopping. */
	const runStop = createRunStop(async (executionID) => {
		try {
			const response = await cancelExecution(executionID);
			if (response.status !== 202) throw new Error(m.workflows_unexpected_execution());
		} catch (error) {
			if (!hasStatus(error, 409)) throw error;
		}
	});

	async function run(selection?: RunSelection): Promise<ExecutionResource | undefined> {
		if (!currentWorkflow) return;
		running = true;
		runError = null;
		runIssues = [];
		runMessage = null;
		// Keep prior lastExecutionId until the new run is queued so the link stays useful mid-flight.
		const token = ++pollingRun;
		runStop.begin();
		try {
			// Naming the trigger is what keeps Execute from firing every trigger of
			// a multi-trigger workflow: the editor sends one only when the user
			// picked it, and the server runs every trigger when none is named.
			// Chat sends the same endpoint with the message payload so Agent
			// expressions see `$json.chatInput`.
			// A dirty canvas arrives as `selection.document` and runs as a draft:
			// what is on screen, without a revision being created for it.
			const request = runRequest(selection);
			// The Chat panel's answer to a run waiting on a Respond to Chat node
			// resumes that run rather than starting one.
			const reply = selection?.chatReply;
			const queued = selection?.follow
				? ({ status: 202, data: { id: selection.follow } } as const)
				: reply
					? await replyToExecutionChat(reply.executionId, { sessionId: reply.sessionId, chatInput: reply.chatInput })
					: request.draft
						? await runWorkflowDraft(currentWorkflow.id, request.body)
						: await runWorkflow(currentWorkflow.id, request.body);
			if (queued.status !== 202) throw new Error(m.workflows_unexpected_workflow_run());
			selection?.onQueued?.(queued.data.id);
			lastExecutionId = queued.data.id;
			if (token === pollingRun) {
				runStop.named(queued.data.id);
			}
			runMessage = m.workflows_run_queued();
			// A run the chat resumes is followed from its pause on: what it sent
			// before was shown when it asked.
			const outcome = await followRun(queued.data.id, {
				onEvent: selection?.onEvent,
				onExecution: selection?.onExecution,
				onStatus: (said) => (runMessage = said),
				after: reply?.after,
				chat: selection?.chat,
				current: () => token === pollingRun
			});
			if (outcome.kind === 'finished' && outcome.execution.status === 'cancelled') {
				// Stopped, from here or elsewhere: nothing failed.
				runMessage = m.workflows_run_stopped();
				return outcome.execution;
			}
			if (outcome.kind === 'finished') {
				if (outcome.execution.status !== 'succeeded') runError = runFailureLine(outcome.execution);
				return outcome.execution;
			}
			if (outcome.kind === 'asked') return outcome.execution;
			if (outcome.kind === 'unanswerable') throw new Error(m.workflows_run_chat_wait_cancelled());
			if (token === pollingRun) {
				runError = m.workflows_run_watch_stopped();
				throw new Error(runError);
			}
		} catch (error) {
			runError = message(error);
			// A 422 from the run endpoint names the nodes that blocked it.
			runIssues = withNodeNames(validationIssuesFromApiError(error), currentWorkflow.latestVersion.document.nodes);
			throw error;
		} finally {
			if (token === pollingRun) {
				running = false;
				runStop.ended();
			}
		}
	}
</script>

<svelte:head>
	<title>{m.workflows_detail_page_title({ name: workflow.data?.name ?? m.workflows_noun_capitalised() })}</title>
</svelte:head>

{#snippet breadcrumb(title: Snippet)}
	<a href="/app/workflows" class="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring" title={m.workflows_all_workflows()} aria-label={m.workflows_all_workflows()}>
		<ArrowLeft aria-hidden="true" class="size-3.5" />
	</a>
	<!-- The title is the editor's: it edits the draft, so a rename is undoable
	     and saves with the rest of the document. -->
	{@render title()}
	{#if currentWorkflow}
		<span class="ml-auto flex shrink-0 items-center gap-2">
			{#if importReport?.source}
				<!-- The report is reachable for as long as the revision it describes
				     is on the canvas, and it is the only place the import's verdict
				     survives: blocking entries mean this workflow will not activate,
				     which the toolbar says before anything is opened. -->
				<Button
					variant={importCounts.blocking > 0 ? 'destructive' : 'outline'}
					
					title={diagnosticSummaryLabel(importIssues)}
					onclick={() => (reportOpen = true)}
				>
					<TriangleAlert aria-hidden="true" class="size-3.5" />
					<span class="max-sm:sr-only">{importIssues.length > 0 ? m.workflows_import_report_count({ count: importIssues.length }) : m.workflows_imported_from_n8n()}</span>
				</Button>
			{/if}
			<ExportDialog workflowID={currentWorkflow.id} workflowName={currentWorkflow.name} />
		</span>
	{/if}
{/snippet}

<section class="flex h-full min-h-0 flex-col">
	{#if !(workflow.isError || nodeTypes.isError || editorFailed) && (!WorkflowEditor || nodeTypes.isPending || (workflow.isPending && !currentWorkflow))}
		<!-- The editor's frame drawn in skeleton blocks, box for box, so the
		     toolbar and canvas land where the placeholders were. -->
		<EditorSkeleton />
	{:else if !WorkflowEditor || ((workflow.isError || nodeTypes.isError) && !currentWorkflow)}
		<div class="grid flex-1 place-items-center p-6">
			<div class="max-w-lg rounded-lg border border-destructive/25 bg-destructive/5 p-3">
				<!-- A workflow that is not there will not come back on a retry, so a 404
				     says so and offers the way back instead. -->
				{#if workflow.isError && hasStatus(workflow.error, 404)}
					<h1 class="font-semibold">{m.workflows_editor_not_found()}</h1>
					<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.workflows_editor_not_found_body()}</p>
					<Button class="mt-4" href="/app/workflows">
						<ArrowLeft aria-hidden="true" class="size-3.5" />
						{m.workflows_back_to_workflows()}
					</Button>
				{:else}
					<h1 class="font-semibold">{m.workflows_editor_load_failed()}</h1>
					<p class="mt-1 text-xs leading-5 text-muted-foreground">{workflow.isError || nodeTypes.isError ? message(workflow.isError ? workflow.error : nodeTypes.error) : m.workflows_editor_code_failed()}</p>
					<div class="mt-4 flex flex-wrap gap-2">
						<Button variant="outline" onclick={() => { if (!WorkflowEditor) void loadEditor(); if (workflow.isError) void workflow.refetch(); if (nodeTypes.isError) void nodeTypes.refetch(); }}>{m.common_try_again()}</Button>
						<Button variant="ghost" href="/app/workflows">{m.workflows_back_to_workflows()}</Button>
					</div>
				{/if}
			</div>
		</div>
	{:else if currentWorkflow}
		<!-- A refetch that fails while the canvas is already open is a refresh
		     failure, not a page failure. This branch used to win over
		     `currentWorkflow` and replace the editor — with the draft and every
		     unsaved edit inside it — over one 5xx on a window-focus refetch. -->
		{#if workflow.isError}
			<div role="alert" class="flex flex-wrap items-center gap-2 border-b border-destructive/25 bg-destructive/5 px-3 py-1">
				<p class="min-w-0 flex-1 text-xs leading-5 text-destructive">{m.workflows_editor_stale({ message: message(workflow.error) })}</p>
				<Button variant="outline" onclick={() => void workflow.refetch()}>{m.workflows_refresh()}</Button>
			</div>
		{/if}
		<!-- The server moved while this canvas was dirty. Adopting it silently
		     would make the next save revert the other writer; ignoring it would
		     hide that somebody else is editing. So it is offered. -->
		{#if newerRevision}
			<div role="status" class="flex flex-wrap items-center gap-2 border-b border-warning/40 bg-warning/10 px-3 py-1">
				<p class="min-w-0 flex-1 text-xs leading-5">{m.workflows_newer_revision({ revision: newerRevision.latestVersion.revision })}</p>
				<Button variant="outline" onclick={() => void reloadTheirs()}>{m.workflows_reload_theirs()}</Button>
				<Button variant="ghost" onclick={() => (newerRevision = null)}>{m.workflows_keep_mine()}</Button>
			</div>
		{/if}
		{#key canvasFrom}
			<WorkflowEditor
				bind:this={editor}
				header={breadcrumb}
				workflowId={currentWorkflow.id}
				{chatOwner}
				document={currentWorkflow.latestVersion.document}
				definitions={nodeTypes.data ?? []}
				credentials={credentials}
				{credentialsLoaded}
				canCreateCredentials
				{saving}
				{running}
				{saveError}
				{saveIssues}
				{saveConflict}
				runError={runError}
				runMessage={runMessage}
				lastExecutionId={lastExecutionId}
				active={currentWorkflow.active}
				notLive={hasUnpublishedChanges(currentWorkflow)}
				{activating}
				{notices}
				{activationError}
				{history}
				hostIssues={[...runIssues, ...activationIssues]}
				onDirtyChange={(value) => (editorDirty = value)}
				onReloadConflict={() => void reloadTheirs()}
				onOverwriteConflict={(draft) => void overwriteTheirs(draft)}
				autosave={autosaveOn}
				onSave={save}
				onSaveConfirmed={() => toast.success(m.workflows_saved_toast())}
				onRun={run}
				onStop={runStop.stop}
				onActivate={activate}
				onDeactivate={deactivate}
				onPublishLatest={activate}
				onDismissNotice={(key) => (notices = dismissNotice(notices, key))}
			/>
		{/key}
		<ImportReportDrawer
			bind:open={reportOpen}
			workflowName={currentWorkflow.name}
			report={importReport}
			onSelectNode={(nodeID) => editor?.focusNode(nodeID)}
			canSelectNode={(nodeID) => editor?.hasNode(nodeID) ?? false}
			credentialHost={editor?.credentialHost() ?? null}
		/>
	{/if}

	<Dialog.Root bind:open={() => leaveTarget !== null, (open) => { if (!open && !leaveSaving) leaveTarget = null; }}>
		<Dialog.Content aria-describedby="unsaved-leave-description" data-testid="unsaved-leave-dialog">
			<Dialog.Header>
				<Dialog.Title>{m.workflows_unsaved_title()}</Dialog.Title>
				<Dialog.Description id="unsaved-leave-description">{m.workflows_unsaved_body()}</Dialog.Description>
			</Dialog.Header>
			<Dialog.Footer class="gap-2 sm:justify-between">
				<Button variant="ghost" disabled={leaveSaving} onclick={() => (leaveTarget = null)}>{m.workflows_unsaved_cancel()}</Button>
				<div class="flex flex-col-reverse gap-2 sm:flex-row">
					<Button variant="outline" disabled={leaveSaving} onclick={() => void leave()}>{m.workflows_unsaved_discard()}</Button>
					<Button disabled={leaveSaving} onclick={() => void saveAndLeave()}>{leaveSaving ? m.workflows_unsaved_saving() : m.workflows_unsaved_save()}</Button>
				</div>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>

<script lang="ts" module>
	import type { ActivationResource, Document, WorkflowResource, WorkflowVersionSummaryResource } from '#lib/api/generated/models/index.js';
	import type { ExecutionEvent } from '#lib/workflow-editor/event-stream.svelte.js';

	/**
	 * Everything the version panel needs, as one prop.
	 *
	 * Bundled rather than spread across eight props so the dashboard page and
	 * the embed shell cannot mount the panel with different halves of it wired
	 * up — the two hosts have drifted on error handling once already.
	 */
	/**
	 * What a manual run needs to know beyond the workflow's own id.
	 *
	 * A workflow can declare several triggers, and firing all of them is rarely
	 * what Execute means — for a webhook trigger it is a run with an empty item.
	 */
	export type RunSelection = {
		/** The trigger to start from; omitted runs every trigger, as before. */
		triggerNodeId?: string;
		/** Item the named trigger emits. The Chat panel sends `{action, sessionId, chatInput}`. */
		input?: unknown;
		/**
		 * Run only up to this node ("Execute step"): the server runs it and what
		 * it needs, and feeds what still holds from the workflow's last run.
		 */
		destinationNodeId?: string;
		/** `exclusive` runs only the nodes before the destination ("Execute previous nodes"). */
		destinationMode?: 'inclusive' | 'exclusive';
		/**
		 * Marks the run as a trial (FEAT-mh4e8g): pack requests carry
		 * `X-KilasFlow-Execution-Test: true` and `$execution.test` reads true,
		 * so a host API can answer without real side effects.
		 */
		test?: boolean;
		/**
		 * The canvas with its unsaved edits, set when there are any. The host
		 * runs it as a draft: executed as it is, with no revision created.
		 */
		document?: Document;
		/**
		 * Live events of the queued run, for a host that can stream them. The
		 * Chat panel uses them to show the reply being written and the tools
		 * being called; a host that cannot stream simply never calls it.
		 */
		onEvent?: (event: ExecutionEvent) => void;
		/** The run as the host last read it, until it ends. */
		onExecution?: (execution: ExecutionResource) => void;
		/** The run's id, as soon as it is queued. The Chat panel keeps it for a reload. */
		onQueued?: (executionId: string) => void;
		/**
		 * Follows this run, which the Chat panel started before the page was
		 * reloaded, instead of starting one. Only an editor given a
		 * `chatOwner` keeps its chat, so only its host is asked.
		 */
		follow?: string;
		/**
		 * Answers the question a Respond to Chat node asked in a run the Chat
		 * panel started, instead of starting a run: the host posts the reply
		 * to that execution and follows it on, its stream opened after event
		 * `after` (the pause). `until` is the question's own limit, when it has
		 * one: an answer refused after it is no failure, since the panel sends
		 * the message again as a new run. Only the Chat panel sets it.
		 */
		chatReply?: { executionId: string; sessionId: string; chatInput: string; after: number; until?: string };
		/**
		 * The Chat panel started or answered this run, so a question its
		 * Respond to Chat node asks is the panel's to answer. Any other run
		 * that stops on one (Execute with a chat message as its sample input)
		 * has nobody to answer it, and the host cancels it.
		 */
		chat?: boolean;
	};

	export type WorkflowHistoryHost = {
		workflowID: string;
		/** The revision the canvas was loaded from. */
		latestVersionID: string;
		canRestore: boolean;
		canPublish: boolean;
		/**
		 * Unpublishing is deactivation, so it follows the activate authority
		 * rather than the publish one: an embed session shows it only with
		 * workflow:activate.
		 */
		canUnpublish: boolean;
		onRestored: (workflow: WorkflowResource) => void;
		onPublished: (workflow: ActivationResource, version: WorkflowVersionSummaryResource) => void;
		onUnpublished: (workflow: WorkflowResource) => void;
		/**
		 * Takes the workflow a promote or a step back returned. Absent where the
		 * host has no staging to offer: an embedded editor, whose session may
		 * not change what production runs this way.
		 */
		onPromoted?: (workflow: ActivationResource) => void;
	};
</script>

<script lang="ts">
	import { shortcutsBridge } from '#lib/workflow-editor/shortcuts-bridge.svelte.js';
	import { onDestroy, tick, untrack, type Snippet } from 'svelte';

	import { Background, BackgroundVariant, MiniMap, SvelteFlow, ViewportPortal, getViewportForBounds, type Connection as FlowConnection, type EdgeTypes } from '@xyflow/svelte';
	import History from '@lucide/svelte/icons/history';
	import Layers2 from '@lucide/svelte/icons/layers-2';
	import Keyboard from '@lucide/svelte/icons/keyboard';
	import Redo2 from '@lucide/svelte/icons/redo-2';
	import FlaskConical from '@lucide/svelte/icons/flask-conical';
	import Undo2 from '@lucide/svelte/icons/undo-2';
	import Activity from '@lucide/svelte/icons/activity';
	import MessageCircle from '@lucide/svelte/icons/message-circle';
	import Play from '@lucide/svelte/icons/play';
	import PlugZap from '@lucide/svelte/icons/plug-zap';
	import Plus from '@lucide/svelte/icons/plus';
	import Save from '@lucide/svelte/icons/save';
	import Settings from '@lucide/svelte/icons/settings';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import X from '@lucide/svelte/icons/x';
	import CircleCheck from '@lucide/svelte/icons/circle-check';
	import CircleX from '@lucide/svelte/icons/circle-x';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import Square from '@lucide/svelte/icons/square';
	import SquareArrowOutUpRight from '@lucide/svelte/icons/square-arrow-out-up-right';

	import type { Connection, CredentialResource, CredentialTypeResource, WebhookRouteResource, Definition, ExecutionResource, ImportIssue, Item, Node as WorkflowNode, WorkflowDocumentInput, WorkflowTriggerResource } from '#lib/api/generated/models/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import type { ActivationNoticeView } from '#lib/workflow-editor/activation.js';
	import { setCanvasActions } from '#lib/workflow-editor/canvas-actions.js';
	import {
		cloneWorkflowDocument,
		createWorkflowNode,
		documentFromCanvas,
		documentFromFlow,
		duplicateNodes,
		freeOffset,
		nextNodePosition,
		columnAfter,
		pinnedNames,
		positionAfter,
		positionBelow,
		positionFree,
		reconcileCanvas,
		renameNode,
		resolveDefinition,
		toggleNodesDisabled,
		setPinnedData,
		startLeadsTo,
		toWorkflowInput,
		uniqueNodeName,
		updateNodeCredential,
		upstreamNodeNames,
		updateNodeProperty,
		updateNodeSize,
		workflowDocumentEquals,
		type EditorFlowEdge,
		type EditorFlowNode,
		type Occupied,
		type PropertyScope
	} from '#lib/workflow-editor/document.js';
	import { convertN8n, copySelection, pasteInto, readClipboard, type PastePayload } from '#lib/workflow-editor/clipboard.js';
	import { diagnosticSummaryLabel } from '#lib/workflow-editor/import-diagnostics.js';
	import { attachCredentialToNodes, type CredentialAttachHost } from '#lib/workflow-editor/credential-attach.js';
	import { credentialTypesFor, onlyFittingCredential } from '#lib/workflow-editor/credentials.js';
	import { message as apiMessage, errorStatus } from '#lib/api/http.js';
	import { expectedInput } from '#lib/workflow-editor/expected-input.js';
	import { evaluationRunNumber, declaredFieldPaths, previewFieldPaths, previewItemCount, runEvaluator, type ExpressionPreviewSource } from '#lib/workflow-editor/expression-preview.js';
	import PasteReportSheet from './paste-report-sheet.svelte';
	import RailGrip from './rail-grip.svelte';
	import RunWarnings from './run-warnings.svelte';
	import TriggerNotes from './trigger-notes.svelte';
	import { emptyHistory, record as recordHistory, redo as redoHistory, undo as undoHistory, type History as DocumentHistory } from '#lib/workflow-editor/history.js';
	import { CANVAS_DELETE_KEYS, ariaKeyShortcuts, editorShortcut, isCharacterKey, isMacPlatform, isTypingTarget, withShortcut } from '#lib/workflow-editor/shortcuts.js';
	import { singleKeys } from '#lib/workflow-editor/single-keys.svelte.js';
	import { connectTargets, mainOutputCount, portLabel } from '#lib/workflow-editor/ports.js';
	import { isContextMenuKey, menuTargetIDs, nodeMenuItems, nodeMenuLabel, paneMenuItems, wireMenuItems, type NodeMenuAction, type PaneMenuAction, type WireMenuAction } from '#lib/workflow-editor/node-menu.js';
	import { setNodeDisabled, setNodeNote, type NodeNote } from '#lib/workflow-editor/node-state.js';
	import { MINIMAP_BOTTOM, MINIMAP_HEIGHT, MINIMAP_WIDTH, boxAround, boxReaching, dockPadding, fitPadding, runButtonsPlacement, sameView, showsBox, showsMinimap, viewportClearOfMinimap, viewportRevealing, type Box, type Viewport } from '#lib/workflow-editor/canvas-chrome.js';
	import { createCanvasWalk, flowOrder } from '#lib/workflow-editor/keyboard-walk.js';
	import { tidyDocument } from '#lib/workflow-editor/layout.js';
	import { boxOf, createTidyViews } from '#lib/workflow-editor/tidy-view.js';
	import { suggestedReplacement } from '#lib/workflow-editor/placeholder.js';
	import { replaceNode } from '#lib/workflow-editor/replace-node.js';
	import { createRevealGate } from '#lib/workflow-editor/reveal-gate.js';
	import { Autosave, AUTOSAVE_DELAY_MS } from '#lib/workflow-editor/autosave.js';
	import { testModeMatters } from '#lib/workflow-editor/test-mode.js';
	import { fitPaddingBeside, shownSaveError } from '#lib/workflow-editor/save-feedback.js';
	import { mediaQuery } from '#lib/workflow-editor/media.svelte.js';
	import { leaveOut, TILES_PER_FRAME, tilesToFollow } from '#lib/workflow-editor/draw-slices.js';
	import { afterExit, afterNextPaint, afterNextPaintOrPress, canvasDuration, LARGE_CANVAS_NODES, revealDuration, wheelZoomViewport, zoomUnderWay } from '#lib/workflow-editor/motion.js';
	import { railWidth } from '#lib/workflow-editor/rail-width.svelte.js';
	import { isAnnotation } from '#lib/workflow-editor/node-visual.js';
	import { chatHasMemory, chatMemoryMinutes, chatRespondsWithNodes, chatTriggerIn, type ChatSendPayload } from '#lib/workflow-editor/chat.js';
	import { executableTriggerNodes, executeIntent, isTriggerNode, runSkip, type RunSkip } from '#lib/workflow-editor/run-trigger.js';
	import { RunLog } from '#lib/workflow-editor/run-log.svelte.js';
	import { absoluteWebhookURL, API_ENDPOINT_NODE_TYPE } from '#lib/workflow-editor/webhook-address.js';
	import { FORM_TRIGGER_TYPE, formSampleFields, type FormSampleField } from '#lib/workflow-editor/form-sample.js';
	import { defaultSampleInput, sampleInputTrigger, storedSampleInput, storeSampleInput } from '#lib/workflow-editor/sample-input.js';
	import { createPressGuard } from '#lib/workflow-editor/press-guard.js';
	import { followRows } from '#lib/workflow-editor/row-outputs.js';
	import { canConnect, connectionForPickedNode, connectionFromCanvas, connectionToNode, describeConnections, removeNodesReconnecting, resolvedPorts, staleConnections } from '#lib/workflow-editor/ports.js';
	import { withVariant, type CatalogEntry } from '#lib/workflow-editor/catalog.js';
	import { createPortSettler } from '#lib/workflow-editor/port-settle.js';
	import type { CanvasShortcut } from '#lib/workflow-editor/shortcuts.js';
	import { mergeRequiredIssues, requiredParameterIssues } from '#lib/workflow-editor/required-parameters.js';
	import { expressionIssues } from '#lib/workflow-editor/expression-issues.js';
	import { issuesStillThere, type CanvasValidationIssue } from '#lib/workflow-editor/validation.js';
	import { localizeIssues, localizeServerMessage } from '#lib/workflow-editor/server-messages.js';
	import { beforeStartingOver, runOverlayViews, startsOver } from '#lib/workflow-editor/event-stream.svelte.js';
	import { nodeRunsByNode, preferredNodeRun, runStepCount, runWarnings, selectableNodeRuns } from '#lib/workflow-editor/execution.js';
	import { AiLog, callIdsOfSubNode, hasAiNodes, subNodeCalls } from '#lib/workflow-editor/ai-log.svelte.js';
	import { pinnableOutput, pinnedDataLimitLabel } from '#lib/workflow-editor/pinned-data.js';
	import { debugPins } from '#lib/workflow-editor/debug-execution.js';
	import { createRunOverlay, setRunOverlay, syncRunSet, syncRunViews } from '#lib/workflow-editor/run-overlay.svelte.js';
	import { createTriggerStatuses, syncTriggerStatuses, triggerNotes, triggerRefetchInterval, triggerTone } from '#lib/workflow-editor/trigger-status.svelte.js';
	import { staleRunNodes, type RunGraph } from '#lib/workflow-editor/stale-run.js';
	import { runKeeper } from '#lib/workflow-editor/run-kept.js';
	import { canListen } from '#lib/workflow-editor/webhook-listen.js';
	import { isFinished } from '#lib/workflow-editor/follow-run.js';
	import { SHOWN_RUN } from '#lib/workflow-editor/shown-run.js';
	import { toast } from 'svelte-sonner';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';

	import ActivationNotices from './activation-notices.svelte';
	import AiCallBrowser from './ai-call-browser.svelte';
	import LogsDock from './logs-dock.svelte';
	import EditorControls from './editor-controls.svelte';
	import CanvasBridge, { type CanvasFlow } from './canvas-bridge.svelte';
	import CanvasEdge from './canvas-edge.svelte';
	import CanvasNode from './canvas-node.svelte';
	import NodeContextMenu from './node-context-menu.svelte';
	import NodePicker from './node-picker.svelte';
	import NodeRunData from './node-run-data.svelte';
	import NodeView from './node-view.svelte';
	import ShortcutsDialog from './shortcuts-dialog.svelte';
	import WorkflowViewTabs from './workflow-view-tabs.svelte';
	import PanelSaveHint from '#lib/components/workflow-editor/panel-save-hint.svelte';
	import PropertiesPanel from './properties-panel.svelte';
	import CredentialEditor from '#lib/components/dashboard/credential-editor.svelte';
	import type { StagingResource } from '#lib/api/generated/models/index.js';
	import { createListCredentialTypes } from '#lib/api/generated/credentials/credentials.js';
	import { createGetWorkflowStaging } from '#lib/api/generated/staging/staging.js';
	import { createListWorkflowTriggers } from '#lib/api/generated/workflow-lifecycle/workflow-lifecycle.js';
	import { cancelExecution, getExecution, getExecutionDocument } from '#lib/api/generated/executions/executions.js';
	import { createListWorkflowWebhooks, getListWorkflowWebhooksQueryKey } from '#lib/api/generated/workflows/workflows.js';
	import RunSelector from './run-selector.svelte';
	import StagingPanel from './staging-panel.svelte';
	import VersionPanel from './version-panel.svelte';
	import PinnedDataDialog from './pinned-data-dialog.svelte';
	import SampleInputDialog from './sample-input-dialog.svelte';
	import WorkflowSettingsDialog from './workflow-settings-dialog.svelte';
	import WorkflowTitle from './workflow-title.svelte';
	import { applySettingsForm, readSettingsForm, renameWorkflow, withReaderZone, withZone, workflowZone, type RenameProblem, type SettingsProblem, type WorkflowSettingsForm } from '#lib/workflow-editor/workflow-settings.js';

	let {
		header,
		workflowId = '',
		chatOwner = null,
		document,
		definitions,
		credentials = [],
		credentialsLoaded = true,
		readOnly = false,
		hideRun = false,
		testRunsOnly = false,
		toolbarRun = true,
		hideSave = false,
		autosave = false,
		saving = false,
		running = false,
		saveError = null,
		saveIssues = [],
		runError = null,
		runMessage = null,
		lastExecutionId = null,
		active = false,
		activating = false,
		notices = [],
		activationError = null,
		history = null,
		notLive = false,
		saveConflict = false,
		hostIssues = [],
		onSave,
		onSaveConfirmed,
		onRun,
		onStop,
		onChatRunCancelled,
		onActivate,
		onDeactivate,
		onPublishLatest,
		onDismissNotice,
		onDirtyChange,
		onReloadConflict,
		onOverwriteConflict,
		canCreateCredentials = false
	}: {
		/**
		 * Rendered at the head of the toolbar, and handed the workflow's title to
		 * place in it. The embed surface passes none, and so shows neither the
		 * title nor the settings entry.
		 */
		header?: Snippet<[Snippet]>;
		/** The workflow being edited; the settings dialog keeps it out of the error-workflow choices. */
		workflowId?: string;
		/** Whose test chat a reload brings back (AuthMode.callerId); null, and the chat starts over. */
		chatOwner?: string | null;
		document: Document;
		definitions: Definition[];
		credentials?: CredentialResource[];
		/** False until the host has finished loading the credential list. */
		credentialsLoaded?: boolean;
		// A read-only editor still renders and still inspects; it simply cannot
		// change anything. The server enforces the same boundary, so hiding a
		// control is never the thing that stops an edit.
		readOnly?: boolean;
		hideRun?: boolean;
		/** Every run from here is a test run, and test mode cannot be turned off: a host's choice for its embedded editor. */
		testRunsOnly?: boolean;
		/**
		 * Draw Execute in the toolbar too, beside the one at the bottom of the
		 * canvas. An embedded editor draws one: its reader did not come to learn
		 * the editor, and two buttons for one thing read as two things.
		 */
		toolbarRun?: boolean;
		hideSave?: boolean;
		/**
		 * Save the draft by itself once the edits pause (see autosave.ts). The
		 * dashboard turns it on; an embedding host keeps saving in its own hands.
		 */
		autosave?: boolean;
		saving?: boolean;
		running?: boolean;
		saveError?: string | null;
		saveIssues?: CanvasValidationIssue[];
		runError?: string | null;
		runMessage?: string | null;
		/** Most recent execution started from this editor session, for deep-link feedback. */
		lastExecutionId?: string | null;
		/** Whether the server currently has this workflow pinned active. */
		active?: boolean;
		activating?: boolean;
		/** What the last activation could not do for the user, until dismissed. */
		notices?: ActivationNoticeView[];
		activationError?: string | null;
		/** Supplied by a surface that can reach the version history. Null hides it. */
		history?: WorkflowHistoryHost | null;
		/** The workflow is active and runs an older revision than the one saved last. */
		notLive?: boolean;
		/** The server holds a newer revision than the one this draft was loaded from. */
		saveConflict?: boolean;
		/** Compile failures a host learned from activate/run, shown beside the save issues. */
		hostIssues?: CanvasValidationIssue[];
		onSave: (input: WorkflowDocumentInput) => Promise<void>;
		/**
		 * Told after a save the user asked for (the Save button or its shortcut)
		 * has taken. Saves the editor makes on its own way to a run or a chat
		 * message are not announced, so a host's confirmation stays rare.
		 */
		onSaveConfirmed?: () => void;
		/**
		 * Queues a manual run of the saved revision.
		 *
		 * The options name the trigger to start from, when the workflow declares
		 * several and the user picked one; a host that ignores them keeps the
		 * server's "run every trigger" default. Chat sends the trigger plus the
		 * message payload and uses the returned execution for the reply.
		 */
		onRun: (selection?: RunSelection) => Promise<ExecutionResource | void>;
		/**
		 * Stops the run in flight. A host that passes it turns the canvas's run
		 * button into Stop while a run is going; without it the button only
		 * says that one is.
		 */
		onStop?: () => Promise<void>;
		/** The Chat panel gave up on a run waiting for its answer and cancelled it: nothing follows that run any more. */
		onChatRunCancelled?: (execution: { id: string; status: string }) => void;
		onActivate?: () => Promise<void>;
		onDeactivate?: () => Promise<void>;
		/**
		 * Makes the saved revision the one an active workflow runs. A surface
		 * that may not publish leaves it out, and the editor then only says that
		 * the changes are not live.
		 */
		onPublishLatest?: () => Promise<void>;
		onDismissNotice?: (key: string) => void;
		/**
		 * Whether the canvas has edits the server has not stored.
		 *
		 * The host owns the browser-level guards — leaving the page, adopting a
		 * newer server revision — and only this component knows the answer.
		 */
		onDirtyChange?: (dirty: boolean) => void;
		/** Replace the draft with the server's newer revision. */
		onReloadConflict?: () => void;
		/** Store the draft, as it is on the canvas now, over the newer revision. */
		onOverwriteConflict?: (draft: WorkflowDocumentInput) => void;
		/**
		 * Whether a node's credential picker may make a new credential in place.
		 * The dashboard says yes; an embedded editor keeps to what its host lists.
		 */
		canCreateCredentials?: boolean;
	} = $props();

	// A credential made from a node's picker, held here until the host's list
	// is read again: the picker has to offer it at once, or the node would
	// name an id the select cannot show.
	let createdCredentials = $state<CredentialResource[]>([]);
	const pickerCredentials = $derived([
		...credentials.map((listed) => createdCredentials.find((created) => created.id === listed.id) ?? listed),
		...createdCredentials.filter((created) => !credentials.some((listed) => listed.id === created.id))
	]);
	// Also read where the editor makes no credentials: the import report names
	// a type by its display name, as the node's picker does, and the panel
	// reads this same list for the same purpose.
	const credentialTypes = createListCredentialTypes<CredentialTypeResource[]>(() => ({
		query: {
			select: (response) => (response.status === 200 ? (response.data ?? []) : [])
		}
	}));
	let credentialEditor = $state<ReturnType<typeof CredentialEditor>>();
	// Which nodes and type the open form is for, fixed when it opens: the
	// attachment goes where the user asked even if the selection moves. A
	// node's picker opens it for that node; an import report entry for every
	// node the entry names.
	let creatingCredentialFor: { nodeIDs: string[]; typeID: string } | null = null;

	function createCredentialFor(typeID: string) {
		if (locked || !selectedNode) return;
		openCredentialForm([selectedNode.id], typeID, `credential-${typeID}`);
	}

	function openCredentialForm(nodeIDs: readonly string[], typeID: string, focusID: string) {
		stagingCredentialMade = null;
		creatingCredentialFor = { nodeIDs: [...nodeIDs], typeID };
		lastCredentialFocus = focusID;
		credentialEditor?.openCreate(typeID, true);
	}

	// The staging panel's own: its credential stands in for a node's and is
	// never attached to one.
	let stagingCredentialMade: { typeID: string; done: (id: string) => void } | null = null;

	function createStagingCredential(typeID: string, done: (id: string) => void) {
		creatingCredentialFor = null;
		stagingCredentialMade = { typeID, done };
		credentialEditor?.openCreate(typeID, true);
	}

	// What should take focus when the form closes, if the control that opened
	// it is gone by then: the node's picker for its type, or the report
	// entry's attach control.
	let lastCredentialFocus = '';

	function credentialSaved(credential: CredentialResource, change: { created: boolean }) {
		createdCredentials = [...createdCredentials.filter((created) => created.id !== credential.id), credential];
		if (change.created && stagingCredentialMade?.typeID === credential.type) {
			const { done } = stagingCredentialMade;
			stagingCredentialMade = null;
			return done(credential.id);
		}
		// Only the save that made the credential attaches it: a later edit or an
		// OAuth reconnect of the same form only refreshes what the picker shows.
		const target = creatingCredentialFor;
		if (!change.created || !target || credential.type !== target.typeID || locked) return;
		creatingCredentialFor = null;
		attachCredential(target.nodeIDs, target.typeID, credential.id);
	}

	function credentialPickerFocus(): HTMLElement | null {
		if (!lastCredentialFocus) return null;
		const found = globalThis.document?.getElementById(lastCredentialFocus);
		return found?.matches('button, select') ? found : (found?.querySelector<HTMLElement>('button, select') ?? null);
	}

	/** The credential types a node's own picker shows now, or null when the node is gone. */
	function nodeCredentialTypes(nodeID: string): string[] | null {
		const node = (draft.nodes ?? []).find((candidate) => candidate.id === nodeID);
		if (!node) return null;
		const definition = resolveDefinition(node.type, node.typeVersion, definitions) ?? undefined;
		return credentialTypesFor(definition, (node.parameters ?? {}) as Record<string, unknown>);
	}

	/** Attaches a credential to the nodes as one edit, the way each node's picker would. */
	function attachCredential(nodeIDs: readonly string[], typeID: string, credentialID: string) {
		if (locked) return;
		replaceDraft(attachCredentialToNodes(draft, nodeIDs, typeID, credentialID, nodeCredentialTypes));
	}

	function credentialTypeName(typeID: string): string {
		return (credentialTypes.data ?? []).find((candidate) => candidate.id === typeID)?.displayName ?? typeID;
	}

	// The import and paste reports attach a missing credential through this:
	// the draft, the credentials and the "new credential" form are the ones
	// the node pickers use, so a report can offer nothing a picker would not.
	const reportCredentials: CredentialAttachHost = {
		get credentials() {
			return pickerCredentials;
		},
		get locked() {
			return locked;
		},
		acceptedTypes: nodeCredentialTypes,
		attached(nodeID, typeID) {
			const node = (draft.nodes ?? []).find((candidate) => candidate.id === nodeID);
			return (node?.credentials as Record<string, string> | undefined)?.[typeID] ?? '';
		},
		typeName: credentialTypeName,
		attach: attachCredential,
		get create() {
			return offerCredentialCreate
				? (nodeIDs: readonly string[], typeID: string) => openCredentialForm(nodeIDs, typeID, `credential-attach-${nodeIDs.join('-')}`)
				: null;
		}
	};

	/** What the import report beside the canvas uses to attach a missing credential. */
	export function credentialHost(): CredentialAttachHost {
		return reportCredentials;
	}

	const nodeTypes = { workflow: CanvasNode };
	// n8n's navigation (UXE-9): the wheel and a two-finger scroll pan, Shift
	// turns it sideways, and Cmd or Ctrl held over it zooms. A trackpad pinch
	// zooms regardless, through Svelte Flow's zoomOnPinch.
	const ZOOM_KEYS = ['Meta', 'Control'];
	// The flow's zoom limits, named so the wheel zoom below clamps to the same.
	const MIN_ZOOM = 0.1;
	const MAX_ZOOM = 2;
	/** ⌘ on a Mac, Ctrl everywhere else, in the shortcut overlay. */
	const macKeys = isMacPlatform(globalThis.navigator);
	// Registered under the built-in names, which is what the projection gives
	// its edges; the replay canvas registers the same component.
	// Typed as the library's own edge map: the component receives the built-in
	// edge props plus `data`, which the canvas edge ignores.
	const edgeTypes = { smoothstep: CanvasEdge, default: CanvasEdge } as unknown as EdgeTypes;
	// Matches the `lg:` breakpoint the layout below switches on.
	const narrow = mediaQuery('(max-width: 1023.98px)');
	function initialCanvasState() {
		return documentFromCanvas(document, definitions);
	}
	// `raw` state on purpose: assigning a proxied document deep-wraps every node
	// and parameter on each keystroke, which is work the canvas never reads —
	// everything that touches the draft replaces it wholesale.
	let draft = $state.raw<Document>(initialDraft());
	const initialCanvas = initialCanvasState();
	// Svelte Flow owns the mutable node/edge objects while the editor replaces
	// the arrays at each canonical-document boundary. Keeping them raw avoids
	// wrapping Flow internals in Svelte proxies on large canvases.
	let nodes = $state.raw<EditorFlowNode[]>(initialCanvas.nodes);
	let edges = $state.raw<EditorFlowEdge[]>(initialCanvas.edges);
	/**
	 * Undo/redo, as snapshots of the whole draft.
	 *
	 * A draft is already replaced rather than mutated, so keeping the previous
	 * one costs a reference — while an inverse operation per edit would be a
	 * second implementation of every mutation, free to drift from the first.
	 */
	let undoStack = $state.raw<DocumentHistory<Document>>(emptyHistory());
	const canUndo = $derived(undoStack.past.length > 0);
	const canRedo = $derived(undoStack.future.length > 0);
	/** Every selected node, not just the first: a group drag used to lose all but one. */
	let selectedNodeIDs = $state<string[]>([]);
	let selectedNodeID = $state<string | null>(null);
	/** Every selected connection: select-all selects the wires too, as n8n's does. */
	let selectedEdgeIDs = $state<string[]>([]);
	const selectedEdgeID = $derived(selectedEdgeIDs[0] ?? null);
	let pickerOpen = $state(false);
	let triggersOnly = $state(false);
	// Set when the picker was opened from a node's output port, so the step it
	// adds arrives already connected instead of stranded on the canvas.
	let pendingSource = $state<{ nodeID: string; port: string } | null>(null);
	/** The connection kind an attachment slot accepts, so the picker offers only what fits. */
	let pendingKind = $state<string | null>(null);
	/** The node a picked node is to take the place of: an import placeholder being replaced. */
	let pendingReplace = $state<string | null>(null);
	/** The connection a new step is being spliced into, or null. */
	let pendingSplice = $state<string | null>(null);
	/** Where a wire was dropped on empty canvas: the new step lands under the pointer. */
	let pendingPosition = $state<{ x: number; y: number } | null>(null);
	/** The node whose name is being edited inline, and the text so far. */
	let renameTarget = $state<string | null>(null);
	let renameValue = $state('');
	let renameInput = $state<HTMLInputElement>();
	let shortcutsOpen = $state(false);
	// The sidebar's Help menu offers this overlay while the editor is mounted.
	$effect(() => {
		shortcutsBridge.available = true;
		return () => {
			shortcutsBridge.available = false;
		};
	});
	let answeredShortcutRequests = shortcutsBridge.requests;
	$effect(() => {
		const requests = shortcutsBridge.requests;
		if (requests === answeredShortcutRequests) return;
		answeredShortcutRequests = requests;
		shortcutsOpen = true;
	});
	/**
	 * The node context menu, while one is open: the node it was asked on, where
	 * (in the canvas region's coordinates), and the element focus returns to.
	 */
	let nodeMenu = $state<{ nodeID: string; at: { x: number; y: number }; returnFocus: HTMLElement | null } | null>(null);
	/** The menu of the empty canvas or of a wire, while one is open; `flowAt` is where in the graph it was asked for. */
	let canvasMenu = $state<{ edgeID: string | null; at: { x: number; y: number }; flowAt: { x: number; y: number } | null; returnFocus: HTMLElement | null } | null>(null);
	/** The list of steps a node can be connected to, while one is open. */
	let connectMenu = $state<{ nodeID: string; at: { x: number; y: number }; returnFocus: HTMLElement | null } | null>(null);
	/** What the last clipboard action did, until the next action or CANVAS_MESSAGE_MS. */
	let canvasMessage = $state<string | null>(null);
	// Long enough to read "Undo brings them back" twice. One that leads to a
	// report stays until it is dismissed: its link is the way in.
	const CANVAS_MESSAGE_MS = 8_000;
	$effect(() => {
		const said = canvasMessage;
		if (!said || pasteReport?.message === said) return;
		const timer = setTimeout(() => {
			if (canvasMessage === said) canvasMessage = null;
		}, CANVAS_MESSAGE_MS);
		return () => clearTimeout(timer);
	});
	/** The last paste's import report, while its status line is showing. */
	let pasteReport = $state<{ message: string; issues: ImportIssue[] } | null>(null);
	let pasteReportOpen = $state(false);
	/**
	 * Which paste an answer from the server belongs to. A plain counter, not
	 * state: nothing renders from it, and a second paste while the first is
	 * converting must win, not be overwritten by the slower answer.
	 */
	let pasteSequence = 0;
	let editorSection = $state<HTMLElement>();
	let flow = $state<CanvasFlow | null>(null);

	/** What is said when an arrow key moves a node; the library's line is English and gives the place it left. */
	const MOVED = { up: m.canvas_moved_up, down: m.canvas_moved_down, left: m.canvas_moved_left, right: m.canvas_moved_right };

	/**
	 * SvelteFlow's own control chrome, in the runtime locale.
	 *
	 * The zoom buttons carry these as both their accessible name and their
	 * tooltip, so they are copy a sighted user reads — the library ships them in
	 * English and reads the override out of this prop. Derived rather than
	 * declared, so flipping the locale re-labels the buttons without a remount.
	 */
	const ariaLabels = $derived({
		'controls.ariaLabel': m.canvas_controls_aria(),
		'controls.zoomIn.ariaLabel': m.canvas_zoom_in(),
		'controls.zoomOut.ariaLabel': m.canvas_zoom_out(),
		'controls.fitView.ariaLabel': m.canvas_fit_view(),
		// Svelte Flow reads the first when its keys are off and the second when
		// they are on, whatever the names say.
		'node.a11yDescription.default': m.canvas_keys_node(),
		'node.a11yDescription.keyboardDisabled': m.canvas_keys_node(),
		'edge.a11yDescription.default': m.canvas_keys_edge(),
		'node.a11yDescription.ariaLiveMessage': ({ direction }: { direction: string }) => MOVED[direction as keyof typeof MOVED]?.() ?? ''
	});
	let propertyPanelOpen = $state(false);
	/** The node view over the canvas (double click or Enter on a node, wide screens). */
	let nodeViewOpen = $state(false);
	let propertyDialog = $state<HTMLDivElement>();
	let propertyCloseButton = $state<HTMLButtonElement>();
	let propertyReturnFocus = $state<HTMLElement | null>(null);
	let wasPropertyPanelOpen = $state(false);
	let canvasRegion = $state<HTMLDivElement>();
	let inspectorRegion = $state<HTMLElement>();
	let historyOpen = $state(false);
	let stagingOpen = $state(false);
	// Staging serves API endpoints, so only a workflow with one has it in its
	// toolbar. The query goes by the saved revision: a save makes a newer one
	// that staging does not have yet.
	const hasStaging = $derived(Boolean(history?.onPromoted) && (draft.nodes ?? []).some((node) => node.type === API_ENDPOINT_NODE_TYPE));
	const staging = createGetWorkflowStaging<StagingResource>(
		() => history?.workflowID ?? '',
		() => ({
			query: {
				enabled: hasStaging,
				select: (response) => {
					if (response.status !== 200) throw new Error(m.staging_unexpected_response());
					return response.data;
				}
			}
		})
	);
	let stagingRead = '';
	$effect(() => {
		const revision = history?.latestVersionID ?? '';
		if (!hasStaging || stagingRead === revision) return;
		const first = stagingRead === '';
		stagingRead = revision;
		if (!first) void staging.refetch();
	});
	let settingsOpen = $state(false);
	/**
	 * The stored revision being previewed on the canvas, or null for the draft.
	 *
	 * The preview is drawn *beside* `draft` rather than into it. Loading a
	 * version into the draft and putting it back afterwards would be the same
	 * work with one extra failure — anything that went wrong mid-way, including
	 * closing the panel, would leave the user's unsaved edits overwritten by a
	 * version they were only looking at.
	 */
	let preview = $state.raw<{ versionID: string; revision: number; document: Document } | null>(null);
	/** Compile failures a publish was refused with, shown in the save-issue list. */
	let historyIssues = $state<CanvasValidationIssue[]>([]);

	const previewing = $derived(preview !== null);
	/** What the canvas is showing: the previewed revision, or the draft. */
	const displayed = $derived(preview?.document ?? draft);
	// Previewing is read-only for the same reason `readOnly` is, and is folded
	// into one flag so a new mutation cannot be added that honours one and not
	// the other.
	const locked = $derived(readOnly || previewing);
	// Offered once the types are in: the form needs the type's fields and
	// name, and a failed read leaves the picker pointing at Credentials.
	const offerCredentialCreate = $derived(canCreateCredentials && !locked && (credentialTypes.data?.length ?? 0) > 0);
	// Required fields left empty, found while editing rather than when a run is
	// refused, one issue per field. They go on the canvas as the node badge;
	// the list above the canvas stays the server's, except that a field the
	// server and the live check both report is listed once, readably, and
	// leaves the list as soon as it is filled (mergeRequiredIssues).
	const requiredIssues = $derived(requiredParameterIssues(displayed, definitions));
	const mergedIssues = $derived(mergeRequiredIssues(issuesStillThere([...saveIssues, ...hostIssues, ...historyIssues], displayed), requiredIssues, displayed, definitions, credentialTypeName));
	const issues = $derived(localizeIssues(mergedIssues.list));
	// A refused activation comes with the issues that refused it. Then the list
	// is the answer, under a line that says what it is about, and the server's
	// own "workflow validation failed" beside it would only repeat it.
	const activationIssuesListed = $derived(Boolean(activationError) && hostIssues.length > 0);
	const activationRefused = $derived(activationIssuesListed && !active);
	// The list of problems says why the run was refused, so the note beside it
	// does not repeat a bare "workflow validation failed".
	let runRefused = $state(false);
	/** The refused run was the chat's, which lists the problems in the conversation: they are not listed twice. */
	let refusedInChat = $state(false);
	/** The run on the canvas was started by a message in the chat. */
	let runInChat = $state(false);
	// One list, over the canvas. Closed with its cross it stays away until it
	// has something else to say, or the same refusal is asked for again.
	const problems = $derived(issues.map((issue) => issue.message).join('\n'));
	let hiddenProblems = $state('');
	$effect(() => {
		void saveIssues;
		void hostIssues;
		void historyIssues;
		hiddenProblems = '';
	});
	const problemsShown = $derived(issues.length > 0 && !refusedInChat && problems !== hiddenProblems);
	const problemsTitle = $derived(activationRefused ? m.editor_activation_blocked() : runRefused ? m.editor_chat_blocked() : m.editor_problems_title());
	// Expressions that fail on every item (an unclosed {{, an unknown root, a
	// node name the workflow does not have), on the same badge and ranked
	// below an empty required field, which stops the node first.
	const expressionProblems = $derived(expressionIssues(displayed, definitions));
	const canvasIssues = $derived([...expressionProblems, ...localizeIssues(mergedIssues.canvas)]);

	/** The text of a sticky note being written, which is in the draft once the note is left. */
	let noteTyped = $state(false);
	const dirty = $derived(noteTyped || !workflowDocumentEquals(document, draft));
	// Unsaved changes make Save the toolbar's primary action (see the toolbar).
	const saveFilled = $derived(dirty && !saving);
	/** A stop was asked for and the run has not ended yet. */
	let stopping = $state(false);
	$effect(() => {
		if (!running) stopping = false;
	});
	/** Execute and Stop are one button: a press meant for the other one is not taken. */
	const runPress = createPressGuard();
	$effect(() => runPress.turned(canStop));
	async function stopRun() {
		if (!onStop || stopping) return;
		stopping = true;
		try {
			await onStop();
		} catch (error) {
			stopping = false;
			toast.error(m.executions_stop_failed({ message: apiMessage(error) }));
		}
	}
	// The host owns the unsaved-changes guards and cannot see the draft.
	$effect(() => {
		onDirtyChange?.(dirty);
	});
	// A sticky note being written is not in the draft yet, so it waits for the
	// note to be left; a conflict waits for the user's choice in its banner.
	// save() itself tells the autosaver when the server refused the draft.
	const autosaver = new Autosave<Document>(async (pending) => {
		if (pending === draft) await save();
		return true;
	});
	$effect(() => {
		autosaver.schedule(draft, autosave && dirty && !noteTyped && !locked && !saving && !saveConflict);
	});
	$effect(() => () => autosaver.cancel());
	// With autosave on, a panel need not ask for a save at every pause in the
	// typing: its "Unsaved changes" row came and went with each field. It asks
	// once a change has outlasted the save that should have taken it.
	let overdue = $state(false);
	$effect(() => {
		void draft;
		overdue = false;
		if (!autosave || !dirty) return;
		const timer = setTimeout(() => (overdue = true), AUTOSAVE_DELAY_MS * 2);
		return () => clearTimeout(timer);
	});
	const asksForSave = $derived(dirty && (!autosave || overdue));
	// What the toolbar's live region announces. A preview outranks the other
	// three because it is the only one under which the controls do nothing.
	const canvasStatus = $derived(
		preview
			? m.editor_state_previewing({ revision: preview.revision })
			: readOnly
				? m.editor_state_read_only()
				: dirty
					? m.editor_state_unsaved()
					: notLive
						? m.editor_state_saved_not_live()
						: m.editor_state_saved()
	);
	// Activation appears only for a surface that supplied both halves of it. The
	// embed supplies them only to a session minted with workflow:activate,
	// because a host application decides when its own workflows go live and a
	// button inside its iframe must not take that decision away from it unless
	// the host handed it over. Activation acts on the saved revision rather than
	// the canvas, so a read-only canvas keeps it; a preview of an older revision
	// does not, because the switch would not act on what is drawn.
	const canActivate = $derived(!previewing && Boolean(onActivate) && Boolean(onDeactivate));
	// A dirty canvas has to be saved first, because activation pins the latest
	// *saved* revision: activating here would publish something other than what
	// the user is looking at. Deactivating is never ambiguous that way.
	const activationBlockedByDirty = $derived(!active && dirty);
	// A disabled Chat Trigger cannot be run, so it offers no chat: no Open chat
	// on the canvas or on the node, and no Chat column in the dock.
	const chatTrigger = $derived(chatTriggerIn((displayed.nodes ?? []).filter((node) => !node.disabled)));
	const showChat = $derived(Boolean(chatTrigger) && !hideRun && !previewing);
	const minimapShown = $derived(showsMinimap(displayed.nodes?.length ?? 0, narrow.current));
	// With a chat trigger as the only trigger, Open chat is how this workflow
	// runs, so it takes Execute's place as the canvas's filled button.
	const chatOnly = $derived(showChat && executableTriggerNodes(displayed.nodes ?? [], definitions).length === 0);
	let logsDock = $state<ReturnType<typeof LogsDock>>();
	/**
	 * Opens the dock on the chat with the caret in its input: Open chat, the
	 * trigger's own button, Execute on a chat-only graph. `opener` is the
	 * canvas control that asked, which Escape in the chat gives focus back to.
	 */
	function openChat(opener: HTMLElement | null = null) {
		void logsDock?.openChat(opener);
	}
	// A run's first AI call opens the dock for this editor only, once per run
	// (FEAT-rwitwa): never stored, so the person's own collapse is what a
	// reload or another workflow comes back to, and a collapse during the run
	// is not undone when the run settles.
	let dockRevealed = $state(false);
	let revealedFor = -1;
	function revealDock() {
		if (revealedFor === runSession) return;
		revealedFor = runSession;
		dockRevealed = true;
	}
	/** The chat is on screen: the dock open on its Chat column. What the canvas's chat button says and toggles. */
	const chatShown = $derived(logsDock?.chatShown() ?? false);
	// The run buttons lift above the minimap where, centred, they would cover
	// it; in a canvas too short for that they stay down and the minimap goes.
	let canvasWidth = $state(0);
	let canvasHeight = $state(0);
	let runButtonsWidth = $state(0);
	let runButtonsHeight = $state(0);
	const runButtons = $derived(
		runButtonsPlacement(
			{ width: canvasWidth, height: canvasHeight },
			// Hidden, the buttons keep their last measurement; they place nothing.
			hideRun ? { width: 0, height: 0 } : { width: runButtonsWidth, height: runButtonsHeight },
			minimapShown
		)
	);
	// Toasts come in at the bottom centre, over the run buttons: while this
	// canvas is on screen they stop above them (the root layout reads this).
	$effect(() => {
		void canvasWidth;
		void canvasHeight;
		if (!canvasRegion || hideRun || runButtonsHeight === 0) return;
		const root = globalThis.document.documentElement;
		const above = globalThis.innerHeight - canvasRegion.getBoundingClientRect().bottom + runButtons.bottom + runButtonsHeight + 12;
		root.style.setProperty('--kf-toast-bottom', `${Math.round(above)}px`);
		return () => root.style.removeProperty('--kf-toast-bottom');
	});
	const selectedNode = $derived((displayed.nodes ?? []).find((node) => node.id === selectedNodeID) ?? null);
	const selectedUpstreamNames = $derived(selectedNodeID ? upstreamNodeNames(displayed, selectedNodeID) : []);
	const workflowNodeNames = $derived((displayed.nodes ?? []).map((node) => node.name));
	const selectedPinned = $derived(selectedNode !== null && pinnedNames(displayed).has(selectedNode.name));
	// The panel's webhook address is looked up from what the server holds, so it
	// is given the selected node as `document` has it, not the draft being typed.
	const selectedSavedNode = $derived(selectedNodeID ? ((document.nodes ?? []).find((node) => node.id === selectedNodeID) ?? null) : null);
	const selectedDefinition = $derived(
		selectedNode ? (resolveDefinition(selectedNode.type, selectedNode.typeVersion, definitions) ?? null) : null
	);
	const selectedResolvedVersion = $derived(selectedDefinition ? selectedDefinition.version : null);
	// The inspector only exists while a node is selected. A permanent empty panel
	// would cost the canvas 20rem to say nothing, and the canvas is what the user
	// came here for.
	// A selected node the catalogue does not know — most often an n8n
	// import's unsupported placeholder — has no definition, so the inspector
	// above never opens for it. It still needs a surface that says what it
	// is: the import capsule in its parameters carries the original n8n type
	// and version, and without that the placeholder is a grey tile with no
	// explanation. Read-only by construction: there is nothing to edit.
	const selectedUncatalogued = $derived(selectedNodeIDs.length <= 1 && selectedNode !== null && selectedDefinition === null);
	const capsuleOrigin = $derived(
		selectedNode &&
		typeof selectedNode.parameters?.originalType === 'string' &&
		selectedNode.parameters.originalType !== ''
			? {
					type: selectedNode.parameters.originalType,
					version: selectedNode.parameters.originalTypeVersion
				}
			: null
	);
	// The node the importer suggests in an unsupported placeholder's place, when
	// this editor offers it: named in the panel, and offered first by the
	// picker that Replace opens.
	const selectedSuggestion = $derived(selectedNode ? suggestedReplacement(selectedNode, definitions) : null);
	const replacingSuggestion = $derived.by(() => {
		const target = pendingReplace ? (draft.nodes ?? []).find((node) => node.id === pendingReplace) : undefined;
		return target ? suggestedReplacement(target, definitions) : null;
	});
	// One panel is one node's. Over a selection of several it showed the first
	// of them as if it stood for all.
	const inspecting = $derived(selectedNodeIDs.length <= 1);
	const showInspector = $derived(!narrow.current && inspecting && !nodeViewOpen && Boolean(selectedNode && selectedDefinition));
	// The node whose pinned data is being edited, and what the editor opens on.
	/** The webhook trigger Execute is waiting on a sample request for (FEAT-bfrkyk). */
	type StepDestination = { destinationNodeId: string; destinationMode: 'inclusive' | 'exclusive' };
	let sampleEditor = $state<{ triggerID: string; name: string; initial: string | undefined; fields: FormSampleField[] | null; destination?: StepDestination } | null>(null);
	// Where the form being tried is served, asked only while its dialog is up.
	const formRoutes = createListWorkflowWebhooks<WebhookRouteResource[]>(() => workflowId, () => ({
		query: {
			enabled: Boolean(workflowId && header && sampleEditor?.fields),
			queryKey: [...getListWorkflowWebhooksQueryKey(workflowId), sampleEditor?.triggerID ?? ''],
			staleTime: 0,
			select: (response) => (response.status === 200 ? (response.data ?? []) : [])
		}
	}));
	const formURL = $derived.by(() => {
		const route = formRoutes.data?.find((candidate) => candidate.nodeId === sampleEditor?.triggerID);
		return route ? absoluteWebhookURL(route.url, globalThis.location?.origin ?? '') : null;
	});
	let pinEditor = $state<{ nodeID: string; name: string; items: Item[]; pinned: boolean; note: string | null } | null>(null);
	// A surface that owns the keyboard while it is open. The canvas shortcuts
	// must not act behind a dialog, and on a narrow screen the inspector *is* a
	// modal.
	const overlayOpen = $derived(nodeViewOpen || shortcutsOpen || settingsOpen || pickerOpen || historyOpen || stagingOpen || pinEditor !== null || nodeMenu !== null || canvasMenu !== null || connectMenu !== null || (narrow.current && inspecting && propertyPanelOpen));

	// Whether a step can be run from a node now. A locked canvas can still run:
	// a read-only session with the run scope executes the saved revision.
	const canRunStep = $derived(!hideRun && !running && !previewing);
	/** The canvas's run button is Stop: a run is going and the host can end it. */
	const canStop = $derived(running && Boolean(onStop));
	const CANVAS_NOTE =
		'pointer-events-auto flex max-w-full gap-2 rounded-lg border border-border bg-popover py-1 pr-2 pl-3 text-xs leading-6 text-popover-foreground shadow-(--kf-shadow-2) animate-in fade-in-0 duration-(--kf-dur-base) ease-(--kf-ease-out) sm:max-w-xl';

	// What the open context menu acts on: the whole selection when the node it
	// was asked on is part of it (the editor selects the node first when not),
	// read from the displayed document so a label never lags the canvas.
	const nodeMenuTargets = $derived.by(() => {
		if (!nodeMenu) return [];
		const pinned = pinnedNames(displayed);
		const targets = [];
		for (const id of menuTargetIDs(selectedNodeIDs, nodeMenu.nodeID)) {
			const node = (displayed.nodes ?? []).find((candidate) => candidate.id === id);
			if (!node) continue;
			const definition = resolveDefinition(node.type, node.typeVersion, definitions);
			targets.push({ id, annotation: Boolean(definition && isAnnotation(definition)), disabled: Boolean(node.disabled), pinned: pinned.has(node.name) });
		}
		return targets;
	});
	const nodeMenuEntries = $derived(nodeMenuItems(nodeMenuTargets, locked, canRunStep, nodeMenu !== null && nodeMenuTargets.length === 1 && wiresFrom(nodeMenu.nodeID).length > 0));
	/** The wires that can still be drawn out of a node, by the key its menu item carries. */
	function wiresFrom(nodeID: string) {
		return connectTargets(nodeID, draft.nodes ?? [], definitions, draft.connections ?? []).map((target) => ({ ...target, key: `${target.output.name}>${target.nodeID}` }));
	}
	const connectEntries = $derived.by(() => {
		if (!connectMenu || locked) return [];
		const targets = wiresFrom(connectMenu.nodeID);
		// An IF has two ways out; a step with one needs no word on which.
		const named = new Set(targets.map((target) => target.output.name)).size > 1;
		return targets.map((target) => ({ action: target.key, label: named ? `${portLabel(target.output)}: ${target.name}` : target.name }));
	});
	// A menu with nothing left to offer (its node was removed, or the canvas
	// locked under it) is not rendered, and must not stay "open": it would keep
	// every canvas shortcut switched off behind an invisible overlay.
	$effect(() => {
		if (nodeMenu && nodeMenuEntries.length === 0) closeNodeMenu({ restoreFocus: false });
	});
	const nodeMenuName = $derived(nodeMenuLabel(nodeMenuTargets, new Map((displayed.nodes ?? []).map((node) => [node.id, node.name]))));

	setCanvasActions({
		readOnly: () => locked,
		addFrom: (nodeID, port) => openPickerFrom(nodeID, port, null),
		addAttached: (nodeID, port, kind) => openPickerFrom(nodeID, port, kind),
		remove: (nodeID) => removeNode(nodeID),
		splice: (edgeID) => openPickerSplice(edgeID),
		removeEdge: (edgeID) => removeConnection(edgeID),
		rename: (nodeID) => startRename(nodeID),
		open: (nodeID) => openNode(nodeID),
		toggleDisabled: (nodeID) => {
			if (locked) return;
			const node = (draft.nodes ?? []).find((candidate) => candidate.id === nodeID);
			if (node) replaceDraft(setNodeDisabled(draft, nodeID, !node.disabled));
		},
		canRun: () => canRunStep,
		offersRun: () => !hideRun && !previewing,
		runStep: (nodeID) => void runStep(nodeID, 'inclusive'),
		isChatTarget: (nodeID) => showChat && chatTrigger?.id === nodeID,
		openChat: (opener) => openChat(opener ?? null),
		togglePinned: (nodeID) => togglePinned([nodeID]),
		editPinned: (nodeID) => openPinEditor(nodeID),
		isOnlyNodeSelected: () => selectedNodeIDs.length === 1,
		isSelectedAlone: (edgeID) => selectedNodeIDs.length === 0 && selectedEdgeIDs.length === 1 && selectedEdgeIDs[0] === edgeID,
		typeNote: (nodeID, content) => {
			noteTyped = !locked && (draft.nodes ?? []).find((node) => node.id === nodeID)?.parameters?.content !== content;
		},
		writeNote: (nodeID, content) => {
			noteTyped = false;
			if (locked || (draft.nodes ?? []).find((node) => node.id === nodeID)?.parameters?.content === content) return;
			replaceDraft(updateNodeProperty(draft, nodeID, 'parameters', 'content', content));
		},
		resize: (nodeID, width, height) => {
			if (locked) return;
			replaceDraft(updateNodeSize(draft, nodeID, width, height));
		}
	});

	// Opening the inspector takes a column from the canvas, and a node near the
	// right edge used to end up behind it with the view left where it was. Only
	// the selection and the panel are tracked, so a node dragged near an edge
	// is never chased. Behind an open node menu the pan waits (reveal-gate.ts).
	const reveals = createRevealGate((id) => void revealNode(id));
	$effect(() => {
		const id = selectedNodeID;
		if (showInspector && id) untrack(() => reveals.request(id));
	});

	// The inspector's entrance and exit (FEAT-zhdxc4 AC2). It slides in with
	// a fade over --kf-dur-panel on --kf-ease-out and leaves over
	// --kf-dur-exit on --kf-ease-in, as the node picker does; under reduced
	// motion app.css turns both into a short fade (data-motion). Its column
	// in the grid comes and goes with `showInspector` in one step, so the
	// canvas is resized once, never animated, and the reveal above pans the
	// view for the new width. While the panel leaves it is taken out of the
	// grid and laid over the canvas's right edge, inert and click-through,
	// showing the node it was showing: the selection may already be gone.
	// Closed because the node view opened or the window turned narrow, it
	// goes at once: something else takes its place there.
	const INSPECTOR_ENTER = 'animate-in fade-in-0 slide-in-from-right-4 duration-(--kf-dur-panel) ease-(--kf-ease-out)';
	const INSPECTOR_EXIT = 'animate-out fade-out-0 slide-out-to-right-4 duration-(--kf-dur-exit) ease-(--kf-ease-in) fill-mode-forwards';
	let inspectorShown = $state.raw<{ node: WorkflowNode; definition: Definition } | null>(null);
	let inspectorLeaving = $state(false);
	// When the panel came in, so a double click it slid under can be told from
	// one meant for it. Read in an event handler only.
	let inspectorSince = 0;
	// The panel's column, the canvas's new width and the reveal land in the
	// frame that opens it; the fields inside are built in the next one, while
	// the panel is still all but transparent. Together they were one frame of
	// 50 to 67 ms beside a 300-node canvas on CI. The reveal stays in the first:
	// a frame later, the narrower canvas had already dropped the tiles at its
	// right edge and had to mount them again (100 ms). Moving to another node, the
	// panel already open, swaps its fields at once as before.
	let inspectorFilled = $state(false);
	const inspectorOpen = $derived(inspectorShown !== null);
	$effect(() => {
		if (!inspectorOpen) {
			inspectorFilled = false;
			return;
		}
		return afterNextPaint(() => (inspectorFilled = true));
	});
	$effect.pre(() => {
		const node = showInspector ? selectedNode : null;
		const definition = showInspector ? selectedDefinition : null;
		const replaced = narrow.current || nodeViewOpen;
		untrack(() => {
			if (node && definition) {
				if (!inspectorShown || inspectorLeaving) inspectorSince = performance.now();
				inspectorShown = { node, definition };
				inspectorLeaving = false;
			} else if (inspectorShown) {
				if (replaced) inspectorShown = null;
				inspectorLeaving = !replaced;
			}
		});
	});
	$effect(() => {
		if (!inspectorLeaving || !inspectorRegion) return;
		return afterExit(inspectorRegion, () => {
			if (showInspector) return;
			inspectorShown = null;
			inspectorLeaving = false;
		});
	});

	// The first click of a double click on a node near the right edge brings
	// the panel in over that node, so the second one lands on the panel: it
	// selected the panel's text and the node view stayed shut.
	const DOUBLE_CLICK_MS = 500;
	let clickBelongsToNode = false;
	function pressOnInspector(event: MouseEvent) {
		clickBelongsToNode = event.detail === 2 && performance.now() - inspectorSince < DOUBLE_CLICK_MS;
		// It would select the word it landed on.
		if (clickBelongsToNode) event.preventDefault();
	}
	function finishDoubleClickOnNode() {
		if (clickBelongsToNode && inspectorShown) openNode(inspectorShown.node.id);
	}

	// A revision was drawn at whatever viewport the draft was left at, so a
	// one-node revision could sit under the history panel and the preview
	// looked blank until Fit View. The view is fitted, beside the panel, when a
	// preview starts, moves to another revision and ends. A plain variable on
	// purpose: the effect must not track its own write.
	let fittedPreview: string | null = null;
	$effect(() => {
		const key = preview?.versionID ?? null;
		if (key === fittedPreview) return;
		fittedPreview = key;
		void fitBesideHistory();
	});

	async function fitBesideHistory() {
		await tick();
		if (!flow || !canvasRegion) return;
		const canvas = canvasRegion.getBoundingClientRect();
		const panel = globalThis.document.querySelector('[data-history-panel]');
		await flow.fitView({ padding: fitPaddingBeside(canvas, panel ? panel.getBoundingClientRect().left : null), maxZoom: 1, duration: canvasDuration() });
	}

	// Strips come and go above the canvas (an issue list, a conflict, an
	// activation notice). The view moves by as much the other way, so the
	// nodes stay where they are on screen instead of jumping under the
	// pointer. A preview fits the view itself, so its own strip is left to it.
	let canvasTop: number | null = null;
	let canvasTopPreview: string | null = null;
	$effect(() => {
		void canvasHeight;
		if (!canvasRegion) return;
		const top = canvasRegion.getBoundingClientRect().top;
		const moved = canvasTop === null ? 0 : top - canvasTop;
		const shown = untrack(() => preview?.versionID ?? null);
		const refitted = shown !== canvasTopPreview;
		canvasTop = top;
		canvasTopPreview = shown;
		if (moved === 0 || refitted) return;
		untrack(() => {
			if (!flow) return;
			const view = flow.getViewport();
			void flow.setViewport({ ...view, y: view.y - moved });
		});
	});

	/** The node just added to a slot and the node that has the slot, which come into view together. */
	let revealedWith: { id: string; owner: string } | null = null;
	function nodeBox(id: string): Box | null {
		const node = (displayed.nodes ?? []).find((candidate) => candidate.id === id);
		if (!node) return null;
		const drawn = flow?.getInternalNode(id);
		const measured = drawn?.measured;
		// A tile with many ports reaches above its position (tall-tile.ts).
		const { x, y } = drawn?.internals?.positionAbsolute ?? node.position;
		return { x, y, width: measured?.width ?? TILE_CENTRE * 2, height: measured?.height ?? TILE_CENTRE * 2 };
	}

	/** How far what hangs off a node goes past its tile, in the graph's units: its name, and the + of its free outputs. */
	function reachOf(id: string, zoom: number): { right: number; below: number } {
		const reach = { right: 0, below: 0 };
		const tile = canvasRegion?.querySelector(`.svelte-flow__node[data-id="${CSS.escape(id)}"]`);
		if (!tile) return reach;
		const box = tile.getBoundingClientRect();
		for (const part of tile.querySelectorAll('[data-add-step], [data-node-name]')) {
			const { right, bottom } = part.getBoundingClientRect();
			reach.right = Math.max(reach.right, (right - box.right) / zoom);
			reach.below = Math.max(reach.below, (bottom - box.bottom) / zoom);
		}
		return reach;
	}

	/** Pans just enough of the view for the node to sit inside the visible canvas. */
	async function revealNode(id: string) {
		await tick();
		const own = nodeBox(id);
		if (!flow || !canvasRegion || !own || selectedNodeID !== id) return;
		const area = { width: canvasRegion.clientWidth, height: canvasRegion.clientHeight };
		if (revealedWith?.id !== id) revealedWith = null;
		const owner = revealedWith ? nodeBox(revealedWith.owner) : null;
		const { zoom } = flow.getViewport();
		const next = viewportRevealing(owner ? boxAround(own, owner, { zoom, area }) : boxReaching(own, reachOf(id, zoom), { zoom, area }), flow.getViewport(), area);
		// A large canvas jumps: an animated pan there mounts tiles and lays the
		// canvas out on every frame, beside the inspector's own entrance.
		if (next) await flow.setViewport(next, { duration: revealDuration(displayed.nodes?.length ?? 0) });
	}

	const zooming = zoomUnderWay();
	/** Zooms about the middle of the canvas, for the keyboard. */
	function zoomTo(zoom: number) {
		const duration = canvasDuration();
		zooming.started(duration, () => void flow?.setZoom(zoom));
		void flow?.setZoom(zoom, { duration });
	}

	/** Brings the step the keyboard goes to into view, off the minimap too. One that is not drawn yet is jumped to, so that it can take the focus. */
	async function revealStop(id: string, drawn: boolean) {
		const own = nodeBox(id);
		if (!flow || !canvasRegion || !own) return;
		zooming.end();
		const view = flow.getViewport();
		const { zoom } = view;
		const area = { width: canvasRegion.clientWidth, height: canvasRegion.clientHeight };
		const box = boxReaching(own, drawn ? reachOf(id, zoom) : { right: 48, below: 36 }, { zoom, area });
		const next = viewportRevealing(box, view, area) ?? (minimapShown ? viewportClearOfMinimap(own, view, area) : null);
		if (!next) return;
		const inSight = own.x * zoom + view.x < area.width && (own.x + own.width) * zoom + view.x > 0 && own.y * zoom + view.y < area.height && (own.y + own.height) * zoom + view.y > 0;
		await flow.setViewport(next, { duration: drawn && inSight ? revealDuration(displayed.nodes?.length ?? 0) : 0 });
	}

	/** Tab through every step in the order of the flow, drawn or not (keyboard-walk.ts). */
	const walk = createCanvasWalk({
		region: () => canvasRegion,
		stops: () => flowOrder(displayed, new Set(nodes.filter((node) => isAnnotation(node.data.definition)).map((node) => node.id))),
		reveal: revealStop,
		sourceOf: (id) => (displayed.connections ?? []).find((connection) => connection.id === id)?.source.nodeId ?? null,
		selected: () => (selectedNodeIDs.length === 1 ? selectedNodeIDs[0]! : null)
	});

	// Ctrl/Cmd + wheel zoom at ×1.25 per 100 px of wheel travel (FEAT-zhdxc4
	// AC3). Svelte Flow hands a held zoom key to d3-zoom, whose wheel step is
	// ×4 per notch with Ctrl on a Mac and cannot be configured, so the editor
	// takes those events first (capture phase, on the region around the
	// flow) and zooms about the pointer itself. A trackpad pinch also arrives
	// as a wheel event with ctrlKey set, but with no key held: those, and
	// anything over a `nowheel` element or outside the flow's pane, are left
	// to Svelte Flow as before.
	$effect(() => {
		const region = canvasRegion;
		if (!region) return;
		let controlHeld = false;
		// Any key event says whether Control is down, so a keyup the window
		// never saw (focus was elsewhere) does not leave it stuck.
		const track = (event: KeyboardEvent) => {
			controlHeld = event.key === 'Control' ? event.type === 'keydown' : event.ctrlKey;
		};
		const release = () => (controlHeld = false);
		const onWheel = (event: WheelEvent) => {
			if (!flow || !(event.metaKey || (event.ctrlKey && controlHeld))) return;
			const target = event.target instanceof Element ? event.target : null;
			const pane = target?.closest<HTMLElement>('.svelte-flow__zoom');
			if (!pane || target?.closest('.nowheel')) return;
			event.preventDefault();
			event.stopPropagation();
			const rect = pane.getBoundingClientRect();
			const current = flow.getViewport();
			const next = wheelZoomViewport(
				current,
				{ deltaY: event.deltaY, deltaMode: event.deltaMode, point: { x: event.clientX - rect.left, y: event.clientY - rect.top }, pageHeight: rect.height },
				{ min: MIN_ZOOM, max: MAX_ZOOM }
			);
			if (next !== current) void flow.setViewport(next);
		};
		region.addEventListener('wheel', onWheel, { capture: true, passive: false });
		globalThis.addEventListener('keydown', track, true);
		globalThis.addEventListener('keyup', track, true);
		globalThis.addEventListener('blur', release);
		return () => {
			region.removeEventListener('wheel', onWheel, { capture: true });
			globalThis.removeEventListener('keydown', track, true);
			globalThis.removeEventListener('keyup', track, true);
			globalThis.removeEventListener('blur', release);
		};
	});

	$effect(() => {
		if (propertyPanelOpen && narrow.current && !wasPropertyPanelOpen) {
			propertyReturnFocus = globalThis.document.activeElement instanceof HTMLElement ? globalThis.document.activeElement : null;
			void tick().then(() => propertyCloseButton?.focus());
		}
		wasPropertyPanelOpen = propertyPanelOpen;
	});

	/**
	 * The one place the canonical document becomes canvas data.
	 *
	 * Every mutation used to run this twice — once while replacing the draft and
	 * once here — which is what made typing cost a full rebuild per keystroke.
	 * The document is the input; this is its only projection.
	 */
	$effect(projectDocument);
	function projectDocument() {
		const source = displayed;
		const catalogue = definitions;
		const validation = canvasIssues;
		// Reconciled against what Svelte Flow holds, not rebuilt: a keystroke
		// replaces one node in the draft, and handing Flow 300 fresh objects
		// made it re-adopt and re-measure every tile (BUG-pzkpfr). The held
		// arrays and the selection are read untracked — the arrays are this
		// effect's own output, and selecting is the canvas's own business
		// (selectOnCanvas writes the flags directly).
		untrack(() => {
			const next = reconcileCanvas({ nodes, edges }, source, catalogue, validation, {
				nodeIDs: new Set(selectedNodeIDs),
				edgeIDs: new Set(selectedEdgeIDs)
			});
			if (next.nodes !== nodes) nodes = next.nodes;
			if (next.edges !== edges) edges = next.edges;
		});
	}

	/**
	 * Puts focus somewhere that still exists after a mutation.
	 *
	 * Adding and deleting both destroy the control that started them — the `+`
	 * stub disappears once its port is connected, and a delete unmounts the
	 * toolbar and the inspector. Restoring focus to a detached element silently
	 * drops the caret on `<body>`, so every mutation names a survivor instead.
	 */
	function restoreFocus(preferred?: HTMLElement | null) {
		void tick().then(() => {
			if (preferred?.isConnected) {
				preferred.focus();
				return;
			}
			canvasRegion?.focus();
		});
	}

	/** Focus on the panel of the node just opened. The panel may only be coming in with it, so it is looked up once it has. */
	function focusInspector() {
		void tick().then(() => (inspectorRegion?.isConnected ? inspectorRegion : canvasRegion)?.focus());
	}

	/**
	 * Swaps in a new draft and records the one it replaced.
	 *
	 * `key` names the control being edited when the change is one step of a run
	 * of them — typing in a field — so undo lands on the state before the first
	 * keystroke instead of the state before the last. Everything else is its own
	 * step.
	 */
	function replaceDraft(next: Document, options: { key?: string } = {}) {
		if (next === draft) return;
		undoStack = recordHistory(undoStack, draft, { key: options.key ?? null });
		draft = next;
	}

	/** Renames the draft; the name saves with the rest of the document. */
	function renameDraft(raw: string): RenameProblem | null {
		if (locked) return null;
		const result = renameWorkflow(draft, raw);
		if ('problem' in result) return result.problem;
		replaceDraft(result.document);
		return null;
	}

	/** Writes the settings dialog's form into the draft's `settings`. */
	function applyDraftSettings(form: WorkflowSettingsForm): SettingsProblem | null {
		if (locked) return null;
		const result = applySettingsForm(draft, form);
		if ('problem' in result) return result.problem;
		replaceDraft(result.document);
		return null;
	}

	function initialDraft(): Document {
		return cloneWorkflowDocument(document);
	}

	/** Nothing to continue: no node yet, or only notes. A workflow starts with its trigger, however the picker is opened. */
	const noSteps = $derived(
		(displayed.nodes ?? []).every((node) => {
			const definition = resolveDefinition(node.type, node.typeVersion, definitions);
			return definition !== null && isAnnotation(definition);
		})
	);

	function openPicker(onlyTriggers = false) {
		pendingSource = null;
		pendingKind = null;
		pendingSplice = null;
		pendingReplace = null;
		pendingPosition = null;
		triggersOnly = onlyTriggers;
		pickerOpen = true;
	}

	/**
	 * Tab, N and the toolbar's Add step. With exactly one step selected the
	 * new node continues it: wired to its first main output and placed after
	 * it, which is how a chain is built from the keyboard. With nothing to
	 * continue from (no selection, several nodes, a sticky note, a sub-node
	 * with no main output) the picker offers every node and the choice lands
	 * in a free spot.
	 */
	function openPickerForSelection() {
		const node = selectedNodeIDs.length === 1 ? (draft.nodes ?? []).find((candidate) => candidate.id === selectedNodeIDs[0]) : undefined;
		const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : null;
		const output = node && definition ? resolvedPorts(node, definition).outputs.find((port) => port.kind === 'main') : undefined;
		if (node && output) openPickerFrom(node.id, output.name, null);
		else openPicker(noSteps);
	}

	function openPickerFrom(nodeID: string, port: string, kind: string | null) {
		if (locked) return;
		pendingSource = { nodeID, port };
		pendingKind = kind;
		pendingSplice = null;
		pendingReplace = null;
		pendingPosition = null;
		triggersOnly = false;
		pickerOpen = true;
	}

	/** Adds a step between the two nodes a connection already joins. */
	function openPickerSplice(edgeID: string) {
		if (locked) return;
		const connection = (draft.connections ?? []).find((candidate) => candidate.id === edgeID);
		if (!connection) return;
		pendingSplice = edgeID;
		pendingReplace = null;
		pendingSource = { nodeID: connection.source.nodeId, port: connection.source.port };
		pendingKind = null;
		pendingPosition = null;
		triggersOnly = false;
		pickerOpen = true;
	}

	/** Opens the picker to choose what takes an import placeholder's place. */
	function openPickerForReplace(nodeID: string) {
		if (locked) return;
		pendingSource = null;
		pendingKind = null;
		pendingSplice = null;
		pendingPosition = null;
		pendingReplace = nodeID;
		triggersOnly = false;
		pickerOpen = true;
	}

	/**
	 * Puts the picked node where the placeholder stood, with its name and the
	 * wires it has a port for, as one undoable edit, and says how many wires
	 * it could not keep.
	 */
	function replaceWith(nodeID: string, definition: Definition) {
		const result = replaceNode(draft, nodeID, definition, definitions);
		if (!result) return;
		const name = (result.document.nodes ?? []).find((node) => node.id === result.nodeID)?.name ?? '';
		selectFromEditor([result.nodeID]);
		selectedNodeIDs = [result.nodeID];
		selectedNodeID = result.nodeID;
		selectedEdgeIDs = [];
		replaceDraft(result.document);
		propertyPanelOpen = true;
		canvasMessage =
			result.dropped > 0
				? m.editor_replaced_dropped({ type: definition.displayName, count: result.dropped })
				: m.editor_replaced({ type: definition.displayName, name });
		focusInspector();
		void revealNode(result.nodeID);
	}

	/**
	 * A wire dropped on empty canvas opens the picker.
	 *
	 * Releasing a connection in mid-air is how an n8n user chains the next step;
	 * it used to do nothing at all, so the wire had to be dragged onto a handle
	 * that did not exist yet.
	 */
	function onConnectEnd(event: MouseEvent | TouchEvent, connectionState: { isValid?: boolean | null }) {
		if (locked || !flow) return;
		// Ending on a handle that takes the wire is a connection that already
		// exists. One that does not (the output of the tile it was dropped on,
		// which is within reach of a third of the tile) is a drop like any other.
		if (connectionState.isValid) return;
		const point = 'changedTouches' in event ? event.changedTouches[0] : event;
		if (!point) return;
		const source = connectSource;
		connectSource = null;
		if (!source) return;
		// Dropped on a node rather than on one of its ports: that node is meant,
		// and its first port that fits takes the wire. A note is not a step, so
		// over one the drop is a drop on the canvas.
		const under = globalThis.document.elementFromPoint(point.clientX, point.clientY)?.closest<HTMLElement>('.svelte-flow__node')?.dataset.id;
		const node = under ? (draft.nodes ?? []).find((candidate) => candidate.id === under) : undefined;
		const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : undefined;
		if (node && !(definition && isAnnotation(definition))) {
			const others = (draft.connections ?? []).filter((connection) => connection.id !== movedEdge);
			const connection = connectionToNode(source, node.id, draft.nodes ?? [], definitions, others);
			if (connection && movedEdge) moveConnection(movedEdge, connection);
			else if (connection) onConnect(connection as FlowConnection);
			return;
		}
		// The end of a wire let go over nothing stays where it was.
		if (movedEdge) return;
		const position = flow.screenToFlowPosition({ x: point.clientX, y: point.clientY });
		pendingSource = source;
		pendingKind = null;
		pendingSplice = null;
		pendingReplace = null;
		pendingPosition = position;
		triggersOnly = false;
		pickerOpen = true;
	}

	function addNode(definition: CatalogEntry) {
		if (locked) return;
		if (pendingReplace) {
			const target = pendingReplace;
			pendingReplace = null;
			replaceWith(target, definition);
			return;
		}
		const existing = draft.nodes ?? [];
		const occupied = existing.map(occupiedBy);
		const from = pendingSource;
		const source = from ? existing.find((candidate) => candidate.id === from.nodeID) : undefined;
		const dropped = pendingPosition;
		// A store picked for its role in a slot arrives in the mode that plays it,
		// so the ports below resolve, and wire, as that mode's (FEAT-q80xe3).
		const node = withVariant(createWorkflowNode(
			definition,
			dropped
				? { x: Math.round(dropped.x - TILE_CENTRE), y: Math.round(dropped.y - TILE_CENTRE) }
				: source && pendingKind
					? // A model, a memory or a tool fills a slot on the bottom of its
						// consumer, so it goes under it rather than a column along.
						positionBelow(source.position, occupied)
					: source
						? positionAfter(
								source.position,
								occupied,
								// A labelled source (IF, Switch) carries its output names to
								// the right of the tile; the ordinary column lands inside them.
								columnAfter(flow?.getInternalNode(source.id)?.measured?.width ?? 0, mainOutputCount(source, definitions))
							)
						: viewportPlacement(existing, isAnnotation(definition)),
			undefined,
			existing.map((candidate) => candidate.name)
		), definition);
		// The picker's own list, which in an embedded editor is what the host
		// granted this session, so nothing outside it can be attached here.
		const only = onlyFittingCredential(definition, node.parameters, pickerCredentials);
		if (only) node.credentials = { [only.type]: only.id };

		const nextNodes = [...existing, node];
		const ports = resolvedPorts(node, definition);
		let connections = draft.connections ?? [];
		// Splicing keeps the wire it interrupts: the graph becomes
		// source → new step → the node the wire used to reach.
		const interrupted = pendingSplice ? connections.find((connection) => connection.id === pendingSplice) : undefined;
		if (interrupted) connections = connections.filter((connection) => connection.id !== interrupted.id);
		if (from) {
			// Built through the same validator a dragged connection uses, so a step
			// added from a port can never produce an edge the canvas would refuse.
			// From a slot the new node is the provider, so the wire runs from it.
			const connection = connectionForPickedNode({ id: node.id, ports }, from, pendingKind, nextNodes, definitions, connections);
			if (connection) connections = [...connections, connection];
		}
		if (interrupted) {
			const output = ports.outputs.find((port) => port.kind === interrupted.kind);
			const connection = output
				? connectionFromCanvas(
						{ source: node.id, sourceHandle: output.name, target: interrupted.target.nodeId, targetHandle: interrupted.target.port },
						nextNodes,
						definitions,
						connections
					)
				: null;
			if (connection) connections = [...connections, connection];
		}

		const pendingFor = pendingKind;
		pendingSource = null;
		pendingKind = null;
		pendingSplice = null;
		pendingReplace = null;
		pendingPosition = null;
		// The canvas still holds the node the step was added from as selected,
		// and reports it once more after this write. Announcing the new
		// selection first is what stops that stale report taking it back, which
		// left the inspector on the source node (UXE-6).
		selectFromEditor([node.id]);
		selectedNodeIDs = [node.id];
		selectedNodeID = node.id;
		selectedEdgeIDs = [];
		// A model, a memory or a tool comes into view with the node it was added
		// to: that one's next empty slot is where the user goes from here.
		revealedWith = source && pendingFor ? { id: node.id, owner: source.id } : null;
		const added = { ...draft, nodes: nextNodes, connections };
		replaceDraft(node.type === 'kilasflow.schedule' ? withReaderZone(added) : added);
		propertyPanelOpen = true;
		// The inspector for the new node is the natural next stop, and on a wide
		// screen nothing else moves focus there.
		focusInspector();
		// Selecting the node is what brings it into view: the reveal effect pans
		// just far enough for it to sit inside the canvas beside the inspector,
		// and leaves the view alone when it is already there. It is asked again
		// here because that effect only runs when the selection changes while the
		// inspector is shown, and on a narrow screen there is no inspector column.
		void revealNode(node.id);
	}

	function syncCanvas() {
		if (locked) return;
		replaceDraft(documentFromFlow(draft, nodes, edges));
	}

	/**
	 * Svelte Flow moves the selected nodes with the arrow keys and tells nobody: a move ends as its key comes up.
	 * The key is a selected node's, or that of the box drawn around several, which takes the focus.
	 */
	function onCanvasKeyup(event: KeyboardEvent) {
		if (!event.key.startsWith('Arrow') || !(event.target instanceof Element) || !canvasRegion?.contains(event.target) || !event.target.matches('.svelte-flow__node.selected, .svelte-flow__selection-wrapper')) return;
		syncCanvas();
	}

	/** Where a drag out of a handle started, for the drop-on-empty-canvas path. */
	let connectSource: { nodeID: string; port: string; type: 'source' | 'target' } | null = null;
	/** The wire one end of which is being dragged, while it is. */
	let movedEdge: string | null = null;

	function onConnectStart(_event: unknown, params: { nodeId: string | null; handleId: string | null; handleType?: string | null }) {
		connectSource = params.nodeId && params.handleId ? { nodeID: params.nodeId, port: params.handleId, type: params.handleType === 'target' ? 'target' : 'source' } : null;
	}

	function onConnect(connection: FlowConnection) {
		if (locked) return;
		const next = connectionFromCanvas(connection, draft.nodes ?? [], definitions, draft.connections ?? []);
		if (!next) return;
		replaceDraft({ ...draft, connections: [...(draft.connections ?? []), next] });
	}

	/** Moves one end of a wire, as one edit; the wire keeps its id and its place among the others. */
	function moveConnection(edgeID: string, connection: { source?: string | null; sourceHandle?: string | null; target?: string | null; targetHandle?: string | null }) {
		if (locked) return;
		const held = draft.connections ?? [];
		const before = held.find((candidate) => candidate.id === edgeID);
		const next = connectionFromCanvas(
			connection,
			draft.nodes ?? [],
			definitions,
			held.filter((candidate) => candidate.id !== edgeID),
			() => edgeID
		);
		if (!before || !next) return;
		// Let go on the port it came from.
		if (before.source.nodeId === next.source.nodeId && before.source.port === next.source.port && before.target.nodeId === next.target.nodeId && before.target.port === next.target.port) return;
		replaceDraft({ ...draft, connections: held.map((candidate) => (candidate.id === edgeID ? next : candidate)) });
	}

	/**
	 * Whether two selections name the same nodes.
	 *
	 * Order-insensitive: Flow is free to report the same selection in another
	 * order, and treating that as a new selection is what closed the loop this
	 * comparison exists to break.
	 */
	function sameSelection(left: readonly string[], right: readonly string[]): boolean {
		if (left.length !== right.length) return false;
		const held = new Set(left);
		return right.every((id) => held.has(id));
	}

	/**
	 * Adopts the selection the canvas reported.
	 *
	 * Flow answers a replaced `nodes` array with a selection event of its own,
	 * so assigning a fresh array on every event made the projection effect
	 * re-run on the output of its previous run: projection → selection event →
	 * fresh array → projection. That flush never drained, so every write queued
	 * behind it — the import report among them — never reached the DOM, and
	 * Svelte aborted the page with `effect_update_depth_exceeded` (BUG-j7rtv3).
	 * A selection equal to the one already held is therefore not written at
	 * all: the state is replaced only when what it holds really changed.
	 */
	function onSelectionChange(selection: { nodes: EditorFlowNode[]; edges: EditorFlowEdge[] }) {
		// Svelte Flow calls this from inside its own selection effect. Read
		// tracked, the editor's selection became a dependency of that effect,
		// so every selection the editor made (Cmd+A, an issue click) re-ran it
		// with the canvas's stale selection and wiped the new one (UXE-7).
		untrack(() => adoptSelection(selection));
	}

	function adoptSelection({ nodes: selectedNodes, edges: selectedEdges }: { nodes: EditorFlowNode[]; edges: EditorFlowEdge[] }) {
		// Every selected node is kept, not just the first: collapsing a group
		// drag to one node made a following Delete remove only that one.
		const ids = selectedNodes.map((node) => node.id);
		// A selection this editor set itself reaches the canvas one projection
		// later, and Svelte Flow may report the array from before it in between.
		// Adopting that stale report is what made clicking an issue select its
		// node and immediately deselect it again.
		if (pendingSelection) {
			if (!sameSelection(ids, pendingSelection)) return;
			pendingSelection = null;
		}
		if (!sameSelection(ids, selectedNodeIDs)) selectedNodeIDs = ids;
		// The primary selection is the held array's first, not the reported
		// one's: while the set is unchanged, the held order is what the state
		// above still describes.
		selectedNodeID = selectedNodeIDs[0] ?? null;
		const edgeIDs = selectedEdges.map((edge) => edge.id);
		if (!sameSelection(edgeIDs, selectedEdgeIDs)) selectedEdgeIDs = edgeIDs;
		propertyPanelOpen = selectedNodes.length > 0;
	}

	/**
	 * Selects on the canvas from the editor's side: the held state and Svelte
	 * Flow's `selected` flags together, so the two cannot disagree and the
	 * canvas's own Delete removes exactly what the editor selected.
	 */
	function selectOnCanvas(nodeIDs: string[], edgeIDs: string[] = []) {
		selectFromEditor(nodeIDs);
		selectedNodeIDs = nodeIDs;
		selectedNodeID = nodeIDs[0] ?? null;
		selectedEdgeIDs = edgeIDs;
		const nodeSet = new Set(nodeIDs);
		const edgeSet = new Set(edgeIDs);
		nodes = nodes.map((node) => (Boolean(node.selected) === nodeSet.has(node.id) ? node : { ...node, selected: nodeSet.has(node.id) }));
		edges = edges.map((edge) => (Boolean(edge.selected) === edgeSet.has(edge.id) ? edge : { ...edge, selected: edgeSet.has(edge.id) }));
	}

	function selectAll() {
		selectOnCanvas(
			(displayed.nodes ?? []).map((node) => node.id),
			(displayed.connections ?? []).map((connection) => connection.id)
		);
		propertyPanelOpen = selectedNodeIDs.length > 0;
	}

	/** A double click opens the node, the way it opens n8n's NDV; F2 renames. */
	/** Selects a node and opens it. `view` is false for opens that come from
	 * somewhere other than the canvas (a chat issue, a host's focusNode), which
	 * keep the side inspector so the place they came from stays in sight. */
	function openNode(nodeID: string, { view = true }: { view?: boolean } = {}) {
		selectOnCanvas([nodeID]);
		propertyPanelOpen = true;
		// On a narrow screen the properties dialog is already the whole view.
		if (view && !narrow.current) nodeViewOpen = true;
	}

	// The node view follows the selection: a node deleted under it, or one
	// with no catalogue entry, closes it.
	$effect(() => {
		if (nodeViewOpen && (!selectedNode || !selectedDefinition || narrow.current)) nodeViewOpen = false;
	});

	/** Drops ids that no longer exist, after an undo or a delete. */
	function forgetMissingSelection() {
		const present = new Set((draft.nodes ?? []).map((node) => node.id));
		const kept = selectedNodeIDs.filter((id) => present.has(id));
		if (kept.length !== selectedNodeIDs.length) {
			selectedNodeIDs = kept;
			selectedNodeID = kept[0] ?? null;
			propertyPanelOpen = kept.length > 0;
		}
	}

	/**
	 * Writes a removal as one draft, so it is one undo step, and says which
	 * nodes were joined across the gap: the new wire is easy to miss, and a
	 * screen reader would not learn of it at all.
	 */
	function commitRemoval(base: Document, nodeIDs: readonly string[]) {
		const { document: next, bridged } = removeNodesReconnecting(base, nodeIDs, definitions);
		replaceDraft(next);
		const names = new Map((next.nodes ?? []).map((node) => [node.id, node.name]));
		if (bridged.length === 0) return;
		canvasMessage = bridged.map((connection) => m.editor_reconnected({ source: names.get(connection.source.nodeId) ?? '', target: names.get(connection.target.nodeId) ?? '' })).join(' ');
	}

	function removeNode(nodeID: string) {
		if (locked) return;
		commitRemoval(draft, [nodeID]);
		if (selectedNodeID === nodeID) {
			selectedNodeID = null;
			selectedNodeIDs = selectedNodeIDs.filter((id) => id !== nodeID);
			propertyPanelOpen = false;
		}
		restoreFocus();
	}

	/** Removes nodes and every connection that touches them, as one undo step. */
	function removeNodes(nodeIDs: readonly string[]) {
		if (locked || nodeIDs.length === 0) return;
		const gone = new Set(nodeIDs);
		commitRemoval(draft, nodeIDs);
		selectedNodeIDs = selectedNodeIDs.filter((id) => !gone.has(id));
		selectedNodeID = selectedNodeIDs[0] ?? null;
		propertyPanelOpen = selectedNodeIDs.length > 0;
		restoreFocus();
	}

	/** n8n's Cmd+X: the selection goes to the clipboard and off the canvas. */
	async function cutSelection() {
		const ids = [...selectedNodeIDs];
		if (!(await copySelectionToClipboard())) return;
		// The removal may add its own notice (two nodes joined across the gap);
		// it follows the one that says what was copied instead of replacing it.
		const copied = canvasMessage;
		removeNodes(ids);
		if (copied && canvasMessage !== copied) canvasMessage = `${copied} ${canvasMessage}`;
	}

	/** n8n's D. Sticky notes take no part in a run, so there is nothing to disable. */
	function toggleSelectionDisabled() {
		const steps = selectedNodeIDs.filter((id) => {
			const node = (draft.nodes ?? []).find((candidate) => candidate.id === id);
			const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : undefined;
			return node !== undefined && !(definition && isAnnotation(definition));
		});
		if (steps.length === 0) return false;
		replaceDraft(toggleNodesDisabled(draft, steps));
		return true;
	}

	/** n8n's P. Sticky notes take no part in a run, so there is nothing to pin. */
	function toggleSelectionPinned() {
		const steps = selectedNodeIDs.filter((id) => {
			const node = (draft.nodes ?? []).find((candidate) => candidate.id === id);
			const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : undefined;
			return node !== undefined && !(definition && isAnnotation(definition));
		});
		if (steps.length === 0) return false;
		togglePinned(steps);
		return true;
	}

	/**
	 * Pins or unpins `nodeIDs`: the one rule behind the P key, the context
	 * menu and the node toolbar (FEAT-70j6dn).
	 *
	 * Unpins when every one of them is pinned. Otherwise each unpinned node is
	 * pinned with its output from the last run on this canvas. A node with no
	 * such output is never pinned empty behind the user's back: a single node
	 * opens the pinned-data editor so the items can be typed, and in a larger
	 * selection it is left alone and counted in a notice.
	 */
	function togglePinned(nodeIDs: readonly string[]) {
		if (locked) return;
		const pinned = pinnedNames(draft);
		const nodes = (draft.nodes ?? []).filter((node) => nodeIDs.includes(node.id));
		if (nodes.length === 0) return;
		if (nodes.every((node) => pinned.has(node.name))) {
			replaceDraft(setPinnedData(draft, new Map(nodes.map((node) => [node.id, null]))));
			return;
		}
		const pins = new Map<string, Item[]>();
		const without: string[] = [];
		for (const node of nodes) {
			if (pinned.has(node.name)) continue;
			const output = lastOutput(node.id);
			if (output.items) pins.set(node.id, output.items);
			else without.push(node.id);
		}
		if (pins.size > 0) replaceDraft(setPinnedData(draft, pins));
		if (without.length === 0) return;
		if (nodes.length === 1) openPinEditor(without[0]);
		else toast.message(m.editor_pinned_skipped({ count: without.length }));
	}

	/** What pinning this node from the last run would pin. */
	function lastOutput(nodeID: string) {
		return pinnableOutput(preferredNodeRun(lastRunGroups.get(nodeID) ?? []));
	}

	/**
	 * Opens the pinned-data editor on a node: on its pin when it has one, else
	 * on its output from the last run, else empty with the reason said.
	 */
	function openPinEditor(nodeID: string) {
		if (locked) return;
		const node = (draft.nodes ?? []).find((candidate) => candidate.id === nodeID);
		if (!node) return;
		const existing = draft.pinData?.[node.name];
		if (existing) {
			pinEditor = { nodeID, name: node.name, items: existing, pinned: true, note: null };
			return;
		}
		const output = lastOutput(nodeID);
		const note =
			output.blocked === 'binary'
				? m.editor_pinned_binary_output()
				: output.blocked === 'too-large'
					? m.editor_pinned_large_output({ limit: pinnedDataLimitLabel() })
					: output.blocked === 'redacted'
						? m.editor_pinned_redacted_output()
					: output.blocked === 'none'
						? m.editor_pinned_no_output()
						: null;
		pinEditor = { nodeID, name: node.name, items: output.items ?? [], pinned: false, note };
	}

	function savePinEditor(items: Item[] | null) {
		const editing = pinEditor;
		pinEditor = null;
		if (!editing || locked) return;
		replaceDraft(setPinnedData(draft, new Map([[editing.nodeID, items]])));
	}

	/** Disables or enables the node open in the inspector, from its Settings tab. */
	function setSelectedDisabled(disabled: boolean) {
		if (locked || !selectedNode) return;
		replaceDraft(setNodeDisabled(draft, selectedNode.id, disabled));
	}

	/** Writes the open node's note, from its Settings tab. One history step per field, however many keystrokes. */
	function updateSelectedNote(patch: Partial<NodeNote>) {
		if (locked || !selectedNode) return;
		const field = patch.text !== undefined ? 'text' : 'inFlow';
		replaceDraft(setNodeNote(draft, selectedNode.id, patch), { key: `${selectedNode.id}:note:${field}` });
	}

	/**
	 * Opens the node context menu at a point (client coordinates).
	 *
	 * A node outside the selection is selected first, so the menu and the
	 * selection cannot disagree and every action — which acts on the selection,
	 * as its shortcut does — reaches the node the user pointed at.
	 */
	function showNodeMenu(nodeID: string, clientX: number, clientY: number, returnFocus: HTMLElement | null) {
		if (!canvasRegion) return;
		// Held before the selection changes: selecting is what asks for the pan.
		reveals.hold();
		if (!selectedNodeIDs.includes(nodeID)) selectOnCanvas([nodeID]);
		const region = canvasRegion.getBoundingClientRect();
		nodeMenu = { nodeID, at: { x: clientX - region.left, y: clientY - region.top }, returnFocus };
	}

	function onNodeContextMenu({ node, event }: { node: EditorFlowNode; event: MouseEvent }) {
		// The browser's own menu would open over this one.
		event.preventDefault();
		if (renameTarget) return;
		const element = event.target instanceof Element ? event.target.closest<HTMLElement>('.svelte-flow__node') : null;
		showNodeMenu(node.id, event.clientX, event.clientY, element);
	}

	/**
	 * Shift+F10 or the context-menu key on a focused node: the same menu,
	 * placed at the node's bottom-left corner since there is no pointer.
	 */
	function openNodeMenuFromKey(event: KeyboardEvent): boolean {
		const element = event.target instanceof Element ? event.target.closest<HTMLElement>('.svelte-flow__node') : null;
		const nodeID = element?.dataset.id;
		if (!element || !nodeID || !editorSection?.contains(element)) return false;
		const box = element.getBoundingClientRect();
		showNodeMenu(nodeID, box.left, box.bottom, element);
		return true;
	}

	/** The box around a selection of several: its menu acts on all of them. */
	function onSelectionContextMenu({ nodes: picked, event }: { nodes: EditorFlowNode[]; event: MouseEvent }) {
		event.preventDefault();
		if (renameTarget || picked.length === 0) return;
		showNodeMenu(picked[0].id, event.clientX, event.clientY, null);
	}

	/** Opens the menu of the empty canvas, or of the wire that was right-clicked. */
	function showCanvasMenu(event: MouseEvent, edgeID: string | null) {
		event.preventDefault();
		if (!canvasRegion || renameTarget) return;
		if (edgeID) selectOnCanvas([], [edgeID]);
		if ((edgeID ? wireMenuItems(locked) : paneMenuItems(locked, (displayed.nodes?.length ?? 0) === 0)).length === 0) return;
		const region = canvasRegion.getBoundingClientRect();
		canvasMenu = {
			edgeID,
			at: { x: event.clientX - region.left, y: event.clientY - region.top },
			flowAt: flow?.screenToFlowPosition({ x: event.clientX, y: event.clientY }) ?? null,
			returnFocus: canvasRegion
		};
	}

	function closeCanvasMenu({ restoreFocus: restore }: { restoreFocus: boolean }) {
		const menu = canvasMenu;
		canvasMenu = null;
		if (restore && menu) restoreFocus(menu.returnFocus);
	}

	function runPaneMenuAction(action: PaneMenuAction) {
		const at = canvasMenu?.flowAt ?? null;
		canvasMenu = null;
		restoreFocus(canvasRegion);
		switch (action) {
			case 'add-step':
				openPicker(noSteps);
				// The step lands where the menu was asked for.
				pendingPosition = at;
				break;
			case 'add-sticky':
				addSticky(at);
				break;
			case 'paste':
				void pasteFromClipboard();
				break;
			case 'select-all':
				selectAll();
				break;
			case 'tidy':
				tidyUp();
				break;
			case 'fit-view':
				performShortcut('fit-view');
				break;
		}
	}

	function runWireMenuAction(action: WireMenuAction) {
		const edgeID = canvasMenu?.edgeID;
		canvasMenu = null;
		if (!edgeID) return;
		if (action === 'insert-step') openPickerSplice(edgeID);
		else {
			selectedEdgeIDs = [];
			removeConnection(edgeID);
		}
	}

	function closeNodeMenu({ restoreFocus: restore, onCanvas = false }: { restoreFocus: boolean; onCanvas?: boolean }) {
		const menu = nodeMenu;
		nodeMenu = null;
		// The node comes into view now, unless the canvas itself is what the
		// user is pressing or moving: it must not slide away under them.
		reveals.release({ pay: !onCanvas });
		if (restore && menu) restoreFocus(menu.returnFocus);
	}

	function closeConnectMenu({ restoreFocus: restore }: { restoreFocus: boolean }) {
		const menu = connectMenu;
		connectMenu = null;
		if (restore && menu) restoreFocus(menu.returnFocus);
	}

	/** Draws the chosen wire, the same edit a drag from port to port makes. */
	function runConnectMenu(key: string) {
		const menu = connectMenu;
		if (!menu) return;
		const target = wiresFrom(menu.nodeID).find((candidate) => candidate.key === key);
		const from = (draft.nodes ?? []).find((node) => node.id === menu.nodeID);
		connectMenu = null;
		if (target && from) {
			onConnect(target.connection as FlowConnection);
			canvasMessage = m.editor_connected({ from: from.name, to: target.name });
		}
		restoreFocus(menu.returnFocus);
	}

	/** Runs the chosen item through the editor's own action for it. */
	function runNodeMenuAction(action: NodeMenuAction) {
		const menu = nodeMenu;
		if (!menu) return;
		const targets = menuTargetIDs(selectedNodeIDs, menu.nodeID);
		nodeMenu = null;
		reveals.release({ pay: true });
		switch (action) {
			case 'open':
				openNode(menu.nodeID);
				break;
			case 'rename':
				// The inline field takes focus itself.
				startRename(menu.nodeID);
				return;
			case 'duplicate':
				duplicateSelection();
				break;
			case 'connect':
				// The next menu opens where this one was and takes the focus.
				connectMenu = menu;
				return;
			case 'toggle-disabled':
				toggleSelectionDisabled();
				break;
			case 'toggle-pinned':
				toggleSelectionPinned();
				// With nothing to pin the pinned-data editor opened: it takes the focus.
				if (pinEditor) return;
				break;
			case 'edit-pinned':
				openPinEditor(menu.nodeID);
				return;
			case 'run-step':
				void runStep(menu.nodeID, 'inclusive');
				break;
			case 'run-previous':
				void runStep(menu.nodeID, 'exclusive');
				break;
			case 'copy':
				void copySelectionToClipboard();
				break;
			case 'delete':
				// Restores focus to the canvas itself, the node being gone.
				removeNodes(targets);
				return;
		}
		restoreFocus(menu.returnFocus);
	}

	/** n8n's Shift+S: a sticky note in the middle of the view, or at a point of the graph. */
	function addSticky(at: { x: number; y: number } | null = null): boolean {
		const sticky = definitions.find((definition) => isAnnotation(definition));
		if (!sticky) return false;
		pendingSource = null;
		pendingKind = null;
		pendingSplice = null;
		pendingReplace = null;
		pendingPosition = at;
		addNode(sticky);
		return true;
	}

	/** Only reachable for a connection: a node is deleted from its own toolbar. */
	function removeSelectedConnection() {
		if (locked || !selectedEdgeID) return;
		const edgeID = selectedEdgeID;
		selectedEdgeIDs = [];
		removeConnection(edgeID);
	}

	function removeConnection(edgeID: string) {
		if (locked) return;
		replaceDraft({ ...draft, connections: (draft.connections ?? []).filter((connection) => connection.id !== edgeID) });
		restoreFocus();
	}

	/**
	 * The canvas's own Delete. Svelte Flow has already taken the nodes and
	 * wires out of its arrays; what it removed is read back from them and
	 * applied to the draft through the same removal every other delete uses,
	 * so a node deleted from the keyboard closes its gap like one deleted from
	 * the toolbar or the menu.
	 */
	function onDelete() {
		if (!locked) {
			const keptNodes = new Set(nodes.map((node) => node.id));
			const keptEdges = new Set(edges.map((edge) => edge.id));
			const gone = (draft.nodes ?? []).filter((node) => !keptNodes.has(node.id)).map((node) => node.id);
			const goneSet = new Set(gone);
			// A wire the user selected and deleted along with a node is gone for
			// good: it is dropped first, so the gap it leaves is not bridged.
			const connections = (draft.connections ?? []).filter(
				(connection) => keptEdges.has(connection.id) || goneSet.has(connection.source.nodeId) || goneSet.has(connection.target.nodeId)
			);
			commitRemoval({ ...draft, connections }, gone);
		}
		selectedNodeID = null;
		selectedNodeIDs = [];
		selectedEdgeIDs = [];
		propertyPanelOpen = false;
		restoreFocus();
	}

	function updateProperty(scope: PropertyScope, key: string, value: unknown) {
		if (locked || !selectedNode) return;
		// One history step per field, however many keystrokes it took: undoing a
		// word should not need one press per letter.
		const historyKey = `${selectedNode.id}:${scope}:${key}`;
		const edited = updateNodeProperty(draft, selectedNode.id, scope, key, value);
		// A Switch rule or a category taken out or added renames the outputs after it.
		const { document: next, dropped } = scope === 'parameters' ? followRows(draft, edited, selectedNode.id, value) : { document: edited, dropped: [] };
		// An edit that moved wires is a step of its own, not one of a run of keystrokes.
		replaceDraft(next, next === edited ? { key: historyKey } : {});
		if (dropped.length > 0) sayRemoved(selectedNode.id, dropped);
		// A change can take a port away — a mode, a Switch rule, a Merge input, an
		// error output — and a wire to it could no longer be drawn, selected or
		// deleted. Once the edit has settled they are removed (BUG-qfp7rf).
		portSettler.schedule(selectedNode.id, historyKey);
	}

	/**
	 * Removes the connections a node's current configuration has no port for, in
	 * the history step of the edit that stranded them, and says what went.
	 *
	 * Run by the settler rather than on every keystroke, so a typed value that
	 * passes through a smaller port count does not cost the wires.
	 */
	function removeStrandedConnections(nodeID: string, historyKey: string) {
		if (locked) return;
		const stale = staleConnections(draft, nodeID, definitions);
		if (stale.length === 0) return;
		const gone = new Set(stale.map((connection) => connection.id));
		replaceDraft({ ...draft, connections: (draft.connections ?? []).filter((connection) => !gone.has(connection.id)) }, { key: historyKey });
		sayRemoved(nodeID, stale);
	}

	function sayRemoved(nodeID: string, wires: Connection[]) {
		const gone = new Set(wires.map((connection) => connection.id));
		selectedEdgeIDs = selectedEdgeIDs.filter((id) => !gone.has(id));
		canvasMessage = m.editor_connections_removed({
			count: wires.length,
			node: (draft.nodes ?? []).find((candidate) => candidate.id === nodeID)?.name ?? nodeID,
			detail: describeConnections(wires, draft.nodes)
		});
	}

	const portSettler = createPortSettler(removeStrandedConnections);
	$effect(() => () => portSettler.cancel());

	function updateCredential(typeID: string, credentialID: string) {
		if (locked || !selectedNode) return;
		replaceDraft(updateNodeCredential(draft, selectedNode.id, typeID, credentialID));
	}

	/**
	 * The selection the editor asked for and the canvas has not confirmed yet.
	 * Plain, not $state: it guards a callback and must not become a dependency.
	 * It lapses on its own after a moment so a canvas that never re-reports can
	 * never swallow the user's next click.
	 */
	let pendingSelection: string[] | null = null;

	function selectFromEditor(ids: string[]) {
		pendingSelection = ids;
		setTimeout(() => {
			if (pendingSelection === ids) pendingSelection = null;
		}, 250);
	}

	function focusValidationIssue(issue: CanvasValidationIssue) {
		selectOnCanvas(issue.nodeID ? [issue.nodeID] : [], issue.connectionID ? [issue.connectionID] : []);
		propertyPanelOpen = Boolean(issue.nodeID);
		// The list may go with the fix, and its button with it.
		if (issue.nodeID && !narrow.current) focusInspector();
	}

	function closePropertyPanel() {
		propertyPanelOpen = false;
		void tick().then(() => propertyReturnFocus?.focus());
	}

	function handlePropertyDialogKeydown(event: KeyboardEvent) {
		if (event.key === 'Escape') {
			// An open list closes on this press; the panel on the next.
			if (event.target instanceof Element && event.target.matches('[role="combobox"][aria-expanded="true"]')) return;
			closePropertyPanel();
			return;
		}
		if (event.key !== 'Tab' || !propertyDialog) return;
		const focusable = [...propertyDialog.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')];
		const first = focusable[0];
		const last = focusable.at(-1);
		if (!first || !last) return;
		if (event.shiftKey && globalThis.document.activeElement === first) {
			event.preventDefault();
			last.focus();
		} else if (!event.shiftKey && globalThis.document.activeElement === last) {
			event.preventDefault();
			first.focus();
		}
	}


	function tidyUp() {
		if (locked) return;
		// Three things dagre cannot know: how big the tiles actually are, which
		// nodes are annotations rather than steps, and which wires carry
		// configuration. Sizes come from Svelte Flow's own measurement, so a
		// 240px hub is laid out as a 240px hub.
		const sizes: Record<string, { width: number; height: number }> = {};
		const extraWidth: Record<string, number> = {};
		const above: Record<string, number> = {};
		const rows: Record<string, string[]> = {};
		const annotations: string[] = [];
		for (const node of draft.nodes ?? []) {
			const measured = flow?.getInternalNode(node.id)?.measured;
			if (measured?.width && measured?.height) sizes[node.id] = { width: measured.width, height: measured.height };
			const definition = resolveDefinition(node.type, node.typeVersion, definitions);
			if (definition && isAnnotation(definition)) annotations.push(node.id);
			// Named outputs print to the right of the tile; the next column starts
			// past them instead of through them.
			const outputs = mainOutputCount(node, definitions);
			if (outputs > 1) extraWidth[node.id] = columnAfter(0, outputs) - columnAfter(0, 1);
			if (outputs > 1 && definition) rows[node.id] = resolvedPorts(node, definition).outputs.map((port) => port.name);
			above[node.id] = reachAbove(node);
		}

		// Working the layout out and drawing it were one long frame on a large
		// canvas. They are two now: a frame is painted between them, unless
		// something is pressed first, which then finds the canvas tidied.
		const from = draft;
		const options = { sizes, annotations, extraWidth, above, outputs: rows };
		const laidOut = tidyDocument(from, options);
		cancelTidy?.();
		cancelTidy = afterNextPaintOrPress(() => {
			if (locked) return;
			// Edited by the host meanwhile: its edit is kept, and laid out too.
			const before = draft;
			replaceDraft(before === from ? laidOut : tidyDocument(before, options));
			const box = boxOf((draft.nodes ?? []).map((node) => ({ x: node.position.x, y: node.position.y - (above[node.id] ?? 0), ...(sizes[node.id] ?? { width: TILE_CENTRE * 2, height: TILE_CENTRE * 2 }) })));
			if (!flow || !box || canvasWidth <= 0 || canvasHeight <= 0) return;
			const after = viewOf(box);
			if (draft !== before) tidyViews.keep(draft, { from: before, before: shownView(), after });
			showWithDocument(after);
		});
	}
	/** The view that shows all of a box, at no more than its own size. */
	function viewOf(box: Box): Viewport {
		return getViewportForBounds(box, canvasWidth, canvasHeight, MIN_ZOOM, 1, fitPadding());
	}

	/**
	 * Shows the whole workflow. Not with the library's fitView: one that is
	 * interrupted, by zooming in right after it, stays pending there and moves
	 * the view at the next edit instead.
	 */
	function showWhole() {
		const box = wholeBox();
		if (!flow || !box || canvasWidth <= 0 || canvasHeight <= 0) return;
		void flow.setViewport(viewOf(box), { duration: canvasDuration() });
	}
	/** The box around every step as it is drawn. */
	function wholeBox(): Box | null {
		return boxOf(
			nodes.map((node) => {
				const drawn = flow?.getInternalNode(node.id);
				const at = drawn?.internals?.positionAbsolute ?? node.position;
				return { x: at.x, y: at.y, width: drawn?.measured?.width ?? TILE_CENTRE * 2, height: drawn?.measured?.height ?? TILE_CENTRE * 2 };
			})
		);
	}

	// The chat and the logs open under the canvas and take half its height: an
	// agent's model, memory and tools, the lowest steps there are, were gone
	// behind them. Where all of the workflow was on screen, all of it stays so,
	// and the view goes back when they close, unless it was moved meanwhile.
	// Plain variables on purpose, read and written by the timer alone.
	const DOCK_MOVES = 80;
	let settledHeight = 0;
	let dockView: { before: Viewport; fitted: Viewport } | null = null;
	$effect(() => {
		const height = canvasHeight;
		if (height <= 0) return;
		const timer = setTimeout(() => {
			const was = settledHeight;
			settledHeight = height;
			if (was === 0 || Math.abs(height - was) < DOCK_MOVES || !flow || preview) return;
			const now = flow.getViewport();
			if (height > was) {
				const kept = dockView;
				dockView = null;
				if (kept && sameView(now, kept.fitted)) void flow.setViewport(kept.before, { duration: canvasDuration() });
				return;
			}
			const box = wholeBox();
			if (!box || !showsBox(box, now, { width: canvasWidth, height: was }) || showsBox(box, now, { width: canvasWidth, height })) return;
			const fitted = getViewportForBounds(box, canvasWidth, height, MIN_ZOOM, now.zoom, dockPadding());
			dockView = { before: now, fitted };
			void flow.setViewport(fitted, { duration: canvasDuration() });
		}, 60);
		return () => clearTimeout(timer);
	});
	/** What a Tidy up did to the view, for the way back. */
	const tidyViews = createTidyViews();

	/** The view that is on its way, for as long as it takes to get there. */
	let viewUnderway: { to: Viewport; until: number } | null = null;
	/** The view the canvas shows, or is about to. */
	function shownView(): Viewport {
		return viewUnderway && performance.now() < viewUnderway.until ? viewUnderway.to : (flow?.getViewport() ?? { x: 0, y: 0, zoom: 1 });
	}

	/**
	 * Shows a view along with the document that was just changed, in one pass.
	 *
	 * The library's own fitView works from what is drawn, so the moved steps
	 * were drawn in the old view first and in every view on the way. Each step
	 * drawn on the way is measured, which started its animation over: on a long
	 * chain it went on for seconds and drew the canvas again and again. A
	 * large canvas goes there at once, as when a step is brought into view.
	 */
	function showWithDocument(to: Viewport) {
		if (!flow) return;
		projectDocument();
		const duration = revealDuration(displayed.nodes?.length ?? 0);
		viewUnderway = duration > 0 ? { to, until: performance.now() + duration + 50 } : null;
		drawInSlices(duration > 0 ? null : to);
		void flow.setViewport(to, { duration });
	}

	/**
	 * Holds back most of the tiles that a view brings, and lets them follow frame
	 * by frame, or all with the next press. Without a view, all are let in now.
	 */
	function drawInSlices(to: Viewport | null) {
		stopSlices?.();
		const drawn = new Set(Array.from(canvasRegion?.querySelectorAll<HTMLElement>('.svelte-flow__node') ?? [], (tile) => tile.dataset.id ?? ''));
		let left = to ? tilesToFollow(nodes, drawn, to, { width: canvasWidth, height: canvasHeight }) : [];
		const show = () => {
			const next = leaveOut({ nodes, edges }, new Set(left));
			nodes = next.nodes;
			edges = next.edges;
		};
		// Also with nothing to hold back: one that was cut short may have left some out.
		show();
		if (left.length === 0) return;
		const all = () => drawInSlices(null);
		const follow = () => {
			left = left.slice(TILES_PER_FRAME);
			if (left.length === 0) return all();
			show();
			frame = requestAnimationFrame(follow);
		};
		let frame = requestAnimationFrame(() => (frame = requestAnimationFrame(follow)));
		addEventListener('keydown', all, true);
		addEventListener('pointerdown', all, true);
		stopSlices = () => {
			stopSlices = null;
			cancelAnimationFrame(frame);
			removeEventListener('keydown', all, true);
			removeEventListener('pointerdown', all, true);
		};
	}
	/** Ends the drawing in slices, and leaves out what still is. */
	let stopSlices: (() => void) | null = null;
	$effect(() => () => stopSlices?.());
	/** Takes back a layout that is worked out and not drawn yet. Plain: nothing renders from it. */
	let cancelTidy: (() => void) | null = null;
	$effect(() => () => cancelTidy?.());

	/** The room a node takes, for the ones placed around it. */
	function occupiedBy(node: WorkflowNode): Occupied {
		return { ...node.position, width: flow?.getInternalNode(node.id)?.measured?.width, above: reachAbove(node) };
	}

	/** How far a tile with many ports reaches above its node's position. */
	function reachAbove(node: WorkflowNode): number {
		const drawn = flow?.getInternalNode(node.id)?.internals;
		return drawn ? Math.max(0, node.position.y - drawn.positionAbsolute.y) : 0;
	}

	/** Half a 68px tile: the offset that centres a tile on a point. */
	const TILE_CENTRE = 34;

	/**
	 * Where a node added with no source belongs: the middle of what the user can
	 * see, or the nearest free spot under it when something is already there.
	 */
	function viewportPlacement(existing: WorkflowNode[], sticky: boolean): { x: number; y: number } {
		const rect = canvasRegion?.getBoundingClientRect();
		if (!flow || !rect) return nextNodePosition(existing.length);
		const centre = flow.screenToFlowPosition({ x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 });
		return positionFree(
			{ x: Math.round(centre.x - TILE_CENTRE), y: Math.round(centre.y - TILE_CENTRE) },
			existing.map(occupiedBy),
			// A sticky note is a 240 by 160 sheet, not a tile: it needs that much
			// room to itself or it lands over the steps around the centre.
			sticky ? STICKY_CLEARANCE : undefined
		);
	}

	/** How far a new sticky note keeps from every node: its default size plus a gap. */
	const STICKY_CLEARANCE = { x: 264, y: 184 };

	function undo() {
		if (locked) return;
		const step = undoHistory(undoStack, draft);
		if (!step) return;
		const left = draft;
		undoStack = step.history;
		draft = step.state;
		// A notice about what the last step did (wires removed, "Undo brings it
		// back") describes a document that is no longer on screen.
		canvasMessage = null;
		forgetMissingSelection();
		const view = tidyViews.between(left, draft, shownView());
		if (view) showWithDocument(view);
	}

	function redo() {
		if (locked) return;
		const step = redoHistory(undoStack, draft);
		if (!step) return;
		const left = draft;
		undoStack = step.history;
		draft = step.state;
		canvasMessage = null;
		forgetMissingSelection();
		const view = tidyViews.between(left, draft, shownView());
		if (view) showWithDocument(view);
	}

	async function copySelectionToClipboard(): Promise<boolean> {
		const json = copySelection(draft, selectedNodeIDs);
		if (!json) {
			canvasMessage = m.editor_select_node_first();
			return false;
		}
		try {
			await navigator.clipboard.writeText(json);
			canvasMessage = m.editor_nodes_copied({ count: selectedNodeIDs.length });
			return true;
		} catch {
			canvasMessage = m.editor_clipboard_denied_write();
			return false;
		}
	}

	/**
	 * Pastes workflow JSON, from this editor or from n8n.
	 *
	 * This editor's own fragments are inserted as they are. n8n's are converted
	 * by the server's importer first, so a paste yields exactly what "Import
	 * n8n" would — mapped types, `=` expressions, placeholders for what has no
	 * equivalent — and the same report, rather than a second, weaker
	 * translation here. Answers true when the text was workflow JSON, which is
	 * when the browser's own paste must not also happen.
	 */
	function pasteText(text: string): boolean {
		const content = readClipboard(text);
		if (!content) return false;
		const ticket = (pasteSequence += 1);
		if (content.kind === 'fragment') {
			applyPaste(content.payload);
			return true;
		}
		pasteReport = null;
		canvasMessage = m.editor_pasting_n8n();
		convertN8n(content.workflow).then(
			(payload) => {
				if (ticket !== pasteSequence || locked) return;
				applyPaste(payload);
			},
			(error: unknown) => {
				if (ticket !== pasteSequence) return;
				canvasMessage = m.editor_paste_failed({ reason: apiMessage(error) });
			}
		);
		return true;
	}

	function applyPaste(payload: PastePayload) {
		const { document: next, nodeIDs, issues } = pasteInto(draft, payload, pasteOffset(payload.nodes));
		replaceDraft(next);
		selectedNodeIDs = nodeIDs;
		selectedNodeID = nodeIDs[0] ?? null;
		selectedEdgeIDs = [];
		const notes: string[] = [m.editor_nodes_pasted({ count: nodeIDs.length })];
		if (issues.length > 0) notes.push(diagnosticSummaryLabel(issues));
		canvasMessage = `${notes.join(' · ')}.`;
		pasteReport = issues.length > 0 ? { message: canvasMessage, issues } : null;
	}

	const middle = (values: number[]) => (Math.min(...values) + Math.max(...values)) / 2;

	/** Centres a pasted fragment on the visible canvas, as a paste of a snippet should land. */
	function pasteOffset(nodes: WorkflowNode[]): { x: number; y: number } {
		const rect = canvasRegion?.getBoundingClientRect();
		if (!flow || !rect || nodes.length === 0) return { x: 40, y: 40 };
		const centre = flow.screenToFlowPosition({ x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 });
		return freeOffset(
			nodes.map((node) => node.position),
			// The middle of what is pasted, not its corner: by the corner, a chain
			// of four ran off the right edge of the view.
			{ x: Math.round(centre.x - middle(nodes.map((node) => node.position.x)) - TILE_CENTRE), y: Math.round(centre.y - middle(nodes.map((node) => node.position.y)) - TILE_CENTRE) },
			(draft.nodes ?? []).map((node) => node.position)
		);
	}

	function onPaste(event: ClipboardEvent) {
		if (locked) return;
		// A paste into a field is the field's: JSON pasted into a code editor
		// or a JSON parameter is text for that field, not nodes for the canvas.
		if (event.defaultPrevented || isTypingTarget(event.target)) return;
		const text = event.clipboardData?.getData('text/plain') ?? '';
		if (text !== '' && pasteText(text)) event.preventDefault();
	}

	async function pasteFromClipboard() {
		if (locked) return;
		try {
			const text = await navigator.clipboard.readText();
			if (!pasteText(text)) canvasMessage = m.editor_clipboard_empty();
		} catch {
			canvasMessage = m.editor_clipboard_denied_read();
		}
	}

	function duplicateSelection() {
		if (locked) return;
		const { document: next, nodeIDs } = duplicateNodes(draft, selectedNodeIDs);
		if (nodeIDs.length === 0) {
			canvasMessage = m.editor_select_node_first();
			return;
		}
		replaceDraft(next);
		selectedNodeIDs = nodeIDs;
		selectedNodeID = nodeIDs[0] ?? null;
		selectedEdgeIDs = [];
		canvasMessage = m.editor_nodes_duplicated({ count: nodeIDs.length });
	}

	function startRename(nodeID: string) {
		if (locked) return;
		const node = (displayed.nodes ?? []).find((candidate) => candidate.id === nodeID);
		if (!node) return;
		renameTarget = nodeID;
		renameValue = node.name;
		void tick().then(() => {
			renameInput?.focus();
			renameInput?.select();
		});
	}

	/** Rename from the inspector's title, which is where n8n renames from. */
	function renameSelected(rawName: string) {
		if (locked || !selectedNode || rawName.trim() === '') return;
		const taken = (draft.nodes ?? []).filter((node) => node.id !== selectedNode.id).map((node) => node.name);
		const name = uniqueNodeName(rawName, taken);
		if (name !== rawName.trim()) canvasMessage = m.editor_renamed_taken({ name });
		replaceDraft(renameNode(draft, selectedNode.id, name));
	}

	function commitRename() {
		const nodeID = renameTarget;
		renameTarget = null;
		if (!nodeID) return;
		// A field left empty keeps the name the node has.
		if (renameValue.trim() === '') return restoreFocus();
		const taken = (draft.nodes ?? []).filter((node) => node.id !== nodeID).map((node) => node.name);
		const name = uniqueNodeName(renameValue, taken);
		if (name !== renameValue.trim()) canvasMessage = m.editor_renamed_taken({ name });
		replaceDraft(renameNode(draft, nodeID, name));
		restoreFocus();
	}

	/**
	 * The canvas keymap.
	 *
	 * Bound on the window rather than on the canvas element, because focus
	 * follows the node the user selected out of the pane. Four guards: the
	 * keystroke must not belong to a field or to a button or link that
	 * activates on it, no overlay may be open, and focus has to be inside this
	 * editor — a second editor on the page must not act on the first one's
	 * keys.
	 */
	function handleShortcut(event: KeyboardEvent) {
		walk.watch(event);
		if (event.defaultPrevented) return;
		if (isContextMenuKey(event) && !renameTarget && !overlayOpen && openNodeMenuFromKey(event)) {
			event.preventDefault();
			return;
		}
		if (event.key === 'Escape') keepFocusOnCanvasItem(event.target);
		if (event.key === 'Tab' && !event.metaKey && !event.ctrlKey && !event.altKey && !renameTarget && !overlayOpen && walk.owns(event.target) && (event.shiftKey || locked || !tabAddsStep(event.target))) {
			walk.tab(event);
			return;
		}
		if (event.key === 'Tab' && tabMovesOn(event.target)) return;
		if (!singleKeys.on && isCharacterKey(event)) return;
		const action = editorShortcut(event, event.target);
		if (!action) return;
		const focused = globalThis.document.activeElement;
		const outside = Boolean(focused && focused !== globalThis.document.body && editorSection && !editorSection.contains(focused));
		if (action === 'save') {
			// Save is the editor's wherever focus is on this page — a field, the
			// sidebar, an open dialog — unless another editor holds it. Leaving
			// it to the browser opened "Save page as…" (UXE-11).
			if (outside && focused?.closest('[data-workflow-editor]')) return;
			event.preventDefault();
			void saveFromKeyboard();
			return;
		}
		if (outside || renameTarget || overlayOpen) return;
		// Focus rests on the panel after a step was added. Tab from there goes
		// into it, to its first field: the step is what is being filled in. N
		// still adds the next one.
		if (event.key === 'Tab' && focused && focused === inspectorRegion) {
			if (event.shiftKey) return;
			const first = firstPanelField(inspectorRegion);
			if (!first) return;
			event.preventDefault();
			first.focus();
			return;
		}
		if (!performShortcut(action)) return;
		event.preventDefault();
		// The status line reports the last clipboard action; any other key makes
		// it stale.
		if (action !== 'copy' && action !== 'cut' && action !== 'paste' && action !== 'duplicate') canvasMessage = null;
	}

	/** Where the keyboard starts in a node's panel: its first field, or the open tab of one that has none. */
	function firstPanelField(panel: HTMLElement): HTMLElement | null {
		const usable = ':is(input, textarea, select, button, [contenteditable="true"]):not([disabled]):not([tabindex="-1"])';
		return panel.querySelector<HTMLElement>(`[role="tabpanel"] ${usable}`) ?? panel.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
	}

	/**
	 * Whether Tab goes to the next stop here instead of adding a step.
	 *
	 * Tab continues the graph from a selected node, and from the canvas itself.
	 * On a node or a wire that only has focus it moves on: with every Tab
	 * opening the picker, nobody without a mouse got past the first node to
	 * the ones after it, the zoom, Execute and the panel. The same on a page
	 * that was just opened, where nothing has focus yet; once the canvas was
	 * pressed, Tab with no focus is meant for it.
	 */
	let canvasPressed = false;
	function tabMovesOn(target: EventTarget | null): boolean {
		if (!(target instanceof Element)) return false;
		if (target === globalThis.document.body) return !canvasPressed;
		const item = target.closest<HTMLElement>('.svelte-flow__node, .svelte-flow__edge');
		return item !== null && !selectedNodeIDs.includes(item.dataset.id ?? '');
	}

	/** Whether `target` is a selected step itself, where Tab continues the graph, and not one of the buttons on it. */
	function tabAddsStep(target: EventTarget | null): boolean {
		return target instanceof HTMLElement && target.matches('.svelte-flow__node') && selectedNodeIDs.includes(target.dataset.id ?? '');
	}

	/**
	 * Svelte Flow clears the selection on Escape and drops the focus with it,
	 * so the next Tab started from the top of the page. It stays on the node,
	 * where the next Tab moves on.
	 */
	function keepFocusOnCanvasItem(target: EventTarget | null) {
		const item = target instanceof Element ? target.closest<HTMLElement>('.svelte-flow__node, .svelte-flow__edge') : null;
		if (!item || item !== target) return;
		requestAnimationFrame(() =>
			requestAnimationFrame(() => {
				if (item.isConnected && globalThis.document.activeElement === globalThis.document.body) item.focus({ preventScroll: true });
			})
		);
	}

	function performShortcut(action: CanvasShortcut): boolean {
		switch (action) {
			case 'undo':
				if (!canUndo) return false;
				undo();
				return true;
			case 'redo':
				if (!canRedo) return false;
				redo();
				return true;
			case 'save':
				void saveFromKeyboard();
				return true;
			case 'execute':
				if (hideRun || previewing || running) return false;
				void executeFromKeyboard();
				return true;
			case 'cut':
				if (locked || selectedNodeIDs.length === 0) return false;
				void cutSelection();
				return true;
			case 'toggle-disabled':
				if (locked) return false;
				return toggleSelectionDisabled();
			case 'toggle-pinned':
				if (locked) return false;
				return toggleSelectionPinned();
			case 'add-sticky':
				if (locked) return false;
				return addSticky();
			case 'select-all':
				if ((displayed.nodes?.length ?? 0) === 0) return false;
				selectAll();
				return true;
			case 'copy':
				if (selectedNodeIDs.length === 0) return false;
				void copySelectionToClipboard();
				return true;
			case 'paste':
				if (locked) return false;
				void pasteFromClipboard();
				return true;
			case 'duplicate':
				if (locked || selectedNodeIDs.length === 0) return false;
				duplicateSelection();
				return true;
			case 'rename':
				if (!selectedNodeID) return false;
				startRename(selectedNodeID);
				return true;
			case 'open-selection':
				if (!selectedNodeID) return false;
				openNode(selectedNodeID);
				return true;
			case 'add-step':
				if (locked) return false;
				openPickerForSelection();
				return true;
			case 'first-step':
			case 'last-step':
				// In the panel these scroll what is being read.
				if (inspectorRegion?.contains(globalThis.document.activeElement)) return false;
				return walk.jump(action === 'first-step' ? 'first' : 'last');
			case 'tidy':
				if (locked) return false;
				tidyUp();
				return true;
			case 'fit-view':
				if (!flow) return false;
				showWhole();
				return true;
			case 'reset-zoom':
				if (!flow) return false;
				zoomTo(1);
				return true;
			case 'zoom-in':
				if (!flow) return false;
				zoomTo(Math.min(MAX_ZOOM, flow.getViewport().zoom * 1.2));
				return true;
			case 'zoom-out':
				if (!flow) return false;
				zoomTo(Math.max(MIN_ZOOM, flow.getViewport().zoom / 1.2));
				return true;
			case 'help':
				shortcutsOpen = true;
				return true;
		}
	}

	/** The save this editor asked for and its host has not answered yet, with what it sent. */
	let pendingSave: { draft: typeof draft; answered: Promise<void> } | null = null;
	let gone = false;
	onDestroy(() => (gone = true));

	async function save() {
		// Execute, a chat message or a leave right after Save counts on the save
		// that is on its way. Finding it busy and giving up lost the run without
		// a word.
		for (let awaited = pendingSave; awaited; awaited = pendingSave) {
			await awaited.answered;
			await tick();
			// The editor was left meanwhile, or that save was refused and the page
			// says why: sending the same again could write what nobody wants.
			if (gone || (dirty && draft === awaited.draft)) return;
		}
		if (locked || !dirty || saving) return;
		const answer = onSave(toWorkflowInput(draft));
		const mine = {
			draft,
			answered: answer.then(
				() => undefined,
				() => undefined
			)
		};
		pendingSave = mine;
		try {
			await answer;
		} finally {
			if (pendingSave === mine) pendingSave = null;
		}
		// Refused (a conflict, a validation error, a sign-in that ran out):
		// autosave must not send the same draft again behind the banner.
		await tick();
		if (dirty && draft === mine.draft) autosaver.refuse(mine.draft);
	}

	/** A save the user asked for: confirmed to the host once it took. */
	async function saveByHand() {
		if (locked || !dirty || saving) return;
		await save();
		await tick();
		if (!dirty) onSaveConfirmed?.();
	}

	/**
	 * Saves the draft for a host that has to, such as the page's "Save and
	 * leave". Resolves once the host's save has answered; whether it took is
	 * the host's own `dirty` to read.
	 */
	export async function saveDraft(): Promise<void> {
		await save();
	}

	/**
	 * Runs what is on the canvas for a host outside the component — the embed
	 * protocol's `run` command. Unlike the toolbar's Execute, which runs
	 * unsaved edits as a draft, this saves them first: that is the contract
	 * hosts were given (`save-failed` is one of its answers). The returned
	 * execution is the run's terminal state (undefined when the button would
	 * have opened Chat instead). A run that is not started answers why, asked
	 * again after the save: another call may have waited for the same one.
	 */
	export async function runDraft(): Promise<ExecutionResource | RunSkip | void> {
		const skip = runSkip({ hideRun, running, previewing });
		if (skip) return skip;
		if (dirty) {
			await save();
			await tick();
			if (dirty || gone) return 'unsaved';
		}
		return runSkip({ hideRun, running, previewing }) ?? (await run());
	}

	/**
	 * "Debug in editor" (FEAT-ry8scj): loads a finished execution's node
	 * outputs onto the canvas as pinned data and shows that run on it. The pins
	 * are a draft edit like any other: nothing is saved until the user saves,
	 * and Undo takes them off. Returns false when the canvas cannot take edits.
	 */
	export function debugExecution(execution: ExecutionResource): boolean {
		if (locked || previewing) return false;
		const { pins, skipped } = debugPins(draft.nodes ?? [], definitions, execution.nodeRuns, draft.pinData);
		if (pins.size > 0) replaceDraft(setPinnedData(draft, pins));
		clearRun();
		showRun(execution, draft);
		if (pins.size > 0) toast.success(m.editor_debug_loaded({ count: pins.size }));
		else toast.message(m.editor_debug_nothing());
		if (skipped.length > 0) {
			toast.message(m.editor_debug_skipped({ names: skipped.map((skip) => skip.name).join(', '), limit: pinnedDataLimitLabel() }));
		}
		return true;
	}

	/** Whether the canvas shows a node with this id, for reports that link to nodes. */
	export function hasNode(nodeID: string): boolean {
		return (displayed.nodes ?? []).some((node) => node.id === nodeID);
	}

	/**
	 * Selects a node and opens its inspector, as a double click does — the
	 * embed protocol's `focusNode` command. False when no such node is on the
	 * canvas, so the host's promise can say so instead of silently panning
	 * nowhere.
	 */
	export function focusNode(nodeID: string): boolean {
		if (!hasNode(nodeID)) return false;
		openNode(nodeID, { view: false });
		return true;
	}

	/**
	 * Cmd+S from wherever the user is. A field that commits on blur or change
	 * (a JSON parameter, a key name) still holds its last edit while it has
	 * focus, so it is made to let go and take focus back before the draft is
	 * read.
	 */
	async function saveFromKeyboard() {
		const active = globalThis.document.activeElement;
		if (active instanceof HTMLElement && isTypingTarget(active) && editorSection?.contains(active)) {
			active.blur();
			active.focus();
			await tick();
		}
		await saveByHand();
	}

	/**
	 * Cmd+Enter. n8n runs what is on the canvas, and a run here starts from the
	 * saved revision, so unsaved edits are saved first — the way the Chat panel
	 * does — instead of the key doing nothing on a dirty canvas.
	 */
	async function executeFromKeyboard() {
		await runDraft();
	}

	/**
	 * The run the canvas is showing (FEAT-ktasef).
	 *
	 * While a run is in flight its live events fold into the overlay the tiles
	 * and wires read by key, so an event redraws only what it changed; when the
	 * run ends the fetched trace replaces the feed, and its node runs are what
	 * the inspector's "Last run" section shows. The fold is the replay's own
	 * (`runOverlayViews`), so both canvases draw a run the same way. A host
	 * that cannot stream never calls `onEvent`, and its canvas then shows the
	 * finished run only.
	 */
	const runOverlay = createRunOverlay();
	setRunOverlay(runOverlay);
	let lastRun = $state.raw<ExecutionResource | null>(null);

	// How the triggers of the active workflow are doing. A trigger that cannot
	// log in or reach its server starts no runs, so there is none to say so.
	const triggerQuery = createListWorkflowTriggers<WorkflowTriggerResource[]>(
		() => document.id,
		() => ({
			query: {
				enabled: active && Boolean(document.id),
				// This is a note beside the work: a server that cannot answer it
				// shows none, and is asked again as usual.
				retry: false,
				refetchInterval: (query) => {
					const response = query.state.data;
					return response ? triggerRefetchInterval(response.status === 200 ? response.data : undefined) : 10_000;
				},
				select: (response) => (response.status === 200 ? response.data : [])
			}
		})
	);
	// Turning the workflow on, and publishing over an active one, here or from the
	// history, change which triggers there are to ask about.
	let wasActivating = false;
	$effect(() => {
		const settled = wasActivating && !activating;
		wasActivating = activating;
		if (settled && active) untrack(() => void triggerQuery.refetch());
	});
	const triggers = $derived(active && !previewing ? (triggerQuery.data ?? []) : []);
	const triggerStatuses = createTriggerStatuses();
	$effect(() => {
		const next = triggers;
		untrack(() => syncTriggerStatuses(triggerStatuses, next));
	});
	const triggerFails = $derived(triggers.some((trigger) => triggerTone(trigger) === 'failing'));
	let dismissedTriggerNotes = $state<string[]>([]);
	const shownTriggerNotes = $derived(triggerNotes(triggers, draft.nodes ?? []).filter((note) => !dismissedTriggerNotes.includes(note.key)));
	// Plain, not state: nothing renders from these, the overlay does.
	let runSession = 0;
	let runFeed: ExecutionEvent[] = [];
	let runGraph: RunGraph = { nodes: [], connections: [] };
	let runFrame = 0;
	// The run's model and tool calls, for the logs panel under the canvas
	// (FEAT-ky75b5). Keyed like the overlay: an event writes the one call it
	// is about. The dock opens on a run's first call.
	const aiLog = new AiLog();
	// The run's steps in the order they ran, for the dock's Logs column (FEAT-rwitwa).
	const runLog = new RunLog();

	function drawRun(nodeRuns: ExecutionResource['nodeRuns'], events: ExecutionEvent[]) {
		const views = runOverlayViews(runGraph, definitions, nodeRuns, events);
		syncRunViews(runOverlay.nodes, views.nodes);
		syncRunViews(runOverlay.edges, views.edges);
	}

	function clearRun() {
		runSession += 1;
		cancelAnimationFrame(runFrame);
		runFrame = 0;
		runFeed = [];
		lastRun = null;
		runOverlay.nodes.clear();
		runOverlay.edges.clear();
		runOverlay.stale.clear();
		aiLog.clear();
		runLog.clear();
	}

	/** Shows a finished run on the canvas, in the inspector and in the logs. `graph` is what it ran. */
	function showRun(execution: ExecutionResource, graph: RunGraph) {
		runGraph = graph;
		lastRun = execution;
		drawRun(execution.nodeRuns, []);
		aiLog.seed(execution.nodeRuns);
		runLog.settle(execution);
	}

	// The last run stays on the canvas over a reload of the tab, with its data
	// for the steps after it.
	const keptRun = untrack(() => runKeeper(workflowId, chatOwner));
	async function restoreRun() {
		const id = keptRun?.read();
		if (!id) return;
		const session = runSession;
		try {
			const [execution, ran] = await Promise.all([getExecution(id, SHOWN_RUN), getExecutionDocument(id)]);
			// Somebody ran it again, or opened a run, in the meantime.
			if (session !== runSession || lastRun || running || previewing) return;
			if (execution.status !== 200 || ran.status !== 200 || execution.data.workflowId !== workflowId || !isFinished(execution.data.status)) return;
			showRun(execution.data, ran.data.document);
		} catch (error) {
			// Deleted, or swept with the old runs. Any other failure leaves it for the next reload.
			if (errorStatus(error) === 404) keptRun?.forget();
		}
	}
	$effect(() => untrack(() => void restoreRun()));

	// An edit after a run leaves the badges of what it touched, and of
	// everything downstream, describing a graph the canvas no longer shows
	// (FEAT-p1k6ve). They stay, marked as from before the edit, rather than
	// vanish: the run is still what the user is reading.
	$effect(() => {
		const current = draft;
		if (runOverlay.nodes.size === 0) {
			if (runOverlay.stale.size > 0) untrack(() => runOverlay.stale.clear());
			return;
		}
		const stale = staleRunNodes(runGraph, current);
		untrack(() => syncRunSet(runOverlay.stale, stale));
	});

	// A previewed revision is another graph: the last run says nothing about it.
	$effect(() => {
		if (previewing) untrack(clearRun);
	});

	async function trackedRun(selection: RunSelection = {}): Promise<ExecutionResource | void> {
		clearRun();
		runRefused = false;
		refusedInChat = false;
		runInChat = selection.chat === true;
		const session = runSession;
		// A run executes what is on the canvas. With unsaved edits that is the
		// draft, which the host runs without saving it; otherwise it is the
		// saved revision, which is what `document` holds.
		if (dirty) selection = { ...selection, document: draft };
		if (testRuns) selection = { ...selection, test: true };
		runGraph = selection.document ?? document;
		const onEvent = (event: ExecutionEvent) => {
			selection.onEvent?.(event);
			if (session !== runSession) return;
			if (startsOver(event)) {
				runFeed = beforeStartingOver(runFeed);
				runLog.clear();
				aiLog.clear();
				for (const before of runFeed) {
					runLog.apply(before);
					if (before.type.startsWith('ai.')) aiLog.applyEvent(before);
				}
			}
			runFeed.push(event);
			runLog.apply(event);
			if (event.type.startsWith('ai.')) {
				const before = aiLog.calls.size;
				aiLog.applyEvent(event);
				if (before === 0 && aiLog.calls.size > 0) revealDock();
			}
			// A burst of events is one redraw, on the next frame.
			runFrame ||= requestAnimationFrame(() => {
				runFrame = 0;
				if (session === runSession) drawRun(null, runFeed);
			});
		};
		try {
			const onExecution = (execution: ExecutionResource) => {
				if (session === runSession) runLog.watch(execution);
			};
			const execution = await onRun({ ...selection, onEvent, onExecution });
			if (execution && session === runSession) {
				cancelAnimationFrame(runFrame);
				runFrame = 0;
				lastRun = execution;
				drawRun(execution.nodeRuns, []);
				// The stored log is the record: it replaces what the feed said,
				// and is all there is when the host could not stream.
				aiLog.seed(execution.nodeRuns);
				runLog.settle(execution);
				if (isFinished(execution.status)) keptRun?.write(execution.id);
				if (aiLog.calls.size > 0) revealDock();
			}
			return execution;
		} catch (error) {
			// Execute answers a refusal over the canvas; the Chat panel answers
			// its own in the conversation, so a chat run does not get both.
			if (session === runSession) void announceRefusal(Boolean(selection.chat));
			throw error;
		}
	}

	// What the last run came to, over the canvas until it is dismissed. The
	// key is the text itself, so the end of a run shows again after its start
	// was dismissed.
	// The chat tells how its own run went, beside the message that started it. A
	// failure is said here too once the chat is closed.
	const runNote = $derived(runRefused || (runInChat && (chatShown || !runError)) ? null : (runError ?? runMessage));
	let dismissedRunNote = $state<string | null>(null);
	const runNoteShown = $derived(Boolean(runNote) && dismissedRunNote !== runNote);
	$effect(() => {
		if (running) dismissedRunNote = null;
	});
	// Test mode for every run started here: Execute, Execute step and Chat
	// alike. Off by default, so an editor run stays the real run it has always
	// been until the person says it is a trial.
	let testMode = $state(false);
	const testRuns = $derived(testRunsOnly || testMode);
	// Offered where it changes what a run does; while it is on it stays, so it
	// can always be turned off.
	const offersTestMode = $derived(testMode || testModeMatters(draft));
	/**
	 * A refused run is answered by the list of problems over the canvas. The
	 * host records the issues as it rethrows, so they are read a tick later.
	 */
	async function announceRefusal(chat: boolean) {
		await tick();
		if (mergeRequiredIssues(hostIssues, requiredIssues, displayed, definitions, credentialTypeName).list.length === 0) return;
		runRefused = true;
		refusedInChat = chat;
	}

	// The runs of the selected node in the last run, for the inspector.
	const lastRunGroups = $derived(nodeRunsByNode(lastRun?.nodeRuns));
	// What the last run left out, and how much of the workflow it went through:
	// "Run succeeded" is as true of a run that turned off at the first branch.
	const lastRunWarnings = $derived(runWarnings(lastRun?.nodeRuns, document.nodes));
	const stepsRan = $derived(lastRun && isFinished(lastRun.status) ? runStepCount(lastRun.nodeRuns, document.nodes, definitions) : null);
	const selectedLastRuns = $derived(selectedNodeID ? selectableNodeRuns(lastRunGroups.get(selectedNodeID) ?? []) : []);
	// null = the run that decided the node; the selector pins another one
	// until the selection or the run changes.
	let lastRunPick = $state<number | null>(null);
	$effect(() => {
		void selectedNodeID;
		void lastRun;
		lastRunPick = null;
	});
	const lastRunIndex = $derived(
		Math.min(lastRunPick ?? Math.max(0, selectedLastRuns.indexOf(preferredNodeRun(selectedLastRuns) ?? selectedLastRuns.at(-1)!)), selectedLastRuns.length - 1)
	);
	const selectedLastRun = $derived(selectedLastRuns[lastRunIndex] ?? null);
	// What the selected node would receive, before it ran itself: what the steps
	// before it put out.
	const selectedExpectedInput = $derived(
		selectedNodeID && !selectedLastRun ? expectedInput(displayed, definitions, selectedNodeID, (id) => preferredNodeRun(lastRunGroups.get(id) ?? [])?.output) : null
	);
	// What the selected node's expressions complete and preview against: the
	// items its last run received (or, before it ran, those it would), and the
	// server's evaluation of a template for one of them.
	const selectedFieldPaths = $derived.by(() => {
		if (!selectedNodeID) return [];
		const recorded = previewFieldPaths(selectedLastRun ? selectedLastRun.input : selectedExpectedInput?.value);
		if (recorded.length > 0) return recorded;
		return (displayed.connections ?? [])
			.filter((connection) => connection.kind === 'main' && connection.target.nodeId === selectedNodeID)
			.flatMap(({ source }) => declaredFieldPaths((displayed.nodes ?? []).find((node) => node.id === source.nodeId)));
	});
	const selectedExpressionPreview = $derived.by((): ExpressionPreviewSource | undefined => {
		if (!selectedNodeID) return undefined;
		if (!lastRun) return 'not-run';
		if (!selectedLastRun) {
			// Not run yet: evaluated where its input would come from.
			const behind = selectedExpectedInput?.behind;
			const items = previewItemCount(selectedExpectedInput?.value);
			if (!behind || items === 0) return 'not-run';
			const group = lastRunGroups.get(behind.nodeID) ?? [];
			const source = preferredNodeRun(group);
			const run = source ? evaluationRunNumber(group, source) : undefined;
			return run === undefined ? 'not-run' : { items, evaluate: runEvaluator(lastRun.id, behind.nodeID, run, behind.output) };
		}
		if (selectedLastRun.status === 'skipped') return 'not-run';
		const items = previewItemCount(selectedLastRun.input);
		// A trigger receives nothing: there is no item for $json to be.
		if (items === 0) return undefined;
		// The server counts runs its own way (no pruned rows, retries merged).
		const run = evaluationRunNumber(lastRunGroups.get(selectedNodeID) ?? [], selectedLastRun);
		if (run === undefined) return 'not-run';
		return { items, evaluate: runEvaluator(lastRun.id, selectedNodeID, run) };
	});
	let lastRunOpen = $state(true);
	const showAiLogs = $derived(!previewing && (aiLog.calls.size > 0 || hasAiNodes(displayed.connections)));
	// A chat model or tool attached to an agent shows the agent's calls
	// through it rather than the descriptor its own row holds.
	const selectedAttached = $derived(selectedNodeID ? subNodeCalls(displayed.connections, selectedNodeID) : null);
	// Whether the selected part is in a step's slot, whatever its kind.
	const selectedInSlot = $derived((displayed.connections ?? []).some((connection) => connection.source.nodeId === selectedNodeID && connection.kind !== 'main'));
	const selectedSubCallIds = $derived(selectedAttached && selectedNode ? callIdsOfSubNode(aiLog, selectedAttached, selectedNode.name) : []);

	function runNodeName(id: string): string {
		return (runGraph.nodes ?? []).find((node) => node.id === id)?.name ?? id;
	}

	/**
	 * n8n's "Execute step" and "Execute previous nodes": runs up to one node.
	 * It starts the way the last run did, so the server can feed that run's
	 * outputs where they still hold and execute only what changed. After a reload
	 * the editor knows of no run, and that run's trigger may be gone or lead
	 * elsewhere: then no trigger is named, and the server picks where to start. It
	 * names no input either way, and gets that run's.
	 *
	 * A webhook trigger run by itself asks for the request, as Execute does, and
	 * so does the first step run of a workflow that only a webhook starts: with
	 * no run before it, the step would be given an empty one.
	 */
	async function runStep(nodeID: string, mode: 'inclusive' | 'exclusive'): Promise<void> {
		if (!canRunStep) return;
		const destination: StepDestination = { destinationNodeId: nodeID, destinationMode: mode };
		const unfed = keptRun !== undefined && !lastRun && !keptRun.read();
		const asked = isTriggerStep(nodeID) ? nodeID : undefined;
		const trigger = asked || unfed ? sampleInputTrigger(displayed.nodes ?? [], definitions, asked, displayed.pinData) : undefined;
		if (trigger && startLeadsTo(displayed, trigger.id, nodeID)) {
			askForSample(trigger, destination);
			return;
		}
		const started = lastRun?.triggerNodeId;
		const triggerNodeId = started && startLeadsTo(displayed, started, nodeID) ? started : undefined;
		try {
			await trackedRun({ ...destination, ...(triggerNodeId ? { triggerNodeId } : {}) });
		} catch {
			// The host records runError; a step run must not become an unhandled rejection.
		}
	}

	function isTriggerStep(nodeID: string): boolean {
		return executableTriggerNodes(displayed.nodes ?? [], definitions).some((node) => node.id === nodeID);
	}

	function askForSample(trigger: WorkflowNode, destination?: StepDestination): void {
		const fields = trigger.type === FORM_TRIGGER_TYPE ? formSampleFields(trigger) : null;
		const stored = storedSampleInput(workflowId, trigger.name);
		sampleEditor = { triggerID: trigger.id, name: trigger.name, initial: stored ?? (fields ? undefined : defaultSampleInput()), fields, destination };
	}

	/**
	 * The toolbar's Execute. A run that starts at a webhook trigger asks for the
	 * request first (FEAT-bfrkyk): running it with an empty item reported a
	 * green run built on no data. Hosts driving `runDraft` keep the direct run,
	 * since nobody is at the editor to answer a dialog.
	 */
	function execute(): void {
		if (hideRun || running || previewing) return;
		const intent = executeIntent(displayed.nodes ?? [], definitions, selectedNodeIDs);
		if (intent.action === 'run') {
			const trigger = sampleInputTrigger(displayed.nodes ?? [], definitions, intent.triggerNodeId, displayed.pinData);
			// A step with a required field left empty refuses the run whatever the
			// request is, so that is said first, not after the request is typed.
			if (trigger && requiredIssues.length === 0) {
				askForSample(trigger);
				return;
			}
		}
		void run();
	}

	// The address of a workflow that is not active can take one request, kept as
	// the sample. The server reads the saved trigger, so edits are saved first.
	const sampleListen = $derived.by(() => {
		const triggerID = sampleEditor?.triggerID;
		if (!triggerID || !workflowId || active || (dirty && (locked || hideSave)) || !canListen(draft.nodes?.find((node) => node.id === triggerID))) return null;
		return { workflowId, nodeId: triggerID, onPrepare: savedForListening };
	});
	async function savedForListening(): Promise<boolean> {
		if (!dirty) return true;
		await save();
		await tick();
		return !dirty;
	}

	async function runSample(text: string, input: Record<string, unknown>): Promise<void> {
		const sample = sampleEditor;
		if (!sample) return;
		sampleEditor = null;
		storeSampleInput(workflowId, sample.name, text);
		try {
			await trackedRun({ ...sample.destination, triggerNodeId: sample.triggerID, input });
		} catch {
			// The host records runError; Execute must not become an unhandled rejection.
		}
	}

	async function run(): Promise<ExecutionResource | void> {
		if (hideRun || running || previewing) return;
		const intent = executeIntent(displayed.nodes ?? [], definitions, selectedNodeIDs);
		// A chat-only graph runs from its chat; with that trigger disabled there
		// is none, and the run goes to the server, which refuses it as it does
		// any graph whose triggers are all disabled.
		if (intent.action === 'open-chat' && showChat) {
			openChat();
			return;
		}
		try {
			const triggerNodeId = intent.action === 'run' ? intent.triggerNodeId : undefined;
			return await trackedRun(triggerNodeId ? { triggerNodeId } : undefined);
		} catch {
			// The host records runError; Execute must not become an unhandled rejection.
			return undefined;
		}
	}

	const chatNodes = $derived((displayed.nodes ?? []).map((node) => ({ id: node.id, name: node.name, type: node.type, parameters: node.parameters })));
	const chatMemory = $derived(chatHasMemory(displayed.nodes, displayed.connections));

	async function loadChatRun(executionId: string): Promise<ExecutionResource> {
		const response = await getExecution(executionId, SHOWN_RUN);
		if (response.status !== 200) throw new Error(m.workflows_unexpected_execution());
		return response.data;
	}

	/** A run of the chat that was still going when the page was reloaded: followed on, not started. */
	async function followChatRun(executionId: string, onEvent: (event: ExecutionEvent) => void): Promise<ExecutionResource> {
		const execution = await trackedRun({ follow: executionId, onEvent, chat: true });
		if (!execution) {
			throw new Error(m.workflows_run_watch_stopped());
		}
		return execution;
	}

	async function sendChat(payload: ChatSendPayload, onEvent: (event: ExecutionEvent) => void, onQueued: (executionId: string) => void): Promise<ExecutionResource> {
		const trigger = chatTrigger;
		if (!trigger) {
			throw new Error(m.editor_chat_send_failed({ error: m.editor_chat_last_node() }));
		}
		// The chat tests what is on the canvas, as n8n's does: unsaved edits are
		// saved first rather than silently chatting with the previous revision.
		if (dirty) {
			await save();
			await tick();
			if (dirty || gone) throw new Error(m.editor_chat_save_failed());
		}
		const execution = await trackedRun({ triggerNodeId: trigger.id, input: payload, onEvent, onQueued, chat: true });
		if (!execution) {
			throw new Error(m.editor_chat_send_failed({ error: m.workflows_run_watch_stopped() }));
		}
		return execution;
	}

	/**
	 * The Chat panel's answer to a run waiting on a Respond to Chat node: the
	 * run it already started goes on, so nothing is saved first (an edit made
	 * while it waited is the next run's).
	 */
	async function replyChat(executionId: string, payload: ChatSendPayload, onEvent: (event: ExecutionEvent) => void, after: number, until?: string): Promise<ExecutionResource> {
		const execution = await trackedRun({ chatReply: { executionId, sessionId: payload.sessionId, chatInput: payload.chatInput, after, until }, onEvent, chat: true });
		if (!execution) {
			throw new Error(m.editor_chat_send_failed({ error: m.workflows_run_watch_stopped() }));
		}
		return execution;
	}

	/**
	 * A run left waiting for a chat that was reset or left: nobody will answer
	 * it. Leaving, the request is keepalive, so it outlives the page.
	 */
	async function abandonChat(executionId: string, leaving = false): Promise<void> {
		const response = await cancelExecution(executionId, leaving ? { keepalive: true } : undefined);
		if (response.status === 202) onChatRunCancelled?.(response.data);
	}

	async function toggleActivation() {
		if (!canActivate || activating) return;
		if (active) {
			await onDeactivate?.();
			return;
		}
		if (activationBlockedByDirty) return;
		await onActivate?.();
	}

	/**
	 * Saves what is on the canvas when it has to, then makes it the revision
	 * the active workflow runs: the one step from "I changed it" to "customers
	 * meet the change". A save that did not take publishes nothing.
	 */
	async function publishLatest() {
		if (!onPublishLatest || activating || saving) return;
		if (dirty) {
			if (locked) return;
			await save();
			await tick();
			if (dirty) return;
		}
		await onPublishLatest();
	}
</script>

<svelte:window onkeyup={onCanvasKeyup} onkeydown={handleShortcut} />

<!-- What the selected node recorded in the last run from this editor: the
     execution page's own data view, under the node's parameters. -->
{#snippet lastRunSection(compact: boolean)}
	{#if selectedNode && selectedLastRun}
		<!-- In the side rail it takes up to half the height; in the narrow
		     properties dialog, whose height is only capped, a percentage has
		     nothing to resolve against, so it gets a fixed cap instead. -->
		<section data-testid="node-last-run" aria-label={m.editor_last_run_aria({ name: selectedNode.name })} class="flex min-h-0 shrink-0 flex-col border-t border-border {compact ? 'max-h-48' : 'max-h-[55%]'}">
			<h2 class="contents">
			<button type="button" class="flex h-7 w-full shrink-0 items-center gap-2 px-2 text-left text-xs font-medium hover:bg-muted" aria-expanded={lastRunOpen} onclick={() => (lastRunOpen = !lastRunOpen)}>
				{#if lastRunOpen}<ChevronDown aria-hidden="true" class="size-3.5 text-muted-foreground" />{:else}<ChevronRight aria-hidden="true" class="size-3.5 text-muted-foreground" />{/if}
				<span>{m.editor_last_run()}</span>
				<!-- On its own ground: over the hovered row its words fell to 4:1. -->
				<span class="inline-flex rounded-full bg-card"><StatusBadge status={selectedLastRun.status} /></span>
			</button>
			</h2>
			{#if lastRunOpen}
				<div class="min-h-0 space-y-3 overflow-y-auto px-2 pb-2">
					{#if selectedLastRuns.length > 1}
						<RunSelector name={selectedNode.name} index={lastRunIndex} total={selectedLastRuns.length} onSelect={(index) => (lastRunPick = index)} />
					{/if}
					{#if selectedAttached && selectedSubCallIds.length > 0}
						<section data-testid="sub-node-calls" class="space-y-2">
							<h3 class="text-xs font-medium">{selectedAttached.kind === 'tool' ? m.executions_ai_calls_of_tool() : m.executions_ai_calls_of_model()}</h3>
							<AiCallBrowser log={aiLog} layout="stack" groups={[{ key: selectedNode.id, name: selectedNode.name, roots: selectedSubCallIds, flat: true }]} />
						</section>
						<details>
							<summary class="cursor-pointer text-xs text-muted-foreground underline-offset-4 hover:underline">{m.executions_ai_node_config()}</summary>
							<div class="mt-3 space-y-3"><NodeRunData run={selectedLastRun} nodeKey={selectedNode.id} executionId={lastRun?.id ?? null} /></div>
						</details>
					{:else}
						<NodeRunData run={selectedLastRun} nodeKey={selectedNode.id} executionId={lastRun?.id ?? null} trigger={isTriggerNode(selectedNode, definitions)} />
					{/if}
				</div>
			{/if}
		</section>
	{/if}
{/snippet}

{#snippet saveHint()}
	{#if asksForSave && !locked && !hideSave}<PanelSaveHint {saving} mac={macKeys} onSave={saveByHand} />{/if}
{/snippet}

{#snippet dismissNote(dismiss: () => void)}
	<button type="button" class="-mr-1 grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1" title={m.editor_dismiss()} aria-label={m.editor_dismiss()} onclick={dismiss}>
		<X aria-hidden="true" class="size-3.5" />
	</button>
{/snippet}

<section bind:this={editorSection} data-workflow-editor onpaste={onPaste} class="relative flex h-full min-h-0 flex-col bg-background" aria-label={m.editor_aria_label()}>
	{#snippet workflowTitle()}
		<WorkflowTitle name={draft.name} editable={!locked} onRename={renameDraft} />
	{/snippet}
	<!-- One row, and two on a phone that has a name to show: what the workflow
	     is and whether it is on stay in sight, and the tools under them scroll
	     sideways if they must. -->
	<header class="flex h-10 shrink-0 items-center gap-1 overflow-x-auto border-b border-border bg-card px-2 {header ? 'max-sm:h-19 max-sm:flex-wrap max-sm:content-center max-sm:gap-y-0 max-sm:overflow-x-hidden' : 'max-sm:overflow-x-hidden'}">
		{#if header}
			{@render header(workflowTitle)}
			<span aria-hidden="true" class="mx-1 hidden h-4 w-px shrink-0 bg-border sm:block"></span>
		{/if}
		<div class="{header ? 'order-last flex w-full items-center gap-1 overflow-x-auto py-1 sm:order-none sm:contents sm:overflow-visible' : 'flex min-w-0 items-center gap-1 overflow-x-auto py-1 sm:contents sm:overflow-visible'}" data-testid="toolbar-tools">
		{#if !locked}
			<button type="button" data-testid="toolbar-add-step" class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border border-border px-2 text-xs font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2" title={withShortcut(m.editor_add_step(), 'add-step', macKeys)} aria-label={m.editor_add_step()} aria-keyshortcuts={ariaKeyShortcuts('add-step', macKeys)} onclick={openPickerForSelection}>
				<Plus aria-hidden="true" class="size-3.5" /><span class="hidden sm:inline">{m.editor_add_step()}</span>
			</button>
		{/if}
		{#if !locked}
			<button type="button" class="grid size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 disabled:opacity-40" disabled={!canUndo} title={withShortcut(m.editor_undo(), 'undo', macKeys)} aria-label={m.editor_undo()} aria-keyshortcuts={ariaKeyShortcuts('undo', macKeys)} data-testid="undo-toolbar" onclick={undo}>
				<Undo2 aria-hidden="true" class="size-3.5" />
			</button>
			<button type="button" class="grid size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 disabled:opacity-40" disabled={!canRedo} title={withShortcut(m.editor_redo(), 'redo', macKeys)} aria-label={m.editor_redo()} aria-keyshortcuts={ariaKeyShortcuts('redo', macKeys)} data-testid="redo-toolbar" onclick={redo}>
				<Redo2 aria-hidden="true" class="size-3.5" />
			</button>
		{/if}
		{#if !locked && !hideSave}
			<!-- Save is the toolbar's one filled button, and only while there is
			     something to save: once the draft is stored it drops back to an
			     outline, so the canvas Execute is the only filled control left.
			     On a narrow screen it says so in words while there is. -->
			<button type="button" data-testid="toolbar-save" data-filled={saveFilled ? '' : undefined} class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-2 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 disabled:cursor-not-allowed {saveFilled ? 'border-transparent bg-primary text-primary-foreground hover:bg-(--kf-accent-hover) active:bg-(--kf-accent-press)' : 'border-border hover:bg-muted disabled:opacity-40'}" disabled={!dirty || saving} title={saving ? m.editor_saving() : withShortcut(m.common_save(), 'save', macKeys)} aria-label={saving ? m.editor_saving() : m.common_save()} aria-keyshortcuts={ariaKeyShortcuts('save', macKeys)} onclick={() => void saveByHand()}>
				<Save aria-hidden="true" class="size-3.5" /><span class={dirty || saving ? '' : 'hidden sm:inline'}>{saving ? m.editor_saving() : m.common_save()}</span>
			</button>
		{/if}
		{#if !hideRun && testRunsOnly}
			<!-- The host decided it, so this says so and is not a control: a label
			     without the icon and the height the buttons beside it have, since
			     with them it read as a button that did nothing. -->
			<span data-testid="toolbar-test-runs" class="shrink-0 cursor-default rounded-full bg-muted px-2 py-1 text-2xs whitespace-nowrap text-muted-foreground" title={m.editor_test_runs_only()}>{m.editor_test_runs_badge()}</span>
		{:else if !hideRun && offersTestMode}
			<button type="button" role="switch" data-testid="toolbar-test-runs" class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-2 text-xs transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 {testRuns ? 'border-(--kf-selection) bg-(--kf-selection)/10 text-(--kf-accent-text)' : 'border-border hover:bg-muted'}" aria-checked={testRuns} title={testRuns ? m.editor_test_runs_on() : m.editor_test_runs_off()} onclick={() => (testMode = !testMode)}>
				<FlaskConical aria-hidden="true" class="size-3.5" /><span class="sr-only lg:not-sr-only">{m.editor_test_runs()}</span>
				<span aria-hidden="true" class="relative h-3 w-5 rounded-full transition-colors {testRuns ? 'bg-(--kf-selection)' : 'bg-muted-foreground/40'}"><span class="absolute top-0.5 size-2 rounded-full bg-background transition-[left] {testRuns ? 'left-2.5' : 'left-0.5'}"></span></span>
			</button>
		{/if}
		{#if !hideRun && toolbarRun}
			<!-- Running is refused while a past revision is on screen: the run
			     would execute the saved draft, not the graph being looked at,
			     which is the one thing a preview must never be mistaken for.
			     The filled Execute is the one at the bottom of the canvas; this
			     one stays for the keyboard and for hosts that hide the canvas
			     button's space, so it stays outlined: the toolbar's one filled
			     button is Save, while there are changes to save. -->
			<button type="button" data-testid="toolbar-run" class="hidden h-7 sm:inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-md border border-border px-2 text-xs font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 disabled:cursor-not-allowed disabled:opacity-40" title={withShortcut(m.editor_execute(), 'execute', macKeys)} aria-keyshortcuts={ariaKeyShortcuts('execute', macKeys)} disabled={running || previewing} aria-describedby={dirty ? 'run-unsaved-hint' : undefined} onclick={execute}>
				<Play aria-hidden="true" class="size-3.5" />{running ? m.editor_running() : m.editor_execute()}
			</button>
		{/if}
		{#if header}
			<!-- Dashboard-only: embed hosts own execution UX via host events. -->
			{#if workflowId}
				<WorkflowViewTabs {workflowId} current="editor" />
			{:else}
				<a href="/executions" data-testid="open-executions" class="grid size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2" title={m.editor_open_executions()} aria-label={m.editor_open_executions()}>
					<Activity aria-hidden="true" class="size-3.5" />
				</a>
			{/if}
		{/if}
		{#if header && !locked}
			<button type="button" class="grid size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2" title={m.editor_settings_open()} aria-label={m.editor_settings_open()} aria-haspopup="dialog" aria-expanded={settingsOpen} data-testid="workflow-settings-toolbar" onclick={() => (settingsOpen = true)}>
				<Settings aria-hidden="true" class="size-3.5" />
			</button>
		{/if}
		{#if history}
			<button type="button" class="grid size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2" title={m.editor_history()} aria-label={m.editor_history()} aria-haspopup="dialog" aria-expanded={historyOpen} onclick={() => (historyOpen = true)}>
				<History aria-hidden="true" class="size-3.5" />
			</button>
		{/if}
		{#if hasStaging}
			{@const live = staging.data?.active ? staging.data.staged : undefined}
			<button type="button" class="relative grid size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2" title={live ? m.staging_open_live({ revision: live.revision }) : m.staging_open()} aria-label={live ? m.staging_open_live({ revision: live.revision }) : m.staging_open()} aria-haspopup="dialog" aria-expanded={stagingOpen} data-testid="open-staging" onclick={() => (stagingOpen = true)}>
				<Layers2 aria-hidden="true" class="size-3.5" />
				{#if live}<span aria-hidden="true" class="absolute -top-0.5 -right-0.5 size-2 rounded-full border border-background bg-(--kf-info)"></span>{/if}
			</button>
		{/if}
		<!-- Not on a phone, which has no keys to learn; nor is the toolbar's
		     Execute above, whose twin is on the canvas in reach of a thumb. The
		     room goes to the workflow's name. -->
		<button type="button" class="hidden size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 sm:grid" title={withShortcut(m.editor_keyboard_shortcuts(), 'help', macKeys)} aria-label={m.editor_keyboard_shortcuts()} aria-keyshortcuts={ariaKeyShortcuts('help', macKeys)} aria-haspopup="dialog" aria-expanded={shortcutsOpen} onclick={() => (shortcutsOpen = true)}>
			<Keyboard aria-hidden="true" class="size-3.5" />
		</button>

		{#if !locked && selectedEdgeID && !selectedNodeID}
			<button type="button" class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md px-2 text-xs font-medium text-destructive transition-colors hover:bg-destructive/10 focus-visible:outline-2 focus-visible:outline-offset-2" aria-label={m.editor_delete_connection()} onclick={removeSelectedConnection}>
				<Trash2 aria-hidden="true" class="size-3.5" />{m.workflows_delete()}
			</button>
		{/if}
		</div>
		<span class="ml-auto flex shrink-0 items-center gap-1 pr-1 text-2xs text-muted-foreground" aria-live="polite">
			<!-- Whether the workflow is live is the state an activation notice is
			     about, so it is stated here rather than left to be inferred from
			     the button's label. -->
			{#if canActivate}
				<!-- One switch turns the workflow on and off; the word beside it
				     is the state, so nothing has to be read off an icon. -->
				<label class="inline-flex items-center gap-2" title={activating ? (active ? m.workflows_deactivating() : m.workflows_activating()) : active ? m.workflows_deactivate() : m.workflows_activate()}>
					<span class="inline-flex items-center gap-1 whitespace-nowrap {triggerFails ? 'text-destructive' : active ? 'text-success' : ''}" title={triggerFails ? m.trigger_active_failing() : undefined}>
						{#if triggerFails}<PlugZap aria-hidden="true" class="size-3.5" />{/if}{active ? m.workflows_state_active() : m.editor_state_inactive()}
					</span>
					<Switch
						size="sm"
						bind:checked={() => active, () => void toggleActivation()}
						disabled={activating || activationBlockedByDirty}
						aria-label={m.editor_active_switch()}
						aria-describedby={activationBlockedByDirty ? 'save-first-hint' : undefined}
						data-testid="editor-active-switch"
					/>
				</label>
				<span aria-hidden="true" class="mx-1 h-3 w-px bg-border"></span>
			{/if}
			{#if dirty && !locked}<span aria-hidden="true" class="size-1.5 rounded-full bg-warning"></span>{/if}
			<span class="hidden whitespace-nowrap sm:inline">{canvasStatus}</span>
			<span class="sr-only sm:hidden">{canvasStatus}</span>
		</span>
		{#if dirty}<span id="save-first-hint" class="sr-only">{m.editor_save_first_hint()}</span><span id="run-unsaved-hint" class="sr-only">{m.editor_run_unsaved_hint()}</span>{/if}
	</header>

	{#if notLive && !previewing}
		<!-- "Active" and "All changes saved" were both true while production kept
		     running the revision before the save, and nothing said so. It stays
		     while the canvas has new edits too, so the canvas does not jump each
		     time an edit is made and saved. The toolbar's live region announces it. -->
		<div data-testid="not-live-note" class="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-warning/30 bg-warning/10 px-3 py-1 text-xs">
			<span class="min-w-0 flex-1 basis-48">{dirty ? m.editor_not_live_note_dirty() : m.editor_not_live_note()}</span>
			{#if onPublishLatest}
				<button type="button" data-testid="publish-latest" class="shrink-0 rounded-md border border-border bg-background px-2 py-0 font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 disabled:cursor-not-allowed disabled:opacity-60" disabled={activating || saving || (dirty && locked)} onclick={() => void publishLatest()}>
					{activating ? m.editor_publishing_latest() : dirty ? m.editor_save_and_publish_latest() : m.editor_publish_latest()}
				</button>
			{/if}
		</div>
	{/if}
	{#if saveConflict}
		<!-- Both answers are offered because the editor cannot choose: keeping
		     this draft may overwrite a colleague's, and reloading discards the
		     user's own edits. -->
		<div role="alert" class="flex shrink-0 flex-wrap items-center gap-2 border-b border-warning/30 bg-warning/10 px-3 py-1 text-xs">
			<span class="min-w-0 flex-1">{m.editor_conflict_notice()}</span>
			<button type="button" class="shrink-0 rounded-md border border-border bg-background px-2 py-0 font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1" onclick={() => onReloadConflict?.()}>{m.workflows_reload_theirs()}</button>
			<button type="button" class="shrink-0 rounded-md border border-border bg-background px-2 py-0 font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1" onclick={() => onOverwriteConflict?.(toWorkflowInput(draft))}>{m.editor_save_mine_anyway()}</button>
		</div>
	{/if}
	<!-- One banner per failure: a conflict is explained above, and the server's
	     detail under it only added the two revision ids. -->
	{#if shownSaveError(saveError, saveConflict)}
		<p role="alert" class="shrink-0 border-b border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{m.editor_save_failed({ error: localizeServerMessage(saveError ?? '') })}</p>
	{/if}
	<!-- A failed activation is a failure, not a notice: the workflow is not
	     listening, and it belongs in the destructive register beside the other
	     things that did not happen. -->
	{#if activationError && !activationIssuesListed}
		<p role="alert" class="shrink-0 border-b border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{m.workflows_activation_failed({ message: activationError })}</p>
	{/if}
	<ActivationNotices {notices} onDismiss={(key) => onDismissNotice?.(key)} />
	<TriggerNotes notes={shownTriggerNotes} canShow={hasNode} onShow={(nodeID) => void focusNode(nodeID)} onDismiss={(key) => (dismissedTriggerNotes = [...dismissedTriggerNotes, key])} />

	<!-- A preview looks exactly like the editor, so it has to say that it is one
	     and offer the way back in the same breath. Without this strip the only
	     signal is that every control quietly stopped working. -->
	{#if preview}
		<div role="status" class="flex shrink-0 items-center gap-2 border-b border-info/25 bg-(--kf-info-subtle) px-3 py-1 text-xs">
			<History aria-hidden="true" class="size-3.5 shrink-0 text-info" />
			<span class="min-w-0 flex-1 truncate">{m.editor_previewing_note({ revision: preview.revision })}</span>
			<button type="button" class="shrink-0 rounded-md border border-border bg-background px-2 py-0 text-xs font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1" onclick={() => (preview = null)}>
				{m.versions_back_to_draft()}
			</button>
		</div>
	{/if}

	<div class="relative flex min-h-0 flex-1 flex-col overflow-x-clip lg:grid" style={showInspector || selectedUncatalogued ? `grid-template-columns: minmax(0,1fr) ${railWidth.px}px` : 'grid-template-columns: minmax(0,1fr)'}>
		<!-- tabindex makes this a place focus can land after a node is deleted; -1
		     keeps it out of the tab sequence.
		     will-change keeps the canvas on a compositor layer of its own: without
		     it, a panel that animates over the canvas (the node picker) had every
		     tile under it painted again as it opened, which on 300 nodes stalled
		     its entrance (FEAT-ys734v AC2). opacity rather than transform, which
		     would also make this the containing block of fixed descendants. -->
		<div class="flex min-h-0 flex-1 flex-col">
		<div bind:this={canvasRegion} bind:clientWidth={canvasWidth} bind:clientHeight={canvasHeight} tabindex="-1" onpointerdowncapture={() => (canvasPressed = true)} onfocusin={walk.enter} class="focus-region relative min-h-0 flex-1 overflow-hidden will-change-[opacity]" data-testid="workflow-canvas" data-large-canvas={(displayed.nodes?.length ?? 0) > LARGE_CANVAS_NODES ? '' : undefined}>
			<!-- The view follows the keyboard in keyboard-walk.ts: the library's own
			     pan on focus came a moment later and took the view elsewhere.
			     Selection must not reorder the canvas: a sticky note selected with
			     the default elevation jumped above the steps it groups and hid
			     them, and its own ring is visible without the lift.
			     Where a selected step's panel covers the canvas, moving a step
			     does not select it. The click does then, so one whose pointer slips
			     a few pixels has to count as a click. -->
			<SvelteFlow
				bind:nodes
				bind:edges
				{nodeTypes}
				{edgeTypes}
				fitView
				fitViewOptions={{ padding: fitPadding(), maxZoom: 1 }}
				minZoom={MIN_ZOOM}
				maxZoom={MAX_ZOOM}
				panOnScroll
				zoomActivationKey={ZOOM_KEYS}
				elevateNodesOnSelect={false}
				onlyRenderVisibleElements
				autoPanOnNodeFocus={false}
				nodesDraggable={!locked}
				selectNodesOnDrag={!narrow.current}
				nodeClickDistance={narrow.current ? 6 : 1}
				nodesConnectable={!locked}
				deleteKey={locked ? null : CANVAS_DELETE_KEYS}
				isValidConnection={(connection) => canConnect(connection, draft.nodes ?? [], definitions, movedEdge ? (draft.connections ?? []).filter((held) => held.id !== movedEdge) : (draft.connections ?? []))}
				onconnect={onConnect}
				onconnectstart={onConnectStart}
				onconnectend={onConnectEnd}
				onreconnectstart={(_event, edge) => (movedEdge = edge.id)}
				onreconnect={(edge, connection) => moveConnection(edge.id, connection)}
				onreconnectend={() => (movedEdge = null)}
				ondelete={onDelete}
				onnodedragstop={syncCanvas}
				onselectionchange={onSelectionChange}
				onnodecontextmenu={onNodeContextMenu}
				onselectioncontextmenu={onSelectionContextMenu}
				onedgecontextmenu={({ edge, event }) => showCanvasMenu(event, edge.id)}
				onpanecontextmenu={({ event }) => showCanvasMenu(event, null)}
				onmovestart={(event) => {
					if (event) {
						viewUnderway = null;
						tidyViews.letGo();
					}
					// A pan or zoom moves the node out from under its menu.
					if (nodeMenu) closeNodeMenu({ restoreFocus: false, onCanvas: true });
					if (canvasMenu) closeCanvasMenu({ restoreFocus: false });
					if (connectMenu) closeConnectMenu({ restoreFocus: false });
				}}
				ariaLabelConfig={ariaLabels}
				onpaneclick={() => onSelectionChange({ nodes: [], edges: [] })}
			>
				<!-- The dot colour comes from --kf-grid-dot (app.css), tuned per theme to read without competing with edges. -->
				<Background variant={BackgroundVariant.Dots} gap={16} size={1.5} />
				<EditorControls locked={locked} onFit={showWhole} onTidy={tidyUp} />
				<!-- Svelte Flow owns the viewport and only a component inside it can
				     read that context; this hands the editor the handful of calls it
				     needs and renders nothing. -->
				<CanvasBridge onReady={(next) => (flow = next)} />
				<!-- A minimap over a few nodes is noise; on a 63-node import it is
				     the only way to know where you are. Bottom-right as in n8n: in
				     the controls' corner it covered zoom, fit and tidy. It gives way
				     to the run buttons in a canvas too short to lift them over it. -->
				{#if minimapShown && runButtons.minimap}
					<MiniMap
						position="bottom-right"
						width={MINIMAP_WIDTH}
						height={MINIMAP_HEIGHT}
						style="margin-bottom: {MINIMAP_BOTTOM}px"
						pannable
						zoomable
						ariaLabel={m.editor_minimap_aria()}
						bgColor="var(--card)"
						maskColor="color-mix(in oklch, var(--background) 70%, transparent)"
						nodeColor="var(--border)"
						nodeStrokeWidth={2}
					/>
				{/if}
				{#if renameTarget}
					{@const renaming = (displayed.nodes ?? []).find((node) => node.id === renameTarget)}
					{#if renaming}
						<!-- Rendered in the flow's own coordinate space so the field sits on
						     the tile it renames, at whatever zoom the user is at. -->
						<ViewportPortal target="front">
							<div class="nodrag nopan absolute" style={`left: ${renaming.position.x - 60}px; top: ${renaming.position.y - 8}px; width: 10rem`}>
								<label class="sr-only" for="node-rename-input">{m.editor_node_name_label()}</label>
								<input
									id="node-rename-input"
									bind:this={renameInput}
									bind:value={renameValue}
									class="h-7 w-full rounded-md border border-(--kf-selection) bg-background px-2 text-xs shadow-md"
									onkeydown={(event) => {
										if (event.key === 'Enter') {
											event.preventDefault();
											commitRename();
										}
										if (event.key === 'Escape') {
											event.preventDefault();
											renameTarget = null;
											restoreFocus();
										}
									}}
									onblur={commitRename}
								/>
							</div>
						</ViewportPortal>
					{/if}
				{/if}
			</SvelteFlow>

			{#if nodeMenu && nodeMenuEntries.length > 0 && canvasRegion}
				<NodeContextMenu
					at={nodeMenu.at}
					area={{ width: canvasWidth, height: canvasHeight }}
					items={nodeMenuEntries}
					label={nodeMenuName}
					mac={macKeys}
					onSelect={runNodeMenuAction}
					onClose={closeNodeMenu}
				/>
			{:else if connectMenu && connectEntries.length > 0}
				<NodeContextMenu at={connectMenu.at} area={{ width: canvasWidth, height: canvasHeight }} items={connectEntries} label={m.canvas_menu_connect()} mac={macKeys} onSelect={runConnectMenu} onClose={closeConnectMenu} />
			{:else if canvasMenu?.edgeID}
				<NodeContextMenu at={canvasMenu.at} area={{ width: canvasWidth, height: canvasHeight }} items={wireMenuItems(locked)} label={m.canvas_menu_aria_wire()} mac={macKeys} onSelect={runWireMenuAction} onClose={closeCanvasMenu} />
			{:else if canvasMenu}
				<NodeContextMenu at={canvasMenu.at} area={{ width: canvasWidth, height: canvasHeight }} items={paneMenuItems(locked, (displayed.nodes?.length ?? 0) === 0)} label={m.canvas_menu_aria_canvas()} mac={macKeys} onSelect={runPaneMenuAction} onClose={closeCanvasMenu} />
			{/if}

			{#if !hideRun && (displayed.nodes?.length ?? 0) > 0}
				<!-- Bottom centre, where a workflow is run from: Execute, with the
				     toolbar's guards, and Open chat beside it when a chat trigger can
				     start the run. One of the two is the canvas's filled button. On a
				     canvas too narrow for them beside the minimap they sit above it,
				     and on one too short for that the minimap is not drawn.
				     Open chat is named by what it says, Open chat or Hide chat (WCAG
				     2.5.3), and aria-expanded says whether the chat is shown. -->
				<div class="pointer-events-none absolute inset-x-0 z-10 flex justify-center px-3" style:bottom="{runButtons.bottom}px">
				<div class="flex gap-2" bind:clientWidth={runButtonsWidth} bind:clientHeight={runButtonsHeight}>
					<!-- One button for one run: it starts it, and while it goes it stops
					     it, so focus and the pointer are already on it. A chat's run is
					     stopped here too. -->
					{#if !chatOnly || canStop}
						<button
							type="button"
							data-testid="canvas-execute"
							class="pointer-events-auto inline-flex h-7 pointer-coarse:h-8 items-center gap-2 rounded-full px-5 text-sm font-semibold transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 disabled:cursor-not-allowed disabled:opacity-40 aria-disabled:opacity-40 {canStop
								? 'border border-border bg-card text-foreground shadow-lg shadow-black/20 hover:bg-(--kf-hover)'
								: 'bg-primary text-primary-foreground shadow-lg shadow-black/40 hover:bg-(--kf-accent-hover) active:bg-(--kf-accent-press) disabled:hover:bg-primary'}"
							disabled={!canStop && (running || previewing)}
							aria-disabled={(canStop && stopping) || undefined}
							title={toolbarRun || canStop ? undefined : withShortcut(m.editor_execute_workflow(), 'execute', macKeys)}
							aria-keyshortcuts={toolbarRun || canStop ? undefined : ariaKeyShortcuts('execute', macKeys)}
							aria-describedby={dirty && !canStop ? 'run-unsaved-hint' : undefined}
							onclick={(event) => runPress.takes(event) && (canStop ? void stopRun() : execute())}
						>
							{#if canStop}
								<Square aria-hidden="true" class="size-4 text-destructive" />
								{stopping ? m.executions_stopping() : m.editor_stop_run()}
							{:else}
								<Play aria-hidden="true" class="size-4" />
								{running ? m.editor_running() : m.editor_execute_workflow()}
							{/if}
						</button>
					{/if}
					{#if showChat}
						<button
							type="button"
							data-testid="workflow-chat-button"
							class="pointer-events-auto inline-flex h-7 pointer-coarse:h-8 items-center gap-2 rounded-full px-5 text-sm font-semibold transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 {chatOnly && !chatShown
								? 'bg-primary text-primary-foreground shadow-lg shadow-black/40 hover:bg-(--kf-accent-hover) active:bg-(--kf-accent-press)'
								: 'border border-border bg-card text-foreground shadow-lg shadow-black/20 hover:bg-(--kf-hover)'}"
							aria-expanded={chatShown}
							aria-controls={chatShown ? 'logs-dock-body' : undefined}
							onclick={(event) => logsDock?.toggleChat(event.currentTarget)}
						>
							<MessageCircle aria-hidden="true" class="size-4" />
							{chatShown ? m.editor_chat_hide() : m.editor_chat_open()}
						</button>
					{/if}
				</div>
				</div>
			{/if}

			<!-- What an action or a run came to. Over the canvas, not above it: a
			     strip in the page's flow pushed every node down on each copy, and
			     back up on the next key. -->
			<!-- Every reason the workflow can't be saved, run or switched on, each
			     once and in one place, whoever found it: a save, a run, a publish.
			     Each opens the node it is about. -->
			<div class="pointer-events-none absolute inset-x-0 top-2 z-10 flex max-h-[calc(100%-1rem)] flex-col items-center gap-2 px-3">
			{#if problemsShown}
				<section class="pointer-events-auto flex max-h-48 min-h-0 w-full max-w-xl flex-col rounded-lg border border-destructive/40 bg-popover text-xs text-popover-foreground shadow-(--kf-shadow-2) animate-in fade-in-0 duration-(--kf-dur-base) ease-(--kf-ease-out)" aria-label={m.editor_validation_issues_aria()} data-testid="canvas-problems">
					<div class="flex shrink-0 items-center gap-2 py-1 pr-2 pl-3">
						<CircleX aria-hidden="true" class="size-3.5 shrink-0 text-destructive" />
						<p role="alert" class="min-w-0 flex-1 font-semibold leading-6">{problemsTitle}</p>
						{@render dismissNote(() => {
							hiddenProblems = problems;
							restoreFocus(canvasRegion);
						})}
					</div>
					<ul aria-label={m.editor_validation_issues_aria()} class="min-h-0 overflow-y-auto pb-2">
						<!-- Keyed by position as well as identity: the compiler can report two
						     issues for one node with the same code, and a duplicate key crashed
						     the render (each_key_duplicate) rather than showing both. -->
						{#each issues as issue, index (`${issue.code ?? ''}-${issue.nodeID ?? issue.connectionID ?? ''}-${index}`)}
							<li>
								{#if issue.nodeID || issue.connectionID}
									<button type="button" class="block w-full py-1 pr-3 pl-8 text-left leading-5 break-words underline decoration-border underline-offset-2 transition-colors hover:bg-muted hover:decoration-foreground focus-visible:outline-2 focus-visible:-outline-offset-2" onclick={() => focusValidationIssue(issue)}>{issue.message}</button>
								{:else}
									<p class="py-1 pr-3 pl-8 leading-5 break-words">{issue.message}</p>
								{/if}
							</li>
						{/each}
					</ul>
				</section>
			{/if}
			<!-- The status region is there before anything is said in it: one that
			     arrives together with its text is often not read out. A failure is
			     an alert, which is read when it appears. -->
			<div class="flex max-w-full flex-col items-center gap-2" data-testid={canvasMessage || runNoteShown ? 'canvas-notes' : undefined}>
				<div role="status" class="flex max-w-full flex-col items-center gap-2">
					{#if canvasMessage}
						<div class="{CANVAS_NOTE} items-center">
							<p class="min-w-0 break-words">
								{canvasMessage}
								{#if pasteReport && pasteReport.message === canvasMessage}
									<button type="button" class="ml-1 font-medium underline underline-offset-2" onclick={() => (pasteReportOpen = true)}>{m.editor_paste_report_open()}</button>
								{/if}
							</p>
							{@render dismissNote(() => (canvasMessage = null))}
						</div>
					{/if}
					{#if runNoteShown && !runError}{@render runNoteBox()}{/if}
				</div>
				{#if runNoteShown && lastRunWarnings.length > 0}
					<div class="pointer-events-auto max-h-32 w-full max-w-xl overflow-y-auto rounded-lg border border-warning/30 bg-popover text-popover-foreground shadow-(--kf-shadow-2)">
						<RunWarnings warnings={lastRunWarnings} nodes={document.nodes} onSelect={(nodeID) => focusNode(nodeID)} />
					</div>
				{/if}
				{#if runNoteShown && runError}
					<div role="alert" class="max-w-full {canvasMessage ? 'mt-2' : ''}">{@render runNoteBox()}</div>
				{/if}
			</div>
			</div>
			{#snippet runNoteBox()}
				<div class="{CANVAS_NOTE} items-start">
					{#if runError}
						<CircleX aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-destructive" />
					{:else if running}
						<LoaderCircle aria-hidden="true" class="mt-1 size-3.5 shrink-0 animate-spin text-info motion-reduce:animate-none" />
					{:else if lastRun?.status === 'succeeded'}
						<CircleCheck aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-success" />
					{/if}
					<p class="min-w-0 break-words">
						{#if runError}{m.editor_run_failed({ error: localizeServerMessage(runError) })}{:else}{runMessage}{#if stepsRan}{' '}{m.editor_run_steps_ran(stepsRan)}{/if}{/if}
						<!-- The run's page is the dashboard's: a framed editor has no way
						     there, so only the dashboard, which passes a header, links it.
						     In a tab of its own, so that reading a run never asks what
						     to do with unsaved changes. -->
						{#if header && lastExecutionId}
							<a class="ml-1 font-medium whitespace-nowrap text-(--kf-accent-text) underline underline-offset-2" href={`/executions/${lastExecutionId}`} target="_blank" rel="noopener" title={m.editor_view_execution_new_tab()}>{m.editor_view_execution()}<SquareArrowOutUpRight aria-hidden="true" class="ml-1 inline size-3.5 align-[-2px]" /><span class="sr-only"> ({m.editor_view_execution_new_tab()})</span></a>
						{/if}
						{#if runLog.asking?.url}
							<!-- The run waits for somebody: here is where they answer. -->
							<a class="ml-1 font-medium whitespace-nowrap text-(--kf-accent-text) underline underline-offset-2" href={runLog.asking.url} target="_blank" rel="noopener" data-testid="run-note-answer">{runLog.asking.question === undefined ? m.executions_open_form() : m.executions_open_review_page()}</a>
						{/if}
					</p>
					{@render dismissNote(() => (dismissedRunNote = runNote))}
				</div>
			{/snippet}

			{#if (displayed.nodes?.length ?? 0) === 0 && !locked}
				<div class="pointer-events-none absolute inset-0 grid place-items-center p-4">
					<div class="pointer-events-auto text-center">
						<button type="button" class="mx-auto grid h-17 w-17 place-items-center rounded-l-[2.125rem] rounded-r-lg border border-dashed border-border bg-card text-muted-foreground transition-colors hover:border-(--kf-selection) hover:text-(--kf-accent-text) focus-visible:outline-2 focus-visible:outline-offset-4" aria-label={m.editor_add_first_step()} onclick={() => openPicker(true)}>
							<Plus aria-hidden="true" class="size-5" />
						</button>
						<h2 class="mt-3 text-sm font-semibold">{m.editor_empty_title()}</h2>
						<p class="mt-1 max-w-56 text-xs leading-5 text-muted-foreground">{m.editor_empty_body()}</p>
					</div>
				</div>
			{/if}
		</div>
		{#if (showChat && chatTrigger) || showAiLogs}
			<LogsDock
				bind:this={logsDock}
				bind:revealed={dockRevealed}
				chatTriggerId={showChat && chatTrigger ? chatTrigger.id : null}
				{chatNodes}
				{workflowId}
				{chatOwner}
				{chatMemory}
				chatMemoryMinutes={chatMemoryMinutes(displayed.nodes, displayed.connections)}
				chatResponseNodes={chatRespondsWithNodes(chatTrigger)}
				{dirty}
				unsaved={asksForSave}
				{running}
				onSendChat={sendChat}
				onLoadChatRun={loadChatRun}
				onFollowChatRun={followChatRun}
				onReplyChat={replyChat}
				onAbandonChat={abandonChat}
				onFocusIssue={focusValidationIssue}
				readIssues={(found) => mergeRequiredIssues(found, requiredIssues, displayed, definitions, credentialTypeName).list}
				{aiLog}
				{runLog}
				nodes={displayed.nodes ?? []}
				connections={displayed.connections ?? []}
				{definitions}
				nodeName={runNodeName}
				selectedNodeId={selectedNodeID}
				onSelectNode={(nodeID) => void focusNode(nodeID)}
			/>
		{/if}
		</div>

		{#if inspectorShown}
			{@const shown = inspectorShown}
			<!-- While it leaves (see INSPECTOR_EXIT) it is out of the grid, over the
			     canvas's right edge, inert and hidden from assistive technology,
			     and clicks go through it to the canvas. -->
			<aside
				bind:this={inspectorRegion}
				tabindex="-1"
				class="focus-region hidden min-h-0 border-l border-border lg:block {inspectorLeaving ? `pointer-events-none absolute inset-y-0 right-0 z-20 ${INSPECTOR_EXIT}` : `relative ${INSPECTOR_ENTER}`}"
				style={inspectorLeaving ? `width: ${railWidth.px}px` : undefined}
				inert={inspectorLeaving}
				aria-hidden={inspectorLeaving ? 'true' : undefined}
				data-motion={inspectorLeaving ? 'exit' : 'enter'}
				data-testid="node-inspector"
				onmousedown={pressOnInspector}
				ondblclick={finishDoubleClickOnNode}
			>
				<RailGrip />
				<!-- `nokey`: Svelte Flow hears Delete anywhere on the page, and on a
				     button or a switch of the panel it is not meant for the step. On
				     the panel itself, focused as a step is added, it is. -->
				<div class="nokey flex h-full min-h-0 flex-col bg-card">
					{#if inspectorFilled}
						<div class="min-h-0 flex-1">
							<PropertiesPanel node={shown.node} definition={shown.definition} trigger={triggerStatuses.get(shown.node.id) ?? null} credentials={pickerCredentials} {credentialsLoaded} readOnly={locked} workflowID={document.id} savedNode={selectedSavedNode} {active} upstreamNodeNames={selectedUpstreamNames} {workflowNodeNames} upstreamFieldPaths={selectedFieldPaths} expressionPreview={selectedExpressionPreview} pinned={selectedPinned} attached={selectedInSlot} zone={workflowZone(draft)} onZone={(zone) => !locked && replaceDraft(withZone(draft, zone))} onOpenSettings={header && !locked ? () => (settingsOpen = true) : undefined} onChange={updateProperty} onRename={renameSelected} onCredentialChange={updateCredential} onCreateCredential={offerCredentialCreate ? createCredentialFor : undefined} onDisabledChange={setSelectedDisabled} onNoteChange={updateSelectedNote} onReplace={locked ? undefined : () => selectedNode && openPickerForReplace(selectedNode.id)} suggestedReplacement={selectedSuggestion?.displayName ?? null} />
						</div>
						{@render lastRunSection(false)}
						{#if shown.definition.version !== shown.node.typeVersion}
							<p class="shrink-0 border-t border-border px-3 py-1 text-2xs leading-4 text-muted-foreground">{m.editor_resolved_version({ stored: shown.node.typeVersion, resolved: shown.definition.version })}</p>
						{/if}
						{@render saveHint()}
					{/if}
				</div>
			</aside>
		{/if}
		{#if selectedUncatalogued && selectedNode}
			<aside tabindex="-1" class="focus-region relative hidden min-h-0 overflow-y-auto border-l border-border bg-card lg:block">
				<RailGrip />
				<section aria-label={m.editor_node_details_aria({ name: selectedNode.name })} class="flex h-full min-h-0 flex-col p-3">
					<p class="flex items-center gap-2 text-xs font-semibold">
						<TriangleAlert aria-hidden="true" class="size-3.5 shrink-0 text-destructive" />
						{capsuleOrigin ? m.editor_unsupported_node() : m.editor_unknown_node_type()}
					</p>
					<p class="mt-1 truncate text-sm font-medium">{selectedNode.name}</p>
					{#if capsuleOrigin}
						<dl class="mt-2 grid gap-1 rounded-lg border border-border bg-muted/40 px-2 py-2 font-mono text-2xs leading-5">
							<div class="flex min-w-0 gap-2"><dt class="shrink-0 text-muted-foreground">type</dt><dd class="min-w-0 flex-1 truncate">{capsuleOrigin.type}</dd></div>
							{#if capsuleOrigin.version !== undefined && capsuleOrigin.version !== null}
								<div class="flex min-w-0 gap-2"><dt class="shrink-0 text-muted-foreground">version</dt><dd class="min-w-0 flex-1 truncate">{String(capsuleOrigin.version)}</dd></div>
							{/if}
						</dl>
						<p class="mt-2 text-xs leading-5 text-muted-foreground">{m.editor_unsupported_body()}</p>
						<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.editor_unsupported_preserved()}</p>
					{:else}
						<p class="mt-2 text-xs leading-5 text-muted-foreground">{m.editor_unknown_body()}</p>
					{/if}
				</section>
			</aside>
		{/if}

		{#if !narrow.current && selectedNode && selectedDefinition}
			<NodeView
				bind:open={nodeViewOpen}
				name={selectedNode.name}
				nodeKey={selectedNode.id}
				run={selectedLastRun}
				expected={selectedExpectedInput}
				executionId={lastRun?.id ?? null}
				trigger={isTriggerNode(selectedNode, definitions)}
				canRunStep={canRunStep}
				onRunStep={() => selectedNode && void runStep(selectedNode.id, 'inclusive')}
			>
				{#snippet parameters()}
					<PropertiesPanel node={selectedNode!} definition={selectedDefinition!} trigger={triggerStatuses.get(selectedNode!.id) ?? null} credentials={pickerCredentials} {credentialsLoaded} readOnly={locked} workflowID={document.id} savedNode={selectedSavedNode} {active} upstreamNodeNames={selectedUpstreamNames} {workflowNodeNames} upstreamFieldPaths={selectedFieldPaths} expressionPreview={selectedExpressionPreview} pinned={selectedPinned} attached={selectedInSlot} zone={workflowZone(draft)} onZone={(zone) => !locked && replaceDraft(withZone(draft, zone))} onOpenSettings={header && !locked ? () => (settingsOpen = true) : undefined} onChange={updateProperty} onRename={renameSelected} onCredentialChange={updateCredential} onCreateCredential={offerCredentialCreate ? createCredentialFor : undefined} onDisabledChange={setSelectedDisabled} onNoteChange={updateSelectedNote} onReplace={locked ? undefined : () => selectedNode && openPickerForReplace(selectedNode.id)} suggestedReplacement={selectedSuggestion?.displayName ?? null} />
				{/snippet}
				{#snippet foot()}{@render saveHint()}{/snippet}
				{#snippet runPicker()}
					{#if selectedNode && selectedLastRuns.length > 1}
						<RunSelector name={selectedNode.name} index={lastRunIndex} total={selectedLastRuns.length} onSelect={(index) => (lastRunPick = index)} />
					{/if}
				{/snippet}
			</NodeView>
		{/if}

		{#if narrow.current && inspecting && propertyPanelOpen && selectedNode && selectedDefinition}
			<div bind:this={propertyDialog} class="nokey focus-region absolute inset-2 z-30 flex flex-col overflow-hidden rounded-xl border border-border bg-popover shadow-(--kf-shadow-3)" role="dialog" aria-modal="true" aria-label={m.editor_node_properties_aria({ name: selectedNode.name })} tabindex="-1" onkeydown={handlePropertyDialogKeydown}>
				<div class="flex shrink-0 justify-end border-b border-border px-1 py-1"><button bind:this={propertyCloseButton} type="button" class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted" aria-label={m.editor_close_properties_aria()} onclick={closePropertyPanel}><X aria-hidden="true" class="size-3.5" /></button></div>
				<div class="flex min-h-0 flex-1 flex-col">
					<PropertiesPanel node={selectedNode} definition={selectedDefinition} trigger={triggerStatuses.get(selectedNode.id) ?? null} credentials={pickerCredentials} {credentialsLoaded} readOnly={locked} workflowID={document.id} savedNode={selectedSavedNode} {active} upstreamNodeNames={selectedUpstreamNames} {workflowNodeNames} upstreamFieldPaths={selectedFieldPaths} expressionPreview={selectedExpressionPreview} pinned={selectedPinned} attached={selectedInSlot} zone={workflowZone(draft)} onZone={(zone) => !locked && replaceDraft(withZone(draft, zone))} onOpenSettings={header && !locked ? () => (settingsOpen = true) : undefined} onChange={updateProperty} onRename={renameSelected} onCredentialChange={updateCredential} onCreateCredential={offerCredentialCreate ? createCredentialFor : undefined} onDisabledChange={setSelectedDisabled} onNoteChange={updateSelectedNote} onReplace={locked ? undefined : () => selectedNode && openPickerForReplace(selectedNode.id)} suggestedReplacement={selectedSuggestion?.displayName ?? null} />
				</div>
				{@render lastRunSection(true)}
				{#if selectedResolvedVersion !== null && selectedResolvedVersion !== selectedNode.typeVersion}
					<p class="shrink-0 border-t border-border px-3 py-1 text-2xs leading-4 text-muted-foreground">{m.editor_resolved_version({ stored: selectedNode.typeVersion, resolved: selectedResolvedVersion })}</p>
				{/if}
				{@render saveHint()}
			</div>
		{/if}
		{#if narrow.current && propertyPanelOpen && selectedUncatalogued && selectedNode}
			<div class="focus-region absolute inset-x-2 bottom-2 z-30 max-h-[min(28rem,calc(100%-1rem))] overflow-hidden rounded-xl border border-border bg-popover shadow-(--kf-shadow-3)" role="dialog" aria-modal="true" aria-label={m.editor_node_details_aria({ name: selectedNode.name })} tabindex="-1" onkeydown={handlePropertyDialogKeydown}>
				<div class="flex justify-end border-b border-border px-1 py-1"><button type="button" class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted" aria-label={m.editor_close_details_aria()} onclick={closePropertyPanel}><X aria-hidden="true" class="size-3.5" /></button></div>
				<section aria-label={m.editor_node_details_aria({ name: selectedNode.name })} class="max-h-[min(24rem,calc(100%-3rem))] overflow-y-auto p-3">
					<p class="flex items-center gap-2 text-xs font-semibold">
						<TriangleAlert aria-hidden="true" class="size-3.5 shrink-0 text-destructive" />
						{capsuleOrigin ? m.editor_unsupported_node() : m.editor_unknown_node_type()}
					</p>
					<p class="mt-1 truncate text-sm font-medium">{selectedNode.name}</p>
					{#if capsuleOrigin}
						<dl class="mt-2 grid gap-1 rounded-lg border border-border bg-muted/40 px-2 py-2 font-mono text-2xs leading-5">
							<div class="flex min-w-0 gap-2"><dt class="shrink-0 text-muted-foreground">type</dt><dd class="min-w-0 flex-1 truncate">{capsuleOrigin.type}</dd></div>
							{#if capsuleOrigin.version !== undefined && capsuleOrigin.version !== null}
								<div class="flex min-w-0 gap-2"><dt class="shrink-0 text-muted-foreground">version</dt><dd class="min-w-0 flex-1 truncate">{String(capsuleOrigin.version)}</dd></div>
							{/if}
						</dl>
						<p class="mt-2 text-xs leading-5 text-muted-foreground">{m.editor_unsupported_body()}</p>
					{:else}
						<p class="mt-2 text-xs leading-5 text-muted-foreground">{m.editor_unknown_body()}</p>
					{/if}
				</section>
			</div>
		{/if}
	</div>

	<NodePicker
		bind:open={pickerOpen}
		{definitions}
		{triggersOnly}
		connecting={Boolean(pendingSource)}
		providesKind={pendingKind}
		replacing={Boolean(pendingReplace)}
		suggestedType={replacingSuggestion?.type ?? null}
		onSelect={addNode}
		onDismiss={() => {
			pendingSource = null;
			pendingKind = null;
			pendingSplice = null;
			pendingReplace = null;
			pendingPosition = null;
		}}
	/>

	{#if sampleEditor}
		<SampleInputDialog
			bind:open={() => true, (next) => { if (!next) sampleEditor = null; }}
			name={sampleEditor.name}
			initial={sampleEditor.initial}
			form={sampleEditor.fields ? { fields: sampleEditor.fields, url: formURL, live: active } : null}
			listen={sampleListen}
			onRun={(text, input) => void runSample(text, input)}
		/>
	{/if}

	{#if header && !locked}
		<WorkflowSettingsDialog bind:open={settingsOpen} {workflowId} initial={readSettingsForm(draft)} onApply={applyDraftSettings} />
		{#if pinEditor}
			<PinnedDataDialog
				bind:open={() => true, (next) => { if (!next) pinEditor = null; }}
				name={pinEditor.name}
				items={pinEditor.items}
				pinned={pinEditor.pinned}
				note={pinEditor.note}
				onSave={(items) => savePinEditor(items)}
				onUnpin={() => savePinEditor(null)}
			/>
		{/if}
	{/if}

	<ShortcutsDialog bind:open={shortcutsOpen} mac={macKeys} />

	{#if history}
		<!-- Mounted here rather than by each host so both surfaces get the same
		     panel wired the same way, and so `dirty` — which only this component
		     knows — reaches the restore guard without a round trip. -->
		<VersionPanel
			bind:open={historyOpen}
			bind:preview
			workflowID={history.workflowID}
			{draft}
			{dirty}
			latestVersionID={history.latestVersionID}
			{active}
			canRestore={history.canRestore && !readOnly}
			canPublish={history.canPublish}
			canUnpublish={history.canUnpublish}
			onRestored={history.onRestored}
			onPublished={(...published) => {
				history.onPublished(...published);
				void triggerQuery.refetch();
			}}
			onUnpublished={history.onUnpublished}
			onIssues={(next) => (historyIssues = next)}
		/>
	{/if}

	{#if history?.onPromoted && hasStaging}
		<StagingPanel
			bind:open={stagingOpen}
			workflowID={history.workflowID}
			status={staging.data ?? null}
			loadError={staging.isError ? localizeServerMessage(staging.error instanceof Error ? staging.error.message : '') : null}
			{dirty}
			credentials={pickerCredentials}
			onCreateCredential={offerCredentialCreate ? createStagingCredential : undefined}
			onChanged={() => staging.refetch()}
			onPublished={(workflow) => {
				history.onPromoted?.(workflow);
				void triggerQuery.refetch();
			}}
		/>
	{/if}

	{#if pasteReport}
		<PasteReportSheet bind:open={pasteReportOpen} workflowName={draft.name} issues={pasteReport.issues} onSelectNode={focusNode} canSelectNode={hasNode} credentialHost={reportCredentials} />
	{/if}

	{#if canCreateCredentials}
		<CredentialEditor bind:this={credentialEditor} types={credentialTypes.data ?? []} onSaved={credentialSaved} fallbackFocus={credentialPickerFocus} />
	{/if}
</section>

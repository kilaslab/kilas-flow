<script lang="ts">
	import { onDestroy } from 'svelte';

	import { Handle, NodeResizer, NodeToolbar, Position, useNodeConnections, type NodeProps } from '@xyflow/svelte';
	import Braces from '@lucide/svelte/icons/braces';
	import MessageCircle from '@lucide/svelte/icons/message-circle';
	import Pencil from '@lucide/svelte/icons/pencil';
	import Pin from '@lucide/svelte/icons/pin';
	import PinOff from '@lucide/svelte/icons/pin-off';
	import Play from '@lucide/svelte/icons/play';
	import PlugZap from '@lucide/svelte/icons/plug-zap';
	import Plus from '@lucide/svelte/icons/plus';
	import Power from '@lucide/svelte/icons/power';
	import PowerOff from '@lucide/svelte/icons/power-off';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';

	import type { Port } from '#lib/api/generated/models/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { nodeDescriptionID, type EditorFlowNode } from '#lib/workflow-editor/document.js';
	import { TOOLBAR_GAP } from '#lib/workflow-editor/canvas-chrome.js';
	import { getCanvasActions } from '#lib/workflow-editor/canvas-actions.js';
	import { CHAT_TRIGGER_TYPE } from '#lib/workflow-editor/chat.js';
	import { runCaption, runState, runStateIcon, runStateLabel } from '#lib/workflow-editor/execution.js';
	import {
		DIAGNOSTIC_SEVERITY_LABELS,
		diagnosticSummaryLabel,
		getImportDiagnostics,
		worstSeverity
	} from '#lib/workflow-editor/import-diagnostics.js';
	import { importReason } from '#lib/workflow-editor/import-reasons.svelte.js';
	import {
		TILE,
		attachmentPorts,
		friendlyOriginalType,
		glyphClass,
		hubMinWidth,
		isAnnotation,
		labelsAttachments,
		mainPorts,
		nodeChromeBorder,
		nodeChromeShadow,
		nodeGlyphKind,
		nodeIconBadgeClass,
		nodeIconHasBadge,
		nodeShape,
		nodeSubtitle,
		nodeVisual,
		placeholderDefinition,
		portOffset,
		portsInRows,
		slotOffset,
		slotWidth,
		tallTile
	} from '#lib/workflow-editor/node-visual.js';
	import { iconCopy } from '#lib/workflow-editor/icon-copies.js';
	import NodeGlyph from './node-glyph.svelte';
	import { noteShownInFlow } from '#lib/workflow-editor/node-state.js';
	import { acceptsAnother, portLabel, resolvedPorts } from '#lib/workflow-editor/ports.js';
	import { getRunOverlay } from '#lib/workflow-editor/run-overlay.svelte.js';
	import { getTriggerStatuses, triggerStatusText, triggerTone } from '#lib/workflow-editor/trigger-status.svelte.js';
	import { markdownRuns, stickyPalette } from '#lib/workflow-editor/sticky.js';

	import NodeToolbarFrame from './node-toolbar-frame.svelte';
	import RunStateDecoration from './run-state-decoration.svelte';

	let { id, data, selected }: NodeProps<EditorFlowNode> = $props();

	const actions = getCanvasActions();
	// Two subscriptions, one per direction: each connection carries the handle it
	// left from, so the ports are filtered locally rather than one hook per port.
	const sourceConnections = useNodeConnections({ handleType: 'source' });
	const targetConnections = useNodeConnections({ handleType: 'target' });

	const node = $derived(data.workflowNode);
	// An n8n import keeps a node it has no equivalent for as a visible
	// placeholder and stores the source identity in the parameters capsule
	// (`originalType`, `originalTypeVersion`). The capsule marks the tile so
	// the placeholder is identifiable without opening it.
	const capsuleType = $derived(
		typeof node.parameters?.originalType === 'string' && node.parameters.originalType !== ''
			? node.parameters.originalType
			: null
	);
	const isPlaceholder = $derived(node.type === 'kilasflow.unsupported');
	// A Chat Trigger runs by being sent a message. Executing it as a step would
	// fire it with an empty item (see run-trigger.ts), so its run action is
	// Open chat instead of the toolbar's Execute step.
	const chatTrigger = $derived(node.type === CHAT_TRIGGER_TYPE);

	// Ports come from the node's own parameters, not from the definition alone:
	// a Switch has one output per rule and a Merge as many inputs as it was
	// told to take, and both change as the user configures the node.
	//
	// A placeholder draws only the ports its edges actually use (see
	// placeholderDefinition); the replay node draws it the same way.
	const effectiveDefinition = $derived(
		isPlaceholder
			? placeholderDefinition(
					data.definition,
					new Set(targetConnections.current.map((connection) => connection.targetHandle)),
					new Set(sourceConnections.current.map((connection) => connection.sourceHandle))
				)
			: data.definition
	);
	// Resolved before the tile is cut: a vector store is a step as the picker
	// shows it and a hub once its mode gives it attachment ports, and a hub carries
	// its name inside the tile where a step prints it underneath.
	const ports = $derived(resolvedPorts(node, effectiveDefinition));
	const visual = $derived(nodeVisual(effectiveDefinition, ports));
	const subtitle = $derived(
		isPlaceholder
			? // The raw original type ("@n8n/n8n-nodes-langchain.toolSerpApi") is
			  // noise under the tile; the readable words are the useful line, and
			  // the full string stays in the Unsupported pill's tooltip.
			  friendlyOriginalType(capsuleType)
			: nodeSubtitle(node, data.definition)
	);
	const invalid = $derived(Boolean(data.validationMessage));
	// The note the author asked to see under the node (n8n's "Display note in
	// flow"); null when the flag is off or the note is empty.
	const flowNote = $derived(noteShownInFlow(node));
	// What the run on screen says about this node, read by key from the
	// overlay the host keeps: a live event wakes this tile only when its own
	// view changed (see run-overlay.svelte.ts).
	const overlay = getRunOverlay();
	const run = $derived(overlay?.nodes.get(id) ?? null);
	const stale = $derived(Boolean(run) && (overlay?.stale.has(id) ?? false));
	const runVisual = $derived(runState(run));
	const runNote = $derived(runCaption(run));
	// How the trigger of the active workflow is doing, for one that polls or
	// holds a connection open. Read by key, as the run is.
	const triggerStatuses = getTriggerStatuses();
	const trigger = $derived(triggerStatuses?.get(id) ?? null);
	const tone = $derived(trigger ? triggerTone(trigger) : null);
	const annotation = $derived(isAnnotation(data.definition));
	// The tile says these with an icon, a badge and a colour. The node's name
	// belongs to Svelte Flow, so they go in its description (document.ts).
	const description = $derived(
		[
			data.definition.displayName,
			node.disabled ? m.canvas_node_disabled() : '',
			data.pinned ? m.canvas_node_pinned() : '',
			trigger ? triggerStatusText(trigger) : '',
			run ? runStateLabel(run) : '',
			run && stale ? m.canvas_run_stale() : ''
		]
			.filter(Boolean)
			.join(', ')
	);
	const palette = $derived(stickyPalette(node.parameters?.color));
	// A note is written where it is read: a double click turns its text into
	// a field, and leaving the field (or Escape, or Ctrl/Cmd+Enter) keeps what
	// was typed as one undoable edit. The editor knows of it meanwhile, so that
	// closing the tab asks first. An expression has no text to type over, so it
	// opens in the panel.
	let writing = $state(false);
	let noteText = $state('');
	const plainNote = $derived(typeof (node.parameters?.content ?? '') === 'string');
	function startWriting() {
		if (!editable || !plainNote) {
			actions?.open(node.id);
			return;
		}
		noteText = String(node.parameters?.content ?? '');
		writing = true;
	}
	function stopWriting() {
		if (!writing) return;
		writing = false;
		actions?.writeNote(node.id, noteText);
	}
	// A note that is panned out of sight goes off the canvas with its field.
	onDestroy(stopWriting);
	function onNoteKeydown(event: KeyboardEvent) {
		// Save is the editor's, from here too: it keeps the note and lets go of it.
		if (event.key.toLowerCase() === 's' && (event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey) {
			leaveNote(event);
			return;
		}
		// The canvas's own keys (Delete, D, Escape) are letters in here.
		event.stopPropagation();
		if (event.key !== 'Escape' && !(event.key === 'Enter' && (event.metaKey || event.ctrlKey))) return;
		event.preventDefault();
		leaveNote(event);
	}
	function leaveNote(event: KeyboardEvent) {
		const tile = (event.currentTarget as HTMLElement).closest<HTMLElement>('.svelte-flow__node');
		stopWriting();
		tile?.focus({ preventScroll: true });
	}
	function focusAtEnd(field: HTMLTextAreaElement) {
		field.focus({ preventScroll: true });
		field.setSelectionRange(field.value.length, field.value.length);
	}
	const runs = $derived(markdownRuns(node.parameters?.content));

	const mainInputs = $derived(mainPorts(ports.inputs));
	const mainOutputs = $derived(mainPorts(ports.outputs));
	const attachmentInputs = $derived(attachmentPorts(ports.inputs));
	const attachmentOutputs = $derived(attachmentPorts(ports.outputs));
	const connectedPorts = $derived(new Set(sourceConnections.current.map((connection) => connection.sourceHandle)));
	const filledPorts = $derived(new Set(targetConnections.current.map((connection) => connection.targetHandle)));
	/** Edges into each input, for a slot that takes more than one (Tools). */
	const attachedCount = (port: string) => targetConnections.current.filter((connection) => connection.targetHandle === port).length;

	// Only a branching node needs its outputs named on the canvas. A single
	// `main` port is the obvious one, and labelling it would be noise.
	const showOutputLabels = $derived(mainOutputs.length > 1);
	// Four and more get a row each, on a tile as tall as they need.
	const rows = $derived(portsInRows(mainOutputs.length));
	const tall = $derived(tallTile(visual.shape, mainInputs.length, mainOutputs.length));
	const editable = $derived(actions ? !actions.readOnly() : false);

	// The slots under a hub print their names, unless there are too many; the
	// tile is cut wide enough for them, and the fill button sits below them.
	const slotLabels = $derived(labelsAttachments(attachmentInputs.length));

	const copiesIcon = $derived(nodeGlyphKind(visual) === 'glyph');
	const chrome = $derived({ selected: Boolean(selected), invalid });
	const border = $derived(nodeChromeBorder(chrome));
	const shadow = $derived(nodeChromeShadow(chrome));

	// What the import could not carry for this node.
	//
	// Read from context rather than from props, the way the canvas actions are:
	// nodes are rendered by Svelte Flow, so there is no prop path to a tile, and
	// the report belongs to the revision the host is showing rather than to the
	// node's own shape. Undefined means the host reads no report — a replay, or
	// a workflow nobody imported — and then this node has nothing to say.
	const importReport = getImportDiagnostics();
	const importIssues = $derived(
		importReport ? importReport().issues.filter((issue) => issue.nodeId === id) : []
	);
	const importSeverity = $derived(worstSeverity(importIssues));
	// Blocking is the only severity that decides whether the workflow runs, so
	// the badge carries it as an alarm; lossy and dropped are notes, not faults.
	// Warning is never a solid fill on a control and always travels with the
	// triangle glyph (FEAT-p75n7j), so the lossy badge is an outlined chip.
	// Solid fills use the *-fill pair, the one the contrast pairs hold at
	// ≥4.5:1 in both themes — `text-destructive-foreground` on --destructive
	// fell to 3.38:1 in light (FEAT-r8ph93).
	const importBadgeClass = $derived(
		importSeverity === 'blocking'
			? 'border-background bg-(--kf-danger-fill) text-(--kf-danger-fill-fg)'
			: importSeverity === 'lossy'
				? 'border-warning bg-background text-warning'
				: 'border-background bg-muted-foreground text-background'
	);
</script>

<!-- Named by aria-label, not text: a hidden text here would be found by every
     search for a node by what its tile says. -->
<span id={nodeDescriptionID(id)} hidden role="img" aria-label={`${description}.`}></span>
{#if annotation}
	<!-- A sticky note is the annotation itself: a coloured, sized rectangle
	     behind the graph, rendered as text rather than as a tile. Its content
	     arrives from an imported file, so it is tokenised into runs of text and
	     never interpreted as markup. -->
	<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
	<div
		class="focus-within-ring relative flex h-full w-full flex-col overflow-auto rounded-md border p-2 text-left"
		style={`background: ${palette.fill}; border-color: ${palette.border}`}
		data-testid="sticky-note"
		role="note"
		ondblclick={() => {
			if (!writing) startWriting();
		}}
	>
		{#if writing}
			<textarea
				class="nodrag nopan nowheel nokey focus-delegate -m-2 min-h-0 flex-1 resize-none bg-transparent p-2 text-xs leading-4"
				style="color: var(--kf-sticky-text)"
				aria-label={m.canvas_note_text()}
				data-testid="sticky-note-field"
				bind:value={noteText}
				oninput={() => actions?.typeNote(node.id, noteText)}
				use:focusAtEnd
				onkeydown={onNoteKeydown}
				onblur={stopWriting}
			></textarea>
		{:else}
		<p class="whitespace-pre-wrap break-words text-xs leading-4" style="color: var(--kf-sticky-text)">
			{#each runs as run, index (index)}
				{#if run.link}
					<!-- An http(s)-only target (the tokenizer keeps anything else as
					     text), opened detached so a note cannot navigate the editor. -->
					<a href={run.link} target="_blank" rel="noopener noreferrer nofollow" class="underline underline-offset-2" onclick={(event) => event.stopPropagation()}>{run.text}</a>
				{:else if run.image}
					<span class="mr-1 inline-flex max-w-full items-center gap-1 truncate rounded border border-current/30 bg-current/10 px-1 font-sans text-2xs" title={run.text}>🖼 {run.text}</span>
				{:else if run.bullet}
					<span class={run.code ? 'font-mono' : run.bold ? 'font-semibold' : ''}><span class="opacity-60">{run.marker ?? '•'}{' '}</span>{run.text}</span>
				{:else}
					<span class={run.heading ? 'text-sm font-semibold' : run.code ? 'font-mono' : run.bold ? 'font-semibold' : ''}>{run.text}</span>
				{/if}
			{/each}
		</p>
		{/if}
		{#if editable && selected}
			<NodeResizer
				isVisible
				color={palette.border}
				minWidth={120}
				minHeight={80}
				onResizeEnd={(_event, { width, height }) => actions?.resize(node.id, Math.round(width), Math.round(height))}
			/>
		{/if}
	</div>
{:else}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="group/node relative {node.disabled ? 'opacity-45 grayscale' : ''}"
		style={`--node-accent: ${visual.accent}`}
		ondblclick={() => actions?.open(node.id)}
		data-selected={selected ? 'true' : undefined}
		data-disabled={node.disabled ? 'true' : undefined}
		data-pinned={data.pinned ? 'true' : undefined}
		data-invalid={invalid ? 'true' : undefined}
		data-run-status={run?.status}
		data-run-state={runVisual ?? undefined}
		data-run-stale={stale ? 'true' : undefined}
	>
		<!-- The library shows a bar on the one node selected, and asks every tile
		     whether that is it. Asked here first, the other tiles have no bar. -->
		{#if editable && selected && (actions?.isOnlyNodeSelected() ?? false)}
			<NodeToolbar position={Position.Top} offset={TOOLBAR_GAP}>
				<NodeToolbarFrame nodeID={id}>
					{#if actions?.offersRun() && !chatTrigger}
						<button
							type="button"
							class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring aria-disabled:pointer-events-none aria-disabled:opacity-40"
							aria-label={m.canvas_node_run_step_aria({ name: node.name })}
							title={m.canvas_menu_run_step()}
							aria-disabled={!actions.canRun() || undefined}
							data-run-step={node.id}
							onclick={() => actions?.runStep(node.id)}
						>
							<Play aria-hidden="true" class="size-3.5" />
						</button>
					{/if}
					<button
						type="button"
						class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
						aria-label={data.pinned ? m.canvas_node_unpin_aria({ name: node.name }) : m.canvas_node_pin_aria({ name: node.name })}
						title={data.pinned ? m.canvas_menu_unpin() : m.canvas_menu_pin()}
						aria-pressed={Boolean(data.pinned)}
						data-toggle-pinned={node.id}
						onclick={() => actions?.togglePinned(node.id)}
					>
						{#if data.pinned}
							<PinOff aria-hidden="true" class="size-3.5" />
						{:else}
							<Pin aria-hidden="true" class="size-3.5" />
						{/if}
					</button>
					{#if data.pinned}
						<button
							type="button"
							class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
							aria-label={m.canvas_node_edit_pinned_aria({ name: node.name })}
							title={m.canvas_menu_edit_pinned()}
							data-edit-pinned={node.id}
							onclick={() => actions?.editPinned(node.id)}
						>
							<Braces aria-hidden="true" class="size-3.5" />
						</button>
					{/if}
					<span aria-hidden="true" class="h-4 w-px bg-border"></span>
					<button
						type="button"
						class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
						aria-label={m.canvas_node_rename_aria({ name: node.name })}
						onclick={() => actions?.rename(node.id)}
					>
						<Pencil aria-hidden="true" class="size-3.5" />
					</button>
					<button
						type="button"
						class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
						aria-label={node.disabled ? m.canvas_node_enable_aria({ name: node.name }) : m.canvas_node_disable_aria({ name: node.name })}
						data-toggle-disabled={node.id}
						onclick={() => actions?.toggleDisabled(node.id)}
					>
						{#if node.disabled}
							<Power aria-hidden="true" class="size-3.5" />
						{:else}
							<PowerOff aria-hidden="true" class="size-3.5" />
						{/if}
					</button>
					<button
						type="button"
						class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-destructive/10 hover:text-destructive focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
						aria-label={m.canvas_node_delete_aria({ name: node.name })}
						onclick={() => actions?.remove(node.id)}
					>
						<Trash2 aria-hidden="true" class="size-3.5" />
					</button>
				</NodeToolbarFrame>
			</NodeToolbar>
		{/if}

		<!-- Card-like tile: accent icon badge on a raised surface so chrome reads at low zoom. -->
		<div
			class="kf-node-tile flex items-center justify-center gap-3 border bg-card transition-[border-color,box-shadow] {TILE[visual.shape]}"
			style={`border-color: ${border}; box-shadow: ${shadow}`}
			style:height={tall ? `${tall.height}px` : undefined}
			style:min-width={visual.shape === 'hub' ? `${hubMinWidth(attachmentInputs.length)}px` : undefined}
			title={node.disabled ? m.canvas_node_disabled_title() : undefined}
		>
			<span
				class={nodeIconBadgeClass(visual.shape)}
				{@attach copiesIcon ? iconCopy(visual.icon, glyphClass(visual.shape)) : undefined}
				style={nodeIconHasBadge(visual.shape) ? 'border-color: color-mix(in oklch, var(--node-accent) 32%, transparent); background: color-mix(in oklch, var(--node-accent) 16%, transparent)' : undefined}
			>
				{#if !copiesIcon}
					<NodeGlyph {visual} class={glyphClass(visual.shape)} />
				{/if}
			</span>
			{#if visual.shape === 'hub'}
				<!-- Everything a hub says is in its tile: under it are the names of its
				     slots and the wires. The second line takes the width the tile has and
				     never asks for more, so a tile is as wide as it was. -->
				<span class="flex min-w-0 flex-col {subtitle || runNote ? 'flex-1' : ''}">
					<span class="truncate text-xs font-semibold leading-tight {node.disabled ? 'line-through' : ''}" title={node.name}>{node.name}{#if node.disabled}<span class="sr-only"> ({m.canvas_node_disabled()})</span>{/if}</span>
					{#if subtitle}
						<span data-node-subtitle class="truncate font-sans text-2xs leading-tight text-muted-foreground [contain:inline-size]" title={subtitle}>{subtitle}</span>
					{/if}
					{#if runNote}
						<span class="kf-run-caption truncate [contain:inline-size]" data-run-caption={node.id} title={runNote}>{runNote}</span>
					{/if}
				</span>
			{/if}
		</div>

		{#if chatTrigger && !node.disabled && actions?.isChatTarget(id)}
			<!-- The Chat Trigger's run action, on its free left side (a trigger has
			     no input), on the one trigger the dock's chat runs (the editor's
			     isChatTarget): a second Chat Trigger on the canvas offers none.
			     It shows while the node is hovered or selected, or while the
			     button itself holds focus. A pointer control only: Tab on a
			     focused Svelte Flow node opens the node picker, so it could not be
			     reached from the keyboard, and `tabindex="-1"` keeps it out of the
			     tab order. It is still focusable from code, so Escape in the chat
			     gives focus back to it; the keyboard's way to the chat is the
			     canvas's Open chat button, a tab stop of its own. Hidden, it takes no pointer events,
			     so the canvas beside the node pans and selects as anywhere else;
			     shown, its `before:` strip bridges the gap to the node, so the
			     pointer can travel from one to the other without the pill going
			     away. Its click and its Enter/Space are kept from the node, so
			     opening the chat leaves the selection as it was, and `nokey` keeps
			     Svelte Flow's Backspace and Delete from deleting the canvas
			     selection while it holds focus. A disabled trigger cannot run and
			     offers no chat. -->
			<button
				type="button"
				data-testid="canvas-node-open-chat"
				tabindex="-1"
				class="nokey nodrag nopan pointer-events-none absolute top-1/2 right-full mr-3 inline-flex h-6 -translate-y-1/2 items-center gap-1 rounded-full border border-border bg-card px-2 text-xs font-medium whitespace-nowrap text-foreground opacity-0 shadow-(--kf-shadow-2) transition-[opacity,background-color] group-hover/node:pointer-events-auto group-hover/node:opacity-100 group-focus-within/node:pointer-events-auto group-focus-within/node:opacity-100 group-data-[selected=true]/node:pointer-events-auto group-data-[selected=true]/node:opacity-100 before:absolute before:inset-y-0 before:left-full before:w-3 before:content-[''] hover:bg-(--kf-hover) focus:pointer-events-auto focus:opacity-100 motion-reduce:transition-none"
				onclick={(event) => {
					event.stopPropagation();
					actions?.openChat(event.currentTarget);
				}}
				onkeydown={(event) => {
					// Svelte Flow's node selects itself on Enter and Space; this
					// press belongs to the button.
					if (event.key === 'Enter' || event.key === ' ') event.stopPropagation();
				}}
			>
				<MessageCircle aria-hidden="true" class="size-3.5" />
				{m.editor_chat_open()}
			</button>
		{/if}

		{#if invalid}
			<!-- The message itself reaches assistive technology through the node's
			     accessible name, which Svelte Flow owns; this is the visible cue.
			     It is never left to the red ring: a red logo sits in the same tile,
			     and beside the badge of an earlier run, which holds the right
			     corner, it takes the left one (FEAT-xj5tv6). -->
			<span
				aria-hidden="true"
				data-invalid-mark={node.id}
				class="absolute -bottom-1 {runStateIcon(runVisual) ? '-left-1' : '-right-1'} grid size-6 place-items-center rounded-full border-2 border-background bg-(--kf-danger-fill) text-(length:--kf-text-2xs) font-semibold text-(--kf-danger-fill-fg)"
				title={data.validationMessage}
			>
				!
			</span>
		{/if}

		{#if trigger && tone}
			<!-- On the left edge, which a trigger has free: no input is there. The
			     words are in the node's description, the panel and the note above
			     the canvas; one that works is a dot. -->
			<span
				aria-hidden="true"
				data-trigger-state={tone}
				title={triggerStatusText(trigger)}
				class="absolute top-1/2 left-0 grid -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border-2 border-(--kf-canvas) {tone === 'failing'
					? 'size-6 bg-(--kf-danger-fill) text-(--kf-danger-fill-fg)'
					: tone === 'warning'
						? 'size-6 bg-card text-warning'
						: `size-3 ${tone === 'ok' ? 'bg-success' : 'bg-muted-foreground'}`}"
			>
				{#if tone === 'failing'}<PlugZap class="size-3.5" />{:else if tone === 'warning'}<TriangleAlert class="size-3.5" />{/if}
			</span>
		{/if}

		{#if importSeverity && importIssues.length > 0}
			<!-- What the import could not carry for this node, which used to be
			     visible only in the dialog that closed after the import. The badge
			     is one dot, so the reasons live in the title and the accessible
			     name and the click reopens the report they came from. -->
			<button
				type="button"
				data-import-diagnostic={importSeverity}
				class="nodrag absolute -right-1 -top-1 inline-flex h-6 min-w-6 items-center justify-center gap-1 rounded-full border-2 px-1 text-(length:--kf-text-2xs) font-semibold {importBadgeClass}"
				title={importIssues.map((issue) => `${DIAGNOSTIC_SEVERITY_LABELS[issue.severity]()}: ${importReason(issue.reason)}`).join(' · ')}
				aria-label={m.canvas_node_import_badge_aria({ summary: diagnosticSummaryLabel(importIssues), name: node.name })}
				onclick={() => importReport?.().openReport()}
			>
				{#if importSeverity === 'lossy'}<TriangleAlert aria-hidden="true" class="size-3.5" />{/if}
				{importIssues.length}
			</button>
		{/if}

		{#if run || data.pinned}
			<RunStateDecoration view={run} pinned={Boolean(data.pinned)} {stale} />
		{/if}

		<!-- Name and the one parameter worth reading at a glance. A hub carries both
		     inside the tile, and what is left starts below its slots. Compact band
		     (w-32) matching the 68px tile pitch so long chains fit. -->
		<div
			class="pointer-events-none absolute left-1/2 top-full w-32 -translate-x-1/2 pt-1 text-center"
			style:margin-top={visual.shape === 'hub' ? (slotLabels ? '4rem' : '2.75rem') : undefined}
		>
			{#if visual.shape !== 'hub'}
				<!-- Two lines, and the whole name on hover: a name says what the step
				     is for, and cut at one line most of an imported workflow's did not. -->
				<p data-node-name class="line-clamp-2 break-words text-xs font-semibold leading-tight {node.disabled ? 'line-through' : ''}" title={node.name}>{node.name}{#if node.disabled}<span class="sr-only"> ({m.canvas_node_disabled()})</span>{/if}</p>
			{/if}
			{#if capsuleType}
				<p class="mx-auto mt-1 w-fit truncate rounded-full border border-destructive/30 bg-destructive/10 px-1 py-0 text-2xs font-medium leading-tight text-destructive" title={m.canvas_node_unsupported_note({ type: capsuleType })}>{m.canvas_node_unsupported()}</p>
			{/if}
			{#if subtitle && visual.shape !== 'hub'}
				<p data-node-subtitle class="truncate pt-0 font-sans text-2xs leading-tight text-muted-foreground">{subtitle}</p>
			{/if}
			{#if runNote && visual.shape !== 'hub'}
				<p class="kf-run-caption" data-run-caption={node.id}>{runNote}</p>
			{/if}
			{#if flowNote}
				<!-- The author's note, as plain text: it is documentation typed into
				     Settings or carried in by an import, never markup. Clamped so a
				     long one cannot cover the steps beneath. -->
				<!-- The padding sits on the box and the clamp on the text inside it: a
				     clamped element's own padding shows the top of the line it cut. -->
				<div data-node-note={node.id} class="mx-auto mt-1 rounded border border-dashed border-border bg-card px-2 py-1">
					<p class="line-clamp-3 whitespace-pre-wrap break-words text-2xs leading-tight text-muted-foreground">{flowNote}</p>
				</div>
			{/if}
		</div>

		{#each mainInputs as port, index (port.name)}
			<Handle
				type="target"
				id={port.name}
				position={Position.Left}
				style={`top: ${portOffset(index, mainInputs.length)}`}
				aria-label={m.canvas_node_input_aria({ name: node.name, port: portLabel(port) })}
			>
				<span class="kf-port"></span>
			</Handle>
		{/each}

		{#each mainOutputs as port, index (port.name)}
			{@const top = portOffset(index, mainOutputs.length)}
			<Handle type="source" id={port.name} position={Position.Right} style={`top: ${top}`} aria-label={m.canvas_node_output_aria({ name: node.name, port: portLabel(port) })}>
				<span class="kf-port"></span>
			</Handle>
			{#if rows}
				<!-- A row of its own: the name on the canvas's ground, so the wire passes
				     behind it and not through the word, then the + of a free output.
				     The gap before it is where a selected wire's grip is. -->
				<div class="pointer-events-none absolute left-full ml-6 flex h-6 -translate-y-1/2 items-center gap-1" style={`top: ${top}`}>
					<span data-output-label={port.name} class="max-w-24 truncate whitespace-nowrap rounded-sm bg-(--kf-canvas) pr-1 font-sans text-2xs text-muted-foreground">{portLabel(port)}</span>
					{#if editable && !connectedPorts.has(port.name)}
						{@render addStep(port, 'pointer-events-auto')}
					{/if}
				</div>
			{:else if showOutputLabels}
				<!-- Above the wire, not centred on it: the edge leaves the handle at
				     its own vertical centre, and a label sitting there reads as a
				     strikethrough ("t̶r̶u̶e̶"). -->
				<span class="pointer-events-none absolute left-full ml-3 max-w-20 -translate-y-full truncate whitespace-nowrap font-sans text-2xs text-muted-foreground" style={`top: calc(${top} - 0.375rem)`}>
					{portLabel(port)}
				</span>
			{/if}
			{#if !rows && editable && !connectedPorts.has(port.name)}
				<!-- On a labelled node it drops below the wire line, where the outgoing
				     edge of a connected sibling used to run through it. -->
				{@render addStep(
					port,
					'absolute',
					`top: ${showOutputLabels ? `calc(${top} + 0.375rem)` : top}; left: calc(100% + ${showOutputLabels ? '3.25rem' : '1.5rem'}); ${showOutputLabels ? '' : 'transform: translateY(-50%);'}`
				)}
			{/if}
		{/each}

		{#each attachmentInputs as port, index (port.name)}
			{@const left = slotOffset(index, attachmentInputs.length)}
			{@const empty = !filledPorts.has(port.name)}
			<Handle
				type="target"
				id={port.name}
				position={Position.Bottom}
				style={`left: ${left}`}
				aria-label={
					port.required && empty
						? m.canvas_node_attachment_required_aria({ name: node.name, port: portLabel(port) })
						: m.canvas_node_attachment_aria({ name: node.name, port: portLabel(port) })
				}
			>
				<span class="kf-port kf-port-attachment"></span>
			</Handle>
			{#if editable && acceptsAnother(port, attachedCount(port.name))}
				<!-- Each agent slot fills itself, filtered to what can attach there:
				     previously the only way was the generic picker plus a manual drag
				     onto a 10px handle. It sits below the label rows, which used to
				     print the first row over the button. A slot that takes many
				     (Tools) keeps it after the first. -->
				<button
					type="button"
					data-add-attachment={node.id}
					class="nodrag absolute -translate-x-1/2 grid size-6 place-items-center rounded-full border border-dashed border-border bg-card text-muted-foreground transition-colors hover:border-(--kf-selection) hover:text-(--kf-accent-text) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
					style={`left: ${left}; top: calc(100% + ${slotLabels ? '2.5rem' : '1.25rem'})`}
					aria-label={m.canvas_node_attachment_add_aria({ name: node.name, port: portLabel(port) })}
					onclick={() => actions?.addAttached(node.id, port.name, port.kind)}
				>
					<Plus aria-hidden="true" class="size-3.5" />
				</button>
			{/if}
			<!-- One row under the diamonds, each label in its own slot and on the
			     canvas's own ground, so the wire below it does not run through the
			     word. A long one takes a second line. -->
			{#if slotLabels}
				<span
					data-attachment-label={port.name}
					class="pointer-events-none absolute line-clamp-2 -translate-x-1/2 break-words text-center font-sans text-2xs leading-tight text-muted-foreground"
					style={`left: ${left}; top: calc(100% + 0.5rem); width: ${slotWidth(attachmentInputs.length)}`}
					title={port.required && empty ? m.canvas_node_port_required_title({ port: portLabel(port) }) : portLabel(port)}
				>
					<span class="rounded-sm bg-(--kf-canvas) box-decoration-clone px-0">{portLabel(port)}{#if port.required && empty}<span class="text-destructive" aria-hidden="true">{' *'}</span>{/if}</span>
				</span>
			{/if}
		{/each}

		{#each attachmentOutputs as port, index (port.name)}
			<Handle
				type="source"
				id={port.name}
				position={Position.Top}
				style={`left: ${portOffset(index, attachmentOutputs.length)}`}
				aria-label={m.canvas_node_attachment_provides_aria({ name: node.name, port: portLabel(port) })}
			>
				<span class="kf-port kf-port-attachment"></span>
			</Handle>
		{/each}
	</div>
{/if}

<!-- The shortest path to the next step: one click adds it already wired to this
     port, which is why the toolbar has no add button. -->
{#snippet addStep(port: Port, placed: string, style?: string)}
	<button
		type="button"
		data-add-step={node.id}
		class="nodrag {placed} grid size-6 shrink-0 place-items-center rounded-md border border-dashed border-border bg-card text-muted-foreground transition-colors hover:border-(--kf-selection) hover:text-(--kf-accent-text) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
		{style}
		aria-label={showOutputLabels ? m.canvas_node_add_after_port_aria({ name: node.name, port: portLabel(port) }) : m.canvas_node_add_after_aria({ name: node.name })}
		onclick={() => actions?.addFrom(node.id, port.name)}
	>
		<Plus aria-hidden="true" class="size-3.5" />
	</button>
{/snippet}

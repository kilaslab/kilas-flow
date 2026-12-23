<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { tick } from 'svelte';

	import { goto } from '$app/navigation';
	import { createListCredentialTypes } from '#lib/api/generated/credentials/credentials.js';
	import { loadNodePropertyOptions, loadNodePropertySchema } from '#lib/api/generated/nodes/nodes.js';
	import { testCredential } from '#lib/api/generated/credentials/credentials.js';
	import { createListWorkflowWebhooks, getListWorkflowWebhooksQueryKey } from '#lib/api/generated/workflows/workflows.js';
	import { missingRequiredParameters } from '#lib/workflow-editor/required-parameters.js';
	import { propertyVisible, withDefaults } from '#lib/workflow-editor/visibility.js';
	import type { CredentialResource, CredentialTypeResource, Definition, Node, PropertyDefinition, WebhookRouteResource } from '#lib/api/generated/models/index.js';
	import type { PropertyScope } from '#lib/workflow-editor/document.js';
	import { nodeNote, type NodeNote } from '#lib/workflow-editor/node-state.js';
	import { credentialGone, credentialIdsToProbe, credentialPresenceKey, credentialTypesFor, loaderCredentialId, probeCredentials, requiresCredential } from '#lib/workflow-editor/credentials.js';
	import { API_ENDPOINT_NODE_TYPE, savedNodeBinds, webhookAddress } from '#lib/workflow-editor/webhook-address.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import * as m from '#lib/paraglide/messages.js';

	import NodeIcon from './node-icon.svelte';
	import PropertyField from './property-field.svelte';
	import { isAnnotation } from '#lib/workflow-editor/node-visual.js';
	import type { ExpressionPreviewSource } from '#lib/workflow-editor/expression-preview.js';
	import { STICKY_SWATCHES } from '#lib/workflow-editor/sticky.js';
	import WebhookAddress from './webhook-address.svelte';
	import UnsupportedSummary from './unsupported-summary.svelte';
	import { UNSUPPORTED_TYPE } from '#lib/workflow-editor/catalog.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import { isEmbedded } from '#lib/embed/embedded.js';
	import { credentialOptionLabels } from '#lib/workflow-editor/credential-labels.js';
	import { panelTabClass, panelTabListClass } from '#lib/components/ui/tabs/panel-tab.js';

	let {
		node,
		definition,
		credentials = [],
		credentialsLoaded = true,
		readOnly = false,
		workflowID,
		savedNode = null,
		active = false,
		upstreamNodeNames = [],
		upstreamFieldPaths = [],
		workflowNodeNames = [],
		expressionPreview,
		pinned = false,
		onChange,
		onRename,
		onCredentialChange,
		onCreateCredential,
		onDisabledChange,
		onNoteChange,
		onReplace,
		suggestedReplacement = null
	}: {
		node: Node;
		definition: Definition;
		credentials?: CredentialResource[];
		/** Whether the credential list has finished loading; before that an empty list says nothing. */
		credentialsLoaded?: boolean;
		readOnly?: boolean;
		/** The workflow being edited, which is what a webhook node's address is looked up under. */
		workflowID?: string;
		/** This node as the last saved revision holds it, or null when that revision lacks it. */
		savedNode?: Node | null;
		/** Whether the workflow is active, which is when a webhook address starts answering. */
		active?: boolean;
		/** Names of the nodes that run before this one, for `$('Name')` completions. */
		upstreamNodeNames?: string[];
		/** `$json` field paths from the last run, for completions. */
		upstreamFieldPaths?: string[];
		/** Every node name in the workflow, to flag a `$('Name')` that names none. */
		workflowNodeNames?: string[];
		/** What the node's expressions preview against, from its last run. */
		expressionPreview?: ExpressionPreviewSource;
		/** Whether the node's output is pinned, which is what it emits instead of running. */
		pinned?: boolean;
		onChange: (scope: PropertyScope, key: string, value: unknown) => void;
		/** Renames the node and rewrites the expressions that address it. */
		onRename?: (name: string) => void;
		onCredentialChange?: (typeID: string, credentialID: string) => void;
		/**
		 * Opens a form for a new credential of the type, which the host attaches
		 * to this node once saved. Without it the picker points at the
		 * Credentials page instead.
		 */
		onCreateCredential?: (typeID: string) => void;
		/** Enables or disables the node; the Settings tab offers the switch only when this is given. */
		onDisabledChange?: (disabled: boolean) => void;
		/** Writes the node's note and its "display in flow" flag; Settings offers both only when this is given. */
		onNoteChange?: (patch: Partial<NodeNote>) => void;
		/** Puts another node in an import placeholder's place; its panel offers this instead of its capsule. */
		onReplace?: () => void;
		/** The display name of the node an import placeholder's importer suggests, when this editor offers it. */
		suggestedReplacement?: string | null;
	} = $props();

	const embedded = isEmbedded();

	// Display names for credential type ids. Loaded here rather than passed
	// down: the panel is rendered by the canvas editor owned elsewhere, and
	// threading a prop through it would touch files outside this slice.
	const credentialTypeList = createListCredentialTypes<CredentialTypeResource[]>(() => ({
		query: {
			select: (response) => (response.status === 200 ? (response.data ?? []) : [])
		}
	}));

	// Which credential types this node can authenticate with is derived from the
	// node type, so the panel stays generic and gains new types for free.
	// The `visibleWhen` gating lives in credentialTypesFor: a webhook with
	// Authentication None shows no picker at all, not two raw-id selects.
	const applicableCredentialTypes = $derived(credentialTypesFor(definition, (node.parameters ?? {}) as Record<string, unknown>));
	const credentialRequired = $derived(requiresCredential(definition));
	const selectedCredential = $derived((typeID: string) => node.credentials?.[typeID] ?? '');

	// A node that can sign in more than one way (HTTP Request: basic, header,
	// bearer, query, custom) asks which way first and then shows that one
	// credential, instead of a picker per type. The way follows the attached
	// credential; a way chosen with nothing attached yet is held per node.
	const attachedCredentialTypes = $derived(applicableCredentialTypes.filter((typeID) => Boolean(node.credentials?.[typeID])));
	const authPicker = $derived(applicableCredentialTypes.length > 1);
	let chosenAuth = $state<{ nodeID: string; typeID: string } | null>(null);
	const authType = $derived(chosenAuth?.nodeID === node.id ? chosenAuth.typeID : (attachedCredentialTypes[0] ?? ''));
	const shownCredentialTypes = $derived(
		authPicker ? [...new Set([authType, ...attachedCredentialTypes].filter(Boolean))] : applicableCredentialTypes
	);

	function chooseAuth(typeID: string) {
		// One way at a time: switching detaches the credential of the old way,
		// as the run would only ever send one of them.
		for (const attached of attachedCredentialTypes) {
			if (attached !== typeID) onCredentialChange?.(attached, '');
		}
		chosenAuth = { nodeID: node.id, typeID };
	}
	let tab = $state<PropertyScope>('parameters');
	const tabButtons: Record<PropertyScope, HTMLButtonElement | undefined> = { parameters: undefined, settings: undefined };

	/** The WAI-ARIA tabs pattern: arrows move between tabs, and focus follows. */
	function moveTab(event: KeyboardEvent, from: PropertyScope) {
		const order: PropertyScope[] = ['parameters', 'settings'];
		const step = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 0;
		if (step === 0) return;
		event.preventDefault();
		const next = order[(order.indexOf(from) + step + order.length) % order.length];
		tab = next;
		void tick().then(() => tabButtons[next]?.focus());
	}
	// The picker's own entry for "make one now": a value no credential id can
	// take, so choosing it opens the form and leaves the attachment as it was.
	const NEW_CREDENTIAL = ':new-credential';

	// The picker is controlled: "New … credential" is an action, so it opens
	// the form and the picker goes on showing the credential that is attached.
	function pickCredential(typeID: string, value: string) {
		if (value !== NEW_CREDENTIAL) {
			onCredentialChange?.(typeID, value);
			return;
		}
		onCreateCredential?.(typeID);
	}

	const authChoices = $derived<OptionSelectOption[]>([
		{ value: '', label: m.properties_credential_none() },
		...applicableCredentialTypes.map((typeID) => ({ value: typeID, label: credentialTypeName(typeID) }))
	]);

	function credentialChoices(typeID: string, matching: readonly CredentialResource[], labels: Map<string, string>): OptionSelectOption[] {
		return [
			{ value: '', label: m.properties_credential_none() },
			...matching.map((candidate) => ({ value: candidate.id, label: labels.get(candidate.id) ?? candidate.name })),
			...(onCreateCredential ? [{ value: NEW_CREDENTIAL, label: m.properties_credential_new_option({ type: credentialTypeName(typeID) }), testid: 'credential-new-option' }] : [])
		];
	}

	// The suffix that tells two same-name credentials apart by when they were
	// added. Empty for a timestamp that does not parse, so that suffix is not
	// used for the group.
	function addedLabel(createdAt: string): string {
		const date = new Date(createdAt);
		if (Number.isNaN(date.getTime())) return '';
		return m.properties_credential_added({ date: new Intl.DateTimeFormat(currentLocale(), { dateStyle: 'medium', timeStyle: 'short' }).format(date) });
	}

	/** Display name for a credential type id; falls back to the raw id. */
	function credentialTypeName(typeID: string): string {
		return (credentialTypeList.data ?? []).find((candidate) => candidate.id === typeID)?.displayName ?? typeID;
	}
	let testingCredentialID = $state<string | null>(null);
	let credentialTestResult = $state<{ id: string; ok: boolean; detail: string } | null>(null);

	async function testSelectedCredential(typeID: string) {
		const credentialID = selectedCredential(typeID);
		if (!credentialID || testingCredentialID) return;
		testingCredentialID = credentialID;
		credentialTestResult = null;
		try {
			const response = await testCredential(credentialID);
			if (response.status !== 200) throw new Error(m.credentials_error_test());
			credentialTestResult = { id: credentialID, ok: response.data.ok, detail: response.data.detail ?? '' };
		} catch (error) {
			credentialTestResult = { id: credentialID, ok: false, detail: error instanceof Error ? error.message : m.properties_error_test_not_run() };
		} finally {
			testingCredentialID = null;
		}
	}
	// A webhook node's address comes from the server and nowhere else: the route
	// is minted, so the path on the canvas is not part of it. The lookup waits for
	// a saved node that can bind, because the answer for anything else is empty and
	// the panel already knows why.
	const webhooks = createListWorkflowWebhooks<WebhookRouteResource[]>(() => workflowID ?? '', () => ({
		query: {
			enabled: Boolean(workflowID && definition.webhook && savedNodeBinds(definition.webhook, savedNode)),
			// Keyed by node and never fresh. The route is stable once minted, but a
			// node saved after an earlier answer is not in that answer, and the
			// 30-second default would keep offering the old one.
			queryKey: [...getListWorkflowWebhooksQueryKey(workflowID ?? ''), node.id],
			staleTime: 0,
			select: (response) => {
				if (response.status !== 200) throw new Error(m.properties_webhook_unavailable());
				return response.data ?? [];
			}
		}
	}));
	const webhookView = $derived(
		definition.webhook
			? webhookAddress({
					declaration: definition.webhook,
					node,
					saved: savedNode,
					bindings: webhooks.data,
					failed: webhooks.isError,
					// The origin the editor was served from is the one address known to
					// reach this instance; production serves the API and /webhook there.
					origin: globalThis.location?.origin ?? '',
					active
				})
			: null
	);
	const activeTab = $derived(tab === 'parameters' && (definition.parameters?.length ?? 0) === 0 ? 'settings' : tab);
	// An import placeholder's parameters are the capsule an export gives back
	// to n8n, shown as a summary rather than as fields to fill in.
	const placeholder = $derived(activeTab === 'parameters' && definition.type === UNSUPPORTED_TYPE);
	// Credentials the section is showing whose id the picker's list does not
	// hold. Each is asked about by id rather than assumed gone: the list is
	// confined in an embed session and can fail to load, so a missing row says
	// nothing about whether the credential exists. Only the server's 404 flags
	// it. The ids are limited to what the section renders (see
	// credentialIdsToProbe), so this sits after the tab is known.
	const unlistedCredentialIDs = $derived(
		credentialIdsToProbe({
			types: applicableCredentialTypes,
			attached: node.credentials,
			listed: credentials,
			shown: activeTab === 'parameters' && Boolean(onCredentialChange),
			listLoaded: credentialsLoaded
		})
	);
	const credentialPresence = createQuery(() => ({
		queryKey: credentialPresenceKey(unlistedCredentialIDs),
		queryFn: ({ signal }) => probeCredentials(unlistedCredentialIDs, undefined, signal),
		enabled: unlistedCredentialIDs.length > 0
	}));
	/** Whether the server has deleted the credential this node names for a type. */
	function credentialDeleted(typeID: string): boolean {
		const id = selectedCredential(typeID);
		return Boolean(id) && unlistedCredentialIDs.includes(id) && credentialGone(credentialPresence.data, id);
	}
	// A sticky note takes no part in a run, so it has nothing to disable; it is
	// documentation itself, so it gets no note of its own either.
	const showNodeState = $derived(activeTab === 'settings' && !isAnnotation(definition) && Boolean(onDisabledChange || onNoteChange));
	const note = $derived(nodeNote(node));
	const properties = $derived(activeTab === 'parameters' ? definition.parameters ?? [] : definition.sharedSettings ?? []);
	const values = $derived((activeTab === 'parameters' ? node.parameters : node.settings) ?? {});
	/**
	 * What a loader's answer depends on outside the node's parameters.
	 *
	 * Node type and version are part of it because the same loader name can be
	 * registered by two types, and the credential because a model list is
	 * fetched with it.
	 */
	const loaderContext = $derived(`${node.type}@${node.typeVersion}:${Object.values(node.credentials ?? {}).join(',')}`);
	/**
	 * Fetches a property's selectable values from the server.
	 *
	 * The loader itself is never sent — the server takes it from the registered
	 * definition, because everything in this request comes from a browser and
	 * the server makes an outbound call shaped by it.
	 */
	async function loadOptions(property: PropertyDefinition, mode?: string) {
		// A refusal (a non-2xx) never arrives here: apiFetch throws, and the
		// field that asked catches it and shows the server's own message. The
		// `reason` below is only for an answer with no options and no error.
		const response = await loadNodePropertyOptions(node.type, {
			version: String(node.typeVersion ?? ''),
			property: property.key,
			// A resource locator carries a loader per mode rather than one for
			// the property, because "from list" searches and "by ID" does not.
			mode,
			parameters: node.parameters ?? {},
			credentialId: loaderCredentialId(definition, (node.parameters ?? {}) as Record<string, unknown>, node.credentials)
		});
		if (response.status !== 200) return { options: [], reason: m.properties_error_options_unavailable() };
		return { options: response.data.options ?? [], reason: response.data.reason ?? '' };
	}

	/** A resource mapper's columns. Its own call, for the reason above. */
	async function loadSchema(property: PropertyDefinition) {
		// Same contract as loadOptions: failures reach the field as a throw.
		const response = await loadNodePropertySchema(node.type, {
			version: String(node.typeVersion ?? ''),
			property: property.key,
			parameters: node.parameters ?? {},
			credentialId: loaderCredentialId(definition, (node.parameters ?? {}) as Record<string, unknown>, node.credentials)
		});
		if (response.status !== 200) return { fields: [], reason: m.properties_error_columns_unavailable() };
		return { fields: response.data.fields ?? [], reason: response.data.reason ?? '' };
	}

	// The rule lives in one module, ported from the Go evaluator and checked
	// against the same fixture. The previous inline version was single-value,
	// AND-only, show-only and used strict equality, so a condition on anything
	// but a primitive was silently always false.
	// The parameters as the panel shows them: unset ones at their defaults.
	// Fields and a collection's options are shown by the same values.
	const shownValues = $derived(withDefaults(properties, values));
	const visibleProperties = $derived(
		properties.filter((property) =>
			propertyVisible(property, shownValues, String(node.typeVersion ?? ''))
		)
	);
	// The required parameters this node shows and leaves empty, which the
	// canvas marks with its badge; the field says so under itself.
	const missingKeys = $derived(new Set(pinned ? [] : missingRequiredParameters(node, definition).map((property) => property.key)));
</script>

<section aria-label={m.properties_panel_aria({ name: node.name })} class="flex h-full min-h-0 flex-col bg-card">
	<div class="flex shrink-0 items-center gap-2 border-b border-border px-2 py-2">
		<NodeIcon {definition} size="md" label={m.properties_node_icon_label({ category: definition.category })} />
		<div class="min-w-0 flex-1">
			{#if onRename && !readOnly}
				<!-- The title is where n8n renames from, and the name is what
				     expressions address: an imported node whose name cannot be
				     changed is a node nothing can safely reference. -->
				<label class="sr-only" for={`node-name-${node.id}`}>{m.properties_node_name()}</label>
				<input
					id={`node-name-${node.id}`}
					class="w-full truncate rounded border border-transparent bg-transparent text-sm font-semibold leading-tight hover:border-border"
					value={node.name}
					onkeydown={(event) => {
						if (event.key === 'Enter') event.currentTarget.blur();
						if (event.key === 'Escape') {
							event.currentTarget.value = node.name;
							event.currentTarget.blur();
						}
					}}
					onchange={(event) => onRename?.(event.currentTarget.value)}
				/>
			{:else}
				<h2 class="truncate text-sm font-semibold leading-tight">{node.name}</h2>
			{/if}
			{#if embedded}
				<p class="truncate text-2xs leading-tight text-muted-foreground">{definition.displayName}</p>
			{:else}
				<p class="truncate font-mono text-2xs leading-tight text-muted-foreground">{definition.type}</p>
			{/if}
		</div>
		{#if definition.documentationUrl}
			<a href={definition.documentationUrl} target="_blank" rel="noreferrer" class="shrink-0 rounded-md border border-border px-1 py-0 text-2xs font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring">{m.properties_docs()}</a>
		{/if}
	</div>

	<div class="{panelTabListClass} px-2" role="tablist" tabindex="-1" aria-label={m.properties_node_configuration()} onkeydown={(event) => {
		if (event.key === 'ArrowRight' || event.key === 'ArrowLeft' || event.key === 'ArrowUp' || event.key === 'ArrowDown') moveTab(event, tab);
	}}>
		<button bind:this={tabButtons.parameters} type="button" role="tab" id="node-tab-parameters" aria-controls="node-tabpanel" aria-selected={activeTab === 'parameters'} tabindex={activeTab === 'parameters' ? 0 : -1} class={panelTabClass} onclick={() => (tab = 'parameters')}>{m.properties_tab_parameters()}</button>
		<button bind:this={tabButtons.settings} type="button" role="tab" id="node-tab-settings" aria-controls="node-tabpanel" aria-selected={activeTab === 'settings'} tabindex={activeTab === 'settings' ? 0 : -1} class={panelTabClass} onclick={() => (tab = 'settings')}>{m.nav_settings()}</button>
	</div>

	<!-- `inert` rather than a pointer-events class: a keyboard user could tab
	     into a read-only field and type text that was silently discarded. It
	     covers the editable fields only. The webhook address is something to
	     read and copy, and a read-only viewer needs it as much as an editor. -->
	<div class="min-h-0 flex-1 space-y-3 overflow-y-auto p-2" role="tabpanel" id="node-tabpanel" aria-labelledby={`node-tab-${activeTab}`}>
		{#if definition.unavailable}
			<!-- The picker leaves such a node out, so whoever reads this has one from
			     an import or from before the server changed. -->
			<p class="rounded-md border border-warning/40 bg-warning/10 px-2 py-1 text-2xs leading-4 wrap-anywhere" role="note" data-node-unavailable>{m.properties_node_unavailable({ reason: definition.unavailable })}</p>
		{/if}
		{#if activeTab === 'parameters' && webhookView}
			<WebhookAddress address={webhookView} endpoint={node.type === API_ENDPOINT_NODE_TYPE} onRetry={() => void webhooks.refetch()} />
		{/if}
		<div class="space-y-3" inert={readOnly} class:opacity-70={readOnly}>
			{#if activeTab === 'parameters' && applicableCredentialTypes.length > 0 && onCredentialChange}
				<!-- One column that may shrink below its content: the selects' triggers
				     truncate a long credential name, which would otherwise push the
				     block, and the panel, sideways. -->
				<div class="grid grid-cols-[minmax(0,1fr)] gap-2 rounded-lg border border-border bg-background/40 p-2" data-credential-block>
					<p class="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
						{m.properties_credential()}{#if credentialRequired}<span class="text-destructive" aria-hidden="true">*</span><span class="sr-only">{m.properties_credential_required()}</span>{/if}
					</p>
					{#if credentialRequired && !Object.keys(node.credentials ?? {}).length}
						<p class="text-2xs leading-4 text-destructive">{m.properties_credential_needed()}</p>
					{/if}
					{#if authPicker}
						<label class="text-2xs font-medium" for={`credential-auth-${node.id}`}>{m.properties_auth_type()}</label>
						<OptionSelect
							id={`credential-auth-${node.id}`}
							data-testid="credential-auth-type"
							value={authType}
							options={authChoices}
							class="w-full"
							aria-describedby={`credential-auth-${node.id}-hint`}
							onchange={chooseAuth}
						/>
						<p id={`credential-auth-${node.id}-hint`} class="text-2xs leading-4 text-muted-foreground">{m.properties_auth_type_hint()}</p>
					{/if}
					{#each shownCredentialTypes as typeID (typeID)}
						{@const matching = credentials.filter((candidate) => candidate.type === typeID)}
						{@const labels = credentialOptionLabels(matching, addedLabel)}
						<label class="text-2xs font-medium" for={`credential-${typeID}`}>{credentialTypeName(typeID)}</label>
						<div class="flex min-w-0 items-center gap-2">
							<OptionSelect
								id={`credential-${typeID}`}
								value={selectedCredential(typeID)}
								options={credentialChoices(typeID, matching, labels)}
								controlled
								title={labels.get(selectedCredential(typeID))}
								class="w-full flex-1"
								contentClass="max-w-96"
								aria-invalid={credentialDeleted(typeID) ? 'true' : undefined}
								aria-describedby={credentialDeleted(typeID) ? `credential-${typeID}-deleted` : undefined}
								data-testid="credential-select"
								onchange={(value) => pickCredential(typeID, value)}
							/>
							{#if selectedCredential(typeID) && !credentialDeleted(typeID)}
								<Button variant="outline" class="shrink-0 px-2 text-2xs" disabled={testingCredentialID !== null} onclick={() => void testSelectedCredential(typeID)}>
									{testingCredentialID ? m.credentials_testing() : m.credentials_test()}
								</Button>
							{/if}
						</div>
						{#if credentialDeleted(typeID)}
							<p id={`credential-${typeID}-deleted`} role="alert" class="text-2xs leading-4 text-destructive">{m.properties_credential_deleted()}</p>
						{/if}
						{#if matching.length === 0}
							<p class="text-2xs leading-4 text-muted-foreground">{m.properties_no_credential_yet({ type: credentialTypeName(typeID) })}{#if onCreateCredential}<button type="button" class="underline underline-offset-2" data-testid="credential-create-here" onclick={() => onCreateCredential?.(typeID)}>{m.properties_create_one_here()}</button>{:else}<button type="button" class="underline underline-offset-2" onclick={() => void goto('/credentials')}>{m.properties_add_one_under_credentials()}</button>{/if}.</p>
						{:else if credentialTestResult && credentialTestResult.id === selectedCredential(typeID)}
							<p role="status" class={`text-2xs leading-4 ${credentialTestResult.ok ? 'text-success' : 'text-destructive'}`}>{credentialTestResult.ok ? (credentialTestResult.detail ? m.credentials_test_connected_detail({ detail: credentialTestResult.detail }) : m.credentials_test_connected()) : m.credentials_test_failed({ detail: credentialTestResult.detail })}</p>
						{/if}
					{/each}
					<p class="text-2xs leading-4 text-muted-foreground">{m.properties_credential_reference_note()}</p>
				</div>
			{/if}
			{#if showNodeState}
				<!-- What the author says about the node rather than how it is
				     configured. Disabled is the document's own flag; the note is n8n's
				     notes and notesInFlow, so both survive an n8n round trip. -->
				<div class="grid gap-2 rounded-lg border border-border bg-background/40 p-2" data-node-state>
					<p class="text-2xs font-medium uppercase tracking-wider text-muted-foreground">{m.properties_state_heading()}</p>
					{#if onDisabledChange}
						<div class="flex min-h-7 items-center justify-between gap-3 text-xs">
							<span id={`node-disabled-label-${node.id}`} class="font-medium">{m.properties_disabled_label()}</span>
							<Switch data-node-disabled checked={Boolean(node.disabled)} aria-labelledby={`node-disabled-label-${node.id}`} aria-describedby={`node-disabled-hint-${node.id}`} onCheckedChange={(checked) => onDisabledChange?.(checked)} />
						</div>
						<p id={`node-disabled-hint-${node.id}`} class="text-2xs leading-4 text-muted-foreground">{m.properties_disabled_hint()}</p>
					{/if}
					{#if onNoteChange}
						<label class="text-xs font-medium leading-tight" for={`node-notes-${node.id}`}>{m.properties_notes_label()}</label>
						<textarea
							id={`node-notes-${node.id}`}
							rows="3"
							value={note.text}
							class="rounded-md border border-input bg-background px-2 py-1 text-xs"
							aria-describedby={`node-notes-hint-${node.id}`}
							oninput={(event) => onNoteChange?.({ text: event.currentTarget.value })}
						></textarea>
						<p id={`node-notes-hint-${node.id}`} class="text-2xs leading-4 text-muted-foreground">{m.properties_notes_hint()}</p>
						<div class="flex min-h-7 items-center justify-between gap-3 text-xs">
							<span id={`node-notes-flow-label-${node.id}`} class="font-medium">{m.properties_notes_in_flow()}</span>
							<Switch data-node-notes-in-flow checked={note.inFlow} aria-labelledby={`node-notes-flow-label-${node.id}`} aria-describedby={`node-notes-flow-hint-${node.id}`} onCheckedChange={(checked) => onNoteChange?.({ inFlow: checked })} />
						</div>
						<p id={`node-notes-flow-hint-${node.id}`} class="text-2xs leading-4 text-muted-foreground">{m.properties_notes_in_flow_hint()}</p>
					{/if}
				</div>
			{/if}
			{#if placeholder}
				<UnsupportedSummary {node} {readOnly} {onReplace} {suggestedReplacement} />
			{:else if visibleProperties.length === 0}
				{#if !showNodeState}
					<p class="text-xs leading-5 text-muted-foreground">{activeTab === 'parameters' ? m.properties_no_parameters_to_configure() : m.properties_no_settings_to_configure()}</p>
				{/if}
			{:else}
				{#each visibleProperties as property (property.key)}
					{#if isAnnotation(definition) && activeTab === 'parameters' && property.key === 'color'}
						<!-- The sticky colour is a choice of seven, not a number: the
						     free field used to accept "0", "99" or "-1" — values with no
						     fill behind them. -->
						<div class="space-y-1" role="radiogroup" aria-label={property.label || 'Colour'}>
							<p class="text-xs font-medium">{property.label || 'Colour'}</p>
							<div class="flex flex-wrap gap-2">
								{#each STICKY_SWATCHES as swatch, index (index)}
									<button
										type="button"
										role="radio"
										aria-checked={Number(values.color ?? property.default ?? 1) === index + 1}
										aria-label={`${property.label || 'Colour'} ${index + 1}`}
										class="size-6 rounded-md border-2 transition-transform {Number(values.color ?? property.default ?? 1) === index + 1 ? 'scale-110 ring-2 ring-ring ring-offset-2 ring-offset-popover' : 'hover:scale-105'}"
										style={`background: ${swatch.fill}; border-color: ${swatch.border}`}
										onclick={() => onChange('parameters', 'color', index + 1)}
									></button>
								{/each}
							</div>
						</div>
					{:else}
						<PropertyField {property} value={values[property.key] ?? property.default} missing={activeTab === 'parameters' && missingKeys.has(property.key)} siblings={values} shownWith={shownValues} contextKey={loaderContext} ownerKey={node.id} {upstreamNodeNames} {upstreamFieldPaths} {workflowNodeNames} preview={activeTab === 'parameters' ? expressionPreview : undefined} onChange={(value) => onChange(activeTab, property.key, value)} loadOptions={activeTab === 'parameters' ? loadOptions : undefined} loadSchema={activeTab === 'parameters' ? loadSchema : undefined} />
					{/if}
				{/each}
			{/if}
		</div>
	</div>
	<footer class="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-t border-border px-2 py-1 text-2xs leading-4 text-muted-foreground">
		<span class="truncate">{m.properties_footer_version({ name: definition.displayName, version: definition.version })}</span>
		{#if definition.description}<span class="min-w-0 flex-1 truncate" title={definition.description}>{definition.description}</span>{/if}
	</footer>
</section>

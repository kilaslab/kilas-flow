<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { tick, untrack } from 'svelte';

	import { goto } from '$app/navigation';
	import { createListCredentialTypes } from '#lib/api/generated/credentials/credentials.js';
	import { loadNodePropertyOptions, loadNodePropertySchema } from '#lib/api/generated/nodes/nodes.js';
	import { testCredential } from '#lib/api/generated/credentials/credentials.js';
	import { createListWorkflowWebhooks, getListWorkflowWebhooksQueryKey } from '#lib/api/generated/workflows/workflows.js';
	import { CONNECT_NOTICE_KEY, splitAbout } from '#lib/workflow-editor/panel-about.js';
	import { missingRequiredParameters } from '#lib/workflow-editor/required-parameters.js';
	import { nothingToSet } from '#lib/workflow-editor/collection.js';
	import { evaluatesBraces } from '#lib/workflow-editor/written-as-text.js';
	import { propertyVisible, withDefaults } from '#lib/workflow-editor/visibility.js';
	import type { CredentialResource, CredentialTypeResource, Definition, Node, OptionsLoader, PropertyDefinition, WebhookRouteResource, WorkflowTriggerResource } from '#lib/api/generated/models/index.js';
	import type { PropertyScope } from '#lib/workflow-editor/document.js';
	import { nodeNote, type NodeNote } from '#lib/workflow-editor/node-state.js';
	import { SIGN_IN_WITH_SERVICE, credentialGate, credentialGone, credentialIdsToProbe, credentialPresenceKey, credentialTypesFor, loaderCredentialId, probeCredentials, requiresCredential, signInParameters, signInWay } from '#lib/workflow-editor/credentials.js';
	import { triggerStatusText, triggerTone } from '#lib/workflow-editor/trigger-status.svelte.js';
	import { API_ENDPOINT_NODE_TYPE, CHAT_TRIGGER_NODE_TYPE, savedNodeBinds, webhookAddress } from '#lib/workflow-editor/webhook-address.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import * as m from '#lib/paraglide/messages.js';

	import NodeIcon from './node-icon.svelte';
	import PropertyField from './property-field.svelte';
	import ScheduleZone from './schedule-zone.svelte';
	import { isAnnotation } from '#lib/workflow-editor/node-visual.js';
	import type { ExpressionPreviewSource } from '#lib/workflow-editor/expression-preview.js';
	import { STICKY_SWATCHES } from '#lib/workflow-editor/sticky.js';
	import { emptyLocator } from '#lib/workflow-editor/resource-locator.js';
	import TrialBadge from './trial-badge.svelte';
	import WebhookAddress from './webhook-address.svelte';
	import UnsupportedSummary from './unsupported-summary.svelte';
	import { UNSUPPORTED_TYPE } from '#lib/workflow-editor/catalog.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import { canListen } from '#lib/workflow-editor/webhook-listen.js';
	import { canTest } from '#lib/dashboard/credential-test.js';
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
		trigger = null,
		upstreamNodeNames = [],
		upstreamFieldPaths = [],
		workflowNodeNames = [],
		expressionPreview,
		pinned = false,
		attached = false,
		zone,
		onZone,
		onOpenSettings,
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
		/** How this trigger of the active workflow is doing, for one that polls or holds a connection open. */
		trigger?: WorkflowTriggerResource | null;
		/** Names of the nodes that run before this one, for `$('Name')` completions. */
		upstreamNodeNames?: string[];
		/** `$json` field paths from the last run, for completions. */
		upstreamFieldPaths?: string[];
		/** Every node name in the workflow, to flag a `$('Name')` that names none. */
		workflowNodeNames?: string[];
		/** What the node's expressions preview against, from its last run. */
		expressionPreview?: ExpressionPreviewSource;
		/** Whether this part of another step (a model, a memory, a tool) is in a step's slot. */
		attached?: boolean;
		/** The workflow's time zone, '' for the server's. Given with `onZone`, a Schedule step says which clock its hours are on. */
		zone?: string;
		onZone?: (zone: string) => void;
		onOpenSettings?: () => void;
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
	const about = $derived(splitAbout(definition.description ?? ''));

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
	// The HTTP Request holds the same answer in parameters of its own (which
	// n8n wrote them as): that node gets one control for it, over them.
	const signIn = $derived(signInWay(definition, (node.parameters ?? {}) as Record<string, unknown>, node.credentials));
	const authPicker = $derived(signIn !== null || applicableCredentialTypes.length > 1);
	let chosenAuth = $state<{ nodeID: string; typeID: string } | null>(null);
	const authType = $derived(signIn ? signIn.way : chosenAuth?.nodeID === node.id ? chosenAuth.typeID : (attachedCredentialTypes[0] ?? ''));
	const shownCredentialTypes = $derived(
		!authPicker || signIn?.way === SIGN_IN_WITH_SERVICE
			? applicableCredentialTypes
			: [...new Set([authType, ...attachedCredentialTypes].filter(Boolean))]
	);
	// The setting that decides which credential the node uses, when it has one
	// (Slack's and a webhook's Authentication): the credential goes under it,
	// where the choice is made, and at the top of the panel otherwise.
	const gateKey = $derived(credentialGate(definition));

	function chooseAuth(way: string) {
		// One way at a time: switching detaches the credential of the old way,
		// as the run would only ever send one of them.
		for (const attached of attachedCredentialTypes) {
			if (attached !== way) onCredentialChange?.(attached, '');
		}
		if (!signIn) {
			chosenAuth = { nodeID: node.id, typeID: way };
			return;
		}
		for (const [key, value] of Object.entries(signInParameters(way))) onChange('parameters', key, value);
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
		...(signIn?.types ?? applicableCredentialTypes).map((typeID) => ({ value: typeID, label: credentialTypeName(typeID) })),
		...(signIn ? [{ value: SIGN_IN_WITH_SERVICE, label: m.properties_auth_service() }] : [])
	]);

	function credentialChoices(typeID: string, matching: readonly CredentialResource[], labels: Map<string, string>): OptionSelectOption[] {
		return [
			{ value: '', label: credentialRequired ? m.properties_choose() : m.properties_credential_none() },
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

	/** Whether the server can try a credential of this type; one it cannot gets no Test button, as in the credential's own form. */
	function testableType(typeID: string): boolean {
		return canTest((credentialTypeList.data ?? []).find((candidate) => candidate.id === typeID));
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
	// A save or an activation can give a node its address (a chat made public),
	// so either asks again. The answer on screen stays until the new one is in.
	let askedFor: { id: string; saved: Node | null; active: boolean } | null = null;
	$effect(() => {
		const now = { id: node.id, saved: savedNode, active };
		const changed = askedFor !== null && askedFor.id === now.id && (askedFor.saved !== now.saved || askedFor.active !== now.active);
		askedFor = now;
		if (changed) untrack(() => { if (webhooks.isEnabled) void webhooks.refetch(); });
	});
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
	/** What people call the address of these triggers; a webhook's is a URL to them too. */
	const ADDRESS_TITLES: Record<string, () => string> = {
		'kilasflow.formTrigger': m.properties_address_form,
		[CHAT_TRIGGER_NODE_TYPE]: m.properties_address_chat
	};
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
	const tone = $derived(trigger ? triggerTone(trigger) : null);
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
	// With the defaults the panel shows: a node from an import or the API stores
	// only what differs from them, and the server asked for "a resource first"
	// under a resource that was plainly chosen.
	const loaderParameters = $derived(withDefaults(definition.parameters ?? [], (node.parameters ?? {}) as Record<string, unknown>));
	/** Whether a list is read with a credential the node does not have yet: the server would only answer that, by its type's id. */
	function credentialMissingFor(loader: OptionsLoader | undefined): boolean {
		return Boolean(loader?.credentialType) && !loader?.credentialOptional && !loaderCredentialId(definition, (node.parameters ?? {}) as Record<string, unknown>, node.credentials);
	}

	/**
	 * Fetches a property's selectable values from the server.
	 *
	 * The loader itself is never sent — the server takes it from the registered
	 * definition, because everything in this request comes from a browser and
	 * the server makes an outbound call shaped by it.
	 */
	/** The setting a list or a set of columns is read from, when it still has to be chosen: asking before that can only fail. */
	function unchosenFor(loader: OptionsLoader | undefined): PropertyDefinition | undefined {
		return (definition.parameters ?? []).find(
			(candidate) =>
				candidate.kind === 'resourceLocator' &&
				candidate.required &&
				(loader?.dependsOn ?? []).includes(candidate.key) &&
				propertyVisible(candidate, loaderParameters, String(node.typeVersion ?? '')) &&
				emptyLocator(candidate, loaderParameters[candidate.key])
		);
	}

	async function loadOptions(property: PropertyDefinition, mode?: string) {
		if (credentialMissingFor(mode ? (property.modes ?? []).find((candidate) => candidate.name === mode)?.loadOptions : property.loadOptions)) return { options: [], reason: m.properties_options_need_credential() };
		// A refusal (a non-2xx) never arrives here: apiFetch throws, and the
		// field that asked catches it and shows the server's own message. The
		// `reason` below is only for an answer with no options and no error.
		const response = await loadNodePropertyOptions(node.type, {
			version: String(node.typeVersion ?? ''),
			property: property.key,
			// A resource locator carries a loader per mode rather than one for
			// the property, because "from list" searches and "by ID" does not.
			mode,
			parameters: loaderParameters,
			credentialId: loaderCredentialId(definition, (node.parameters ?? {}) as Record<string, unknown>, node.credentials)
		});
		if (response.status !== 200) return { options: [], reason: m.properties_error_options_unavailable() };
		return { options: response.data.options ?? [], reason: response.data.reason ?? '' };
	}

	/** A resource mapper's columns. Its own call, for the reason above. */
	async function loadSchema(property: PropertyDefinition) {
		if (credentialMissingFor(property.mapper?.schema)) return { fields: [], reason: m.properties_options_need_credential() };
		// Same contract as loadOptions: failures reach the field as a throw.
		const unchosen = unchosenFor(property.mapper?.schema);
		if (unchosen) return { fields: [], reason: m.properties_columns_choose_first({ field: unchosen.label }) };
		const response = await loadNodePropertySchema(node.type, {
			version: String(node.typeVersion ?? ''),
			property: property.key,
			parameters: loaderParameters,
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
			!(activeTab === 'parameters' && property.key !== gateKey && signIn?.replaces.includes(property.key)) &&
			!(attached && property.key === CONNECT_NOTICE_KEY) &&
			propertyVisible(property, shownValues, String(node.typeVersion ?? '')) && !nothingToSet(property, values[property.key], shownValues)
		)
	);
	// Where the credential goes: under the setting that calls for it, or on top
	// when there is none, or none to see.
	const gateShown = $derived(gateKey !== null && visibleProperties.some((property) => property.key === gateKey));
	// The required parameters this node shows and leaves empty, which the
	// canvas marks with its badge; the field says so under itself.
	const missingKeys = $derived(new Set(pinned ? [] : missingRequiredParameters(node, definition).map((property) => property.key)));
</script>

<!-- How the node signs in: which way, where there are several, and the saved
     credential for it. -->
{#snippet credentialSection()}
	{#if activeTab === 'parameters' && onCredentialChange && (signIn || applicableCredentialTypes.length > 0)}
		{#if authPicker}
			<div class="grid grid-cols-[minmax(0,1fr)] gap-1">
				<label class="text-xs font-medium leading-tight" for={`credential-auth-${node.id}`}>{m.properties_auth_type()}</label>
				<OptionSelect id={`credential-auth-${node.id}`} data-testid="credential-auth-type" value={authType} options={authChoices} class="w-full" onchange={chooseAuth} />
			</div>
		{/if}
		{#if signIn?.way === SIGN_IN_WITH_SERVICE && signIn.service}
			{@const service = signIn.service}
			<PropertyField property={service} value={values[service.key]} siblings={values} shownWith={shownValues} contextKey={loaderContext} ownerKey={node.id} onChange={(value) => onChange('parameters', service.key, value)} {loadOptions} />
		{/if}
		{#if shownCredentialTypes.length > 0}
			<!-- One column that may shrink below its content: the selects' triggers
			     truncate a long credential name, which would otherwise push the
			     block, and the panel, sideways. -->
			<div class="grid grid-cols-[minmax(0,1fr)] gap-2 rounded-lg border border-border bg-background/40 p-2" data-credential-block>
				<p class="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
					{m.properties_credential()}{#if credentialRequired}<span class="text-destructive" aria-hidden="true"> *</span><span class="sr-only">{m.properties_credential_required()}</span>{/if}
				</p>
				{#each shownCredentialTypes as typeID (typeID)}
					{@const matching = credentials.filter((candidate) => candidate.type === typeID)}
					{@const labels = credentialOptionLabels(matching, addedLabel)}
					{@const needed = credentialRequired && !Object.keys(node.credentials ?? {}).length}
					<div class="grid grid-cols-[minmax(0,1fr)] gap-1">
						<label class="text-xs font-medium leading-tight" for={`credential-${typeID}`}>{credentialTypeName(typeID)}</label>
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
							{#if selectedCredential(typeID) && !credentialDeleted(typeID) && testableType(typeID)}
								<Button variant="outline" class="shrink-0 px-2 text-2xs" disabled={testingCredentialID !== null} onclick={() => void testSelectedCredential(typeID)}>
									{testingCredentialID ? m.credentials_testing() : m.credentials_test()}
								</Button>
							{/if}
						</div>
						{#if credentialDeleted(typeID)}
							<p id={`credential-${typeID}-deleted`} role="alert" class="text-2xs leading-4 text-destructive">{m.properties_credential_deleted()}</p>
						{/if}
						{#if needed || matching.length === 0}
							<!-- One line: what is wrong, and the way out of it. -->
							<p class="text-2xs leading-4 text-muted-foreground">
								{#if needed}<span class="text-destructive">{m.properties_credential_needed()}</span>{/if}
								{#if matching.length === 0}{#if onCreateCredential}<button type="button" class="underline underline-offset-2 hover:text-foreground" data-testid="credential-create-here" onclick={() => onCreateCredential?.(typeID)}>{m.properties_create_credential({ type: credentialTypeName(typeID) })}</button>{:else}<button type="button" class="underline underline-offset-2 hover:text-foreground" onclick={() => void goto('/credentials')}>{m.properties_add_credential_elsewhere({ type: credentialTypeName(typeID) })}</button>{/if}{/if}
							</p>
						{/if}
						{#if credentialTestResult && credentialTestResult.id === selectedCredential(typeID)}
							<p role="status" class={`text-2xs leading-4 ${credentialTestResult.ok ? 'text-success' : 'text-destructive'}`}>{credentialTestResult.ok ? (credentialTestResult.detail ? m.credentials_test_connected_detail({ detail: credentialTestResult.detail }) : m.credentials_test_connected()) : m.credentials_test_failed({ detail: credentialTestResult.detail })}</p>
						{/if}
					</div>
				{/each}
			</div>
		{/if}
	{/if}
{/snippet}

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
					onchange={(event) => {
						// Left empty, it shows the name the node still has.
						if (event.currentTarget.value.trim() === '') event.currentTarget.value = node.name;
						else onRename?.(event.currentTarget.value);
					}}
				/>
			{:else}
				<h2 class="truncate text-sm font-semibold leading-tight">{node.name}</h2>
			{/if}
			<!-- What the node is, once it has a name of its own; its kind until then.
			     The type id is for whoever writes a document by hand: it is with the
			     description, at the end of the panel. -->
			<p class="truncate text-2xs leading-tight text-muted-foreground" data-testid="panel-node-kind">{node.name.startsWith(definition.displayName) ? definition.category : definition.displayName}</p>
		</div>
		{#if definition.trial}<TrialBadge />{/if}
		<!-- Not in a host's page, whose frame opens no window: the link did nothing there. -->
		{#if definition.documentationUrl && !embedded}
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
		{#if trigger && tone}
			<p
				role="note"
				data-trigger-status={tone}
				class="rounded-md border px-2 py-1 text-2xs leading-4 wrap-anywhere {tone === 'failing' ? 'border-destructive/30 bg-destructive/5' : tone === 'warning' ? 'border-warning/40 bg-warning/10' : 'border-border text-muted-foreground'}"
			>
				{#if tone === 'failing' || tone === 'warning'}<span class="font-medium">{tone === 'failing' ? m.trigger_state_failing() : m.trigger_state_warning()}.</span>{:else}<span aria-hidden="true" class="mr-1 inline-block size-1.5 rounded-full align-middle {tone === 'ok' ? 'bg-success' : 'bg-muted-foreground'}"></span>{/if}
				{triggerStatusText(trigger)}
			</p>
		{/if}
		{#if activeTab === 'parameters' && webhookView}
			<WebhookAddress address={webhookView} title={ADDRESS_TITLES[node.type]?.()} endpoint={node.type === API_ENDPOINT_NODE_TYPE} tryable={!readOnly && canListen(node)} onRetry={() => void webhooks.refetch()} />
		{/if}
		<div class="space-y-3" inert={readOnly} class:opacity-70={readOnly}>
			{#if !gateShown}{@render credentialSection()}{/if}
			{#if showNodeState}
				<!-- What the author says about the node rather than how it is
				     configured. Disabled is the document's own flag; the note is n8n's
				     notes and notesInFlow, so both survive an n8n round trip. -->
				<div class="grid gap-2 rounded-lg border border-border bg-background/40 p-2" data-node-state>
					<p class="text-2xs font-medium uppercase tracking-wider text-muted-foreground">{m.properties_state_heading()}</p>
					{#if onDisabledChange}
						<div class="flex min-h-7 items-center justify-between gap-3 text-xs">
							<span id={`node-disabled-label-${node.id}`} class="font-medium">{m.properties_disabled_label()}</span>
							<Switch class="after:-inset-x-2" data-node-disabled checked={Boolean(node.disabled)} aria-labelledby={`node-disabled-label-${node.id}`} aria-describedby={`node-disabled-hint-${node.id}`} onCheckedChange={(checked) => onDisabledChange?.(checked)} />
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
							<Switch class="after:-inset-x-2" data-node-notes-in-flow checked={note.inFlow} aria-labelledby={`node-notes-flow-label-${node.id}`} aria-describedby={`node-notes-flow-hint-${node.id}`} onCheckedChange={(checked) => onNoteChange?.({ inFlow: checked })} />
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
					{:else if signIn && property.key === gateKey}
						{@render credentialSection()}
					{:else}
						<PropertyField {property} value={values[property.key] ?? property.default} bracesEvaluated={evaluatesBraces(node.type)} missing={activeTab === 'parameters' && missingKeys.has(property.key)} siblings={values} shownWith={shownValues} contextKey={loaderContext} ownerKey={node.id} {upstreamNodeNames} {upstreamFieldPaths} {workflowNodeNames} preview={activeTab === 'parameters' ? expressionPreview : undefined} onChange={(value) => onChange(activeTab, property.key, value)} loadOptions={activeTab === 'parameters' ? loadOptions : undefined} loadSchema={activeTab === 'parameters' ? loadSchema : undefined} />
						{#if property.key === gateKey}{@render credentialSection()}{/if}
					{/if}
				{/each}
				{#if activeTab === 'parameters' && node.type === 'kilasflow.schedule' && zone !== undefined && onZone}
					<ScheduleZone {zone} {readOnly} {onZone} {onOpenSettings} />
				{/if}
			{/if}
		</div>
		<!-- Whole, where it can wrap: in a bar at the foot of the panel it was
		     one line, cut off. -->
		<div class="grid gap-1 border-t border-border pt-3 text-2xs leading-4 text-muted-foreground" data-testid="panel-about">
			{#if definition.description}
				<!-- A few say all a careful reader wants to know, which is ten lines
				     under two fields: those open on their first sentence. -->
				{#if about.rest}
					<details class="group">
						<summary class="cursor-pointer list-none">{about.lead} <span class="underline underline-offset-4 group-open:hidden">{m.properties_about_more()}</span></summary>
						<p class="mt-1">{about.rest}</p>
					</details>
				{:else}
					<p>{about.lead}</p>
				{/if}
			{/if}
			<!-- The host's customer has no use for it. -->
			{#if !embedded}<p class="font-mono wrap-anywhere">{definition.type}@{definition.version}</p>{/if}
		</div>
	</div>
</section>

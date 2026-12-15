<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import Copy from '@lucide/svelte/icons/copy';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import Trash2 from '@lucide/svelte/icons/trash-2';

	import { message } from '#lib/api/http.js';
	import {
		createCredential,
		createListCredentialTypes,
		deleteCredential,
		getCredential,
		listCredentials,
		testCredentialPayload,
		updateCredential,
		startCredentialOauth
	} from '#lib/api/generated/credentials/credentials.js';
	import type { CredentialResource, CredentialTypeResource, Field } from '#lib/api/generated/models/index.js';
	import CredentialField from '#lib/components/dashboard/credential-field.svelte';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import {
		connectedAccount,
		connectionState,
		fieldPath,
		fieldProblems,
		isGoogleOAuthType,
		redirectReach,
		serverWrittenField,
		shownFields,
		usesConnect,
		type FieldProblem
	} from '#lib/dashboard/credential-form.js';
	import { defaultScope } from '#lib/dashboard/credential-scope.js';
	import { canTest, testVerdict, type TestVerdict } from '#lib/dashboard/credential-test.js';
	import { deleteParams, isInUseConflict, usageOf, type CredentialUsage } from '#lib/dashboard/credential-usage.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import * as m from '#lib/paraglide/messages.js';

	// The listing is paged by the server, so one request is only its first
	// page: the rows are read to the end before they are shown, or a credential
	// past it would be invisible and unreachable from the editor's picker.
	let rows = $state<CredentialResource[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();

	/** One page of the credential listing: rows from the body, cursor from the header. */
	async function fetchCredentialPage(cursor: string): Promise<CursorPage<CredentialResource>> {
		const response = await listCredentials({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.credentials_error_list());
		return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
	}

	async function loadCredentials() {
		const token = listGuard.start();
		listFailure = null;
		loading = rows.length === 0;
		try {
			const items = await drainPages(fetchCredentialPage);
			if (!listGuard.holds(token)) return;
			rows = items;
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void loadCredentials());

	const types = createListCredentialTypes<CredentialTypeResource[]>(() => ({
		query: {
			select: (response) => {
				if (response.status !== 200) throw new Error(m.credentials_error_types());
				return response.data ?? [];
			}
		}
	}));

	let editorOpen = $state(false);
	let editing = $state<CredentialResource | null>(null);
	let name = $state('');
	let typeID = $state('');
	let fields = $state<Record<string, string>>({});
	let touchedSecrets = $state<Set<string>>(new Set());
	let domains = $state('');
	let saving = $state(false);
	let form = $state<HTMLFormElement | null>(null);
	let deleteOpen = $state(false);
	let pendingDelete = $state<CredentialResource | null>(null);
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);
	// The workflows the delete dialog warns about, read from the credential
	// when the dialog opens. What was shown decides whether the delete forces.
	let deleteUsage = $state<CredentialUsage[]>([]);
	let checkingUsage = $state(false);
	let testResult = $state<TestVerdict | null>(null);
	let testing = $state(false);
	let connecting = $state(false);
	let connectResult = $state<{ ok: boolean; detail: string } | null>(null);
	let stopConnectListen: (() => void) | null = null;

	function stopConnectListener() {
		if (!stopConnectListen) return;
		stopConnectListen();
		stopConnectListen = null;
	}

	onDestroy(stopConnectListener);

	// Connect is the Google types' popup and, since FEAT-c81kp3, the generic
	// OAuth2 credential's too, against the provider its own fields name. The
	// copy around it says Google only for a Google type.
	const connects = $derived(usesConnect(typeID, fields));
	const google = $derived(isGoogleOAuthType(typeID));

	const definition = $derived((types.data ?? []).find((candidate) => candidate.id === typeID) ?? null);
	// The fields the form shows: what Connect writes is never typed, and a
	// field that belongs to another choice (a PEM key while the key type is a
	// passphrase) is left out until that choice is made.
	const visibleFields = $derived(
		shownFields(
			(definition?.fields ?? []).filter((field) => !serverWrittenField(typeID, field.key)),
			fields
		)
	);
	// Why the form cannot be saved, under the field each reason is about: the
	// form's own checks and the server's refusals alike (FEAT-tjcr13). A field
	// is named by its path in the request body, which is how the server
	// locates a refusal. Only the fields on screen are listed, so a refusal
	// about one that is not shown goes to the form's alert.
	const errors = new FormErrors<string>(() => ['name', 'type', 'allowedDomains', ...visibleFields.map((field) => fieldPath(field.key))]);
	// The redirect URL an OAuth type's owner registers with the provider, and
	// who can reach it: an address only this machine or this network resolves
	// is worth saying before Google refuses it.
	const redirectUrl = $derived(definition?.oauthRedirectUrl ?? '');
	const reach = $derived(redirectReach(redirectUrl));
	// A credential that is not saved yet has no account behind it.
	const connection = $derived(connectionState(editing) ?? 'not-connected');
	const account = $derived(connectedAccount(editing));

	let copied = $state(false);
	let copyFailed = $state(false);
	let copyTimer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(copyTimer));

	async function copyRedirectUrl() {
		clearTimeout(copyTimer);
		// The tick answers the click, not the clipboard: a confirmation that
		// waits for the promise reads as a button that did nothing.
		copyFailed = false;
		copied = true;
		try {
			await navigator.clipboard.writeText(redirectUrl);
		} catch {
			// A page served over plain HTTP has no clipboard API. The address is
			// in a selectable field beside the button for exactly that case.
			copyFailed = true;
			copied = false;
		}
		copyTimer = setTimeout(() => {
			copied = false;
			copyFailed = false;
		}, 2500);
	}

	function problemText(field: Field, problem: FieldProblem): string {
		return problem.kind === 'required'
			? m.credentials_error_field_required({ field: field.label })
			: m.credentials_error_field_json({ detail: problem.detail });
	}

	function setField(field: Field, value: string) {
		fields = { ...fields, [field.key]: value };
		if (field.secret) markTouched(field.key);
		errors.clear(fieldPath(field.key));
		testResult = null;
	}
	// What leaving the allowed hosts empty means for the chosen type: a
	// provider key is confined to its provider even then.
	const scope = $derived(defaultScope(definition));
	const hostsHint = $derived(
		scope.kind === 'hosts'
			? m.credentials_allowed_hosts_hint_default({ hosts: scope.hosts.join(', ') })
			: scope.kind === 'derived'
				? m.credentials_allowed_hosts_hint_field({ field: scope.field })
				: m.credentials_allowed_hosts_hint()
	);

	const REDACTED = '••••••••';

	function defaultsFor(id: string): Record<string, string> {
		const next: Record<string, string> = {};
		for (const field of ((types.data ?? []).find((candidate) => candidate.id === id)?.fields ?? [])) {
			if (field.default !== undefined) next[field.key] = field.default;
		}
		return next;
	}

	function nonSecretFields(credential: CredentialResource): Record<string, string> {
		const next: Record<string, string> = {};
		for (const [key, value] of Object.entries(credential.fields ?? {})) {
			if (value === REDACTED) continue;
			next[key] = value;
		}
		return next;
	}

	function markTouched(key: string) {
		touchedSecrets = new Set(touchedSecrets).add(key);
	}

	function onTypeChange(next: string) {
		typeID = next;
		if (!editing) fields = defaultsFor(next);
		errors.reset();
		testResult = null;
		connectResult = null;
	}

	function saveFields(): Record<string, string> {
		const next: Record<string, string> = { ...fields };
		if (editing) {
			for (const field of (definition?.fields ?? [])) {
				if (!field.secret) continue;
				if (touchedSecrets.has(field.key)) continue;
				next[field.key] = REDACTED;
			}
		}
		return next;
	}
	// The server masks only a secret that holds a value, so "Stored" is shown
	// only where there is something stored: an optional key that was never
	// set reads as empty rather than as configured.
	function isSecretStored(field: { key: string; secret: boolean }): boolean {
		return (
			Boolean(editing) &&
			field.secret &&
			!touchedSecrets.has(field.key) &&
			editing?.fields?.[field.key] === REDACTED
		);
	}

	function openCreate() {
		editing = null;
		name = '';
		typeID = types.data?.[0]?.id ?? '';
		fields = defaultsFor(typeID);
		touchedSecrets = new Set();
		domains = '';
		errors.reset();
		deleteError = null;
		connectResult = null;
		editorOpen = true;
	}

	function openEdit(credential: CredentialResource) {
		editing = credential;
		name = credential.name;
		typeID = credential.type;
		// Secret fields render empty with a "Stored" placeholder: the server's
		// redaction marker is never placed in the input, so typing can never
		// save mask bullets as part of the secret. The marker is only sent
		// for a secret the user left untouched.
		fields = nonSecretFields(credential);
		touchedSecrets = new Set();
		domains = (credential.allowedDomains ?? []).join(', ');
		errors.reset();
		deleteError = null;
		connectResult = null;
		editorOpen = true;
	}

	function credentialBody() {
		return {
			name: name.trim(),
			type: typeID,
			fields: saveFields(),
			allowedDomains: domains.split(',').map((entry) => entry.trim()).filter(Boolean)
		};
	}

	async function persist(): Promise<CredentialResource | null> {
		// What the form can tell without asking is checked here, all of it at
		// once, and kept where a refusal from the server is kept: under the
		// field, which then takes focus.
		errors.reset();
		if (!name.trim()) errors.set('name', m.credentials_error_name_required());
		const problems = fieldProblems(visibleFields, fields, (key) =>
			visibleFields.some((field) => field.key === key && isSecretStored(field))
		);
		for (const field of visibleFields) {
			const problem = problems[field.key];
			if (problem) errors.set(fieldPath(field.key), problemText(field, problem));
		}
		if (errors.blocked) {
			void focusFirstInvalid(form);
			return null;
		}
		saving = true;
		try {
			if (editing) {
				const response = await updateCredential(editing.id, credentialBody());
				if (response.status !== 200) throw new Error(m.credentials_error_save());
				editing = response.data;
				await loadCredentials();
				return response.data;
			}
			const response = await createCredential(credentialBody());
			if (response.status !== 201) throw new Error(m.credentials_error_save());
			editing = response.data;
			await loadCredentials();
			return response.data;
		} catch (error) {
			errors.fail(error);
			if (errors.blocked) void focusFirstInvalid(form);
			return null;
		} finally {
			saving = false;
		}
	}

	async function save() {
		const stored = await persist();
		if (stored) editorOpen = false;
	}

	async function connect() {
		stopConnectListener();
		connecting = true;
		connectResult = null;
		try {
			const stored = editing ?? (await persist());
			if (!stored) return;
			const response = await startCredentialOauth(stored.id);
			if (response.status !== 200) throw new Error(m.credentials_error_connect());
			const popup = window.open(response.data.authorizeUrl, 'kilasflow-oauth', 'popup=yes,width=480,height=720');
			if (!popup) {
				connectResult = { ok: false, detail: google ? m.credentials_error_popup() : m.credentials_oauth2_error_popup() };
				return;
			}
			const onMessage = (event: MessageEvent) => {
				if (event.origin !== window.location.origin) return;
				const payload = event.data as { source?: string; ok?: boolean; error?: string } | null;
				if (!payload || payload.source !== 'kilasflow-oauth') return;
				stopConnectListener();
				connectResult = payload.ok
					? { ok: true, detail: '' }
					: { ok: false, detail: payload.error ?? '' };
				// The row is read again so the dialog says "Connected" from what
				// the server stored, not from the popup's word for it.
				void loadCredentials().then(() => {
					const refreshed = rows.find((row) => row.id === stored.id);
					if (refreshed && editing?.id === refreshed.id) editing = refreshed;
				});
			};
			const timer = window.setInterval(() => {
				if (popup.closed) stopConnectListener();
			}, 400);
			window.addEventListener('message', onMessage);
			stopConnectListen = () => {
				window.removeEventListener('message', onMessage);
				window.clearInterval(timer);
			};
		} catch (error) {
			connectResult = { ok: false, detail: message(error) };
		} finally {
			connecting = false;
		}
	}

	function askDelete(credential: CredentialResource) {
		pendingDelete = credential;
		deleteError = null;
		deleteUsage = [];
		deleteOpen = true;
		void loadUsage(credential.id);
	}

	// A failed read leaves the list empty and the dialog's generic warning in
	// place; the server still refuses a delete that would break a workflow.
	async function loadUsage(id: string) {
		checkingUsage = true;
		try {
			const response = await getCredential(id);
			if (response.status === 200 && pendingDelete?.id === id) deleteUsage = usageOf(response.data);
		} catch {
			// The refusal on delete is the backstop.
		} finally {
			if (pendingDelete?.id === id) checkingUsage = false;
		}
	}

	async function confirmDelete() {
		if (!pendingDelete || deleting) return;
		const id = pendingDelete.id;
		deleting = true;
		deleteError = null;
		try {
			await deleteCredential(id, deleteParams(deleteUsage));
			await loadCredentials();
			deleteOpen = false;
			pendingDelete = null;
		} catch (error) {
			deleteError = message(error);
			// A workflow attached it after the dialog opened: show which one,
			// and the next confirm deletes knowing about it.
			if (isInUseConflict(error)) await loadUsage(id);
		} finally {
			deleting = false;
		}
	}
	async function testCurrent() {
		testResult = null;
		if (!typeID) return;
		errors.reset();
		testing = true;
		try {
			// The scope in the form goes with the test, so the probe is held to
			// the hosts this credential will be saved with. For an edit that
			// reuses a stored secret, the server narrows it further to the
			// stored scope.
			const payload = {
				fields: saveFields(),
				allowedDomains: credentialBody().allowedDomains,
				...(editing ? { credentialId: editing.id } : {})
			};
			const response = await testCredentialPayload(typeID, payload);
			if (response.status !== 200) throw new Error(m.credentials_error_test());
			testResult = testVerdict(response.data);
		} catch (error) {
			// A payload the server would not test is refused the way a save is:
			// under the field it names. Anything else is the test's own answer.
			errors.fail(error);
			if (errors.blocked) void focusFirstInvalid(form);
			else {
				errors.reset();
				testResult = { kind: 'failed', detail: message(error) };
			}
		} finally {
			testing = false;
		}
	}
</script>

<svelte:head>
	<title>{m.credentials_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_credentials()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">
				{m.credentials_description()}
			</p>
		{/snippet}
		{#snippet actions()}
			<Button onclick={openCreate} disabled={types.isPending} class="w-full sm:w-auto">
				<KeyRound aria-hidden="true" />
				{m.credentials_new()}
			</Button>
		{/snippet}
	</PageHeader>

	{#if deleteError && !deleteOpen}
		<p role="alert" class="mt-4 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{m.credentials_delete_failed({ message: deleteError })}</p>
	{/if}
	<div class="mt-4">
		<ListStates
			label={m.nav_credentials()}
			loading={loading}
			failed={listFailure !== null}
			error={listFailure}
			count={rows.length}
			rows={2}
			rowClass="h-(--kf-row-h-2line)"
			onRetry={() => void loadCredentials()}
			emptyIcon={KeyRound}
			emptyTitle={m.credentials_empty_title()}
			emptyBody={m.credentials_empty_body()}
		>
			<ul aria-label={m.nav_credentials()} class="divide-y divide-border overflow-hidden rounded-lg border border-border">
				{#each rows as credential (credential.id)}
					{@const typeName = (types.data ?? []).find((candidate) => candidate.id === credential.type)?.displayName ?? credential.type}
					{@const state = connectionState(credential)}
					{@const signedInAs = connectedAccount(credential)}
					<li class="flex min-h-(--kf-row-h-2line) items-center gap-3 px-3 py-1">
						<div class="min-w-0 flex-1">
							<p class="flex items-center gap-2">
								<span class="truncate text-sm font-medium">{credential.name}</span>
								{#if state}
									<StatusBadge
										class="shrink-0"
										status={state === 'connected' ? 'active' : 'not-connected'}
										label={state === 'connected' ? m.credentials_connected() : m.credentials_not_connected()}
									/>
								{/if}
								<!-- Beside the badge, so the two read as one sentence, and
								     outside it, so a long address is cut short. It takes
								     only the room the name leaves: the name is what a row
								     is found by, and the dialog shows the address in full. -->
								{#if signedInAs}
									<span data-testid="credential-account" class="min-w-0 flex-1 basis-0 truncate text-xs text-muted-foreground" title={signedInAs}>{m.credentials_connected_as({ account: signedInAs })}</span>
								{/if}
							</p>
							<p class="truncate text-xs text-muted-foreground" title={`${typeName} · ${(credential.allowedDomains ?? []).length > 0 ? (credential.allowedDomains ?? []).join(', ') : m.credentials_any_host()}`}>
								{typeName}
								· {(credential.allowedDomains ?? []).length > 0 ? (credential.allowedDomains ?? []).join(', ') : m.credentials_any_host()}
							</p>
						</div>
						<Button variant="outline" onclick={() => openEdit(credential)}>{m.credentials_edit()}</Button>
						<Button variant="ghost" aria-label={m.credentials_delete_aria({ name: credential.name })} onclick={() => askDelete(credential)}>
							<Trash2 aria-hidden="true" class="size-4 text-destructive" />
						</Button>
					</li>
				{/each}
			</ul>
		</ListStates>
	</div>

	<Dialog.Root bind:open={editorOpen}>
		<!-- Wider than the default dialog: an OAuth type carries a redirect URL
		     and a JSON type an editor, and both overflowed 384px. -->
		<Dialog.Content aria-describedby="credential-form-description" class="sm:max-w-lg">
			<Dialog.Header>
				<Dialog.Title>{editing ? m.credentials_edit_title() : m.credentials_new()}</Dialog.Title>
				<Dialog.Description id="credential-form-description">
					{editing ? m.credentials_form_description_edit() : m.credentials_form_description_new()}
				</Dialog.Description>
			</Dialog.Header>
			<form bind:this={form} class="grid min-w-0 gap-4" novalidate onsubmit={(event) => { event.preventDefault(); void save(); }}>
				<div class="grid gap-2">
					<label for="credential-name" class="text-sm font-medium">{m.credentials_name()}<span aria-hidden="true" class="text-destructive"> *</span></label>
					<Input
						id="credential-name"
						bind:value={name}
						placeholder={m.credentials_name_placeholder()}
						aria-required="true"
						aria-invalid={errors.of('name') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('name') && 'credential-name-error')}
						oninput={() => errors.clear('name')}
					/>
					<FieldError id="credential-name-error" text={errors.of('name')} />
				</div>
				<div class="grid gap-2">
					<label for="credential-type" class="text-sm font-medium">{m.credentials_type()}</label>
					<select
						id="credential-type"
						value={typeID}
						disabled={Boolean(editing)}
						aria-invalid={errors.of('type') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('type') && 'credential-type-error', definition?.description && 'credential-type-description')}
						onchange={(event) => onTypeChange(event.currentTarget.value)}
						class="h-7 rounded-md border border-input bg-background px-2 text-xs disabled:opacity-60 aria-invalid:border-destructive"
					>
						{#each types.data ?? [] as candidate (candidate.id)}
							<option value={candidate.id}>{candidate.displayName}</option>
						{/each}
					</select>
					<FieldError id="credential-type-error" text={errors.of('type')} />
					{#if definition?.description}<p id="credential-type-description" class="text-xs leading-5 text-muted-foreground">{definition.description}</p>{/if}
				</div>
				{#if redirectUrl && connects}
					<div
						class="grid gap-2"
						role="group"
						aria-labelledby="credential-oauth-redirect-label"
						aria-describedby={reach === 'public' ? 'credential-oauth-redirect-help' : 'credential-oauth-redirect-help credential-oauth-redirect-reach'}
					>
						<p id="credential-oauth-redirect-label" class="text-sm font-medium">{m.credentials_oauth_redirect_label()}</p>
						<div class="flex items-start gap-2">
							<!-- Wrapped rather than cut off, as the webhook address is: an
							     address registered one character short is refused. -->
							<code
								data-testid="oauth-redirect-url"
								class="min-w-0 flex-1 break-all rounded-lg border border-border bg-muted/40 px-2 py-1 font-mono text-xs leading-5 select-all"
							>{redirectUrl}</code>
							<Button type="button" variant="outline" class="shrink-0" aria-label={m.credentials_copy_redirect_aria()} onclick={() => void copyRedirectUrl()}>
								{#if copied}
									<Check aria-hidden="true" />{m.credentials_copied()}
								{:else}
									<Copy aria-hidden="true" />{m.credentials_copy()}
								{/if}
							</Button>
							<span role="status" class="sr-only">{copied ? m.credentials_copied() : ''}</span>
						</div>
						<p id="credential-oauth-redirect-help" class="text-xs leading-5 text-muted-foreground">{google ? m.credentials_oauth_redirect_help() : m.credentials_oauth2_redirect_help()}</p>
						{#if reach !== 'public'}
							<p id="credential-oauth-redirect-reach" class="rounded-lg border border-(--kf-warning)/30 bg-(--kf-warning-subtle) px-3 py-1 text-xs leading-5 text-(--kf-warning)">
								{reach === 'loopback'
									? m.credentials_oauth_redirect_loopback()
									: google
										? m.credentials_oauth_redirect_private()
										: m.credentials_oauth2_redirect_private()}
							</p>
						{/if}
						{#if copyFailed}<p role="alert" class="text-xs leading-5 text-destructive">{m.credentials_copy_failed()}</p>{/if}
					</div>
				{/if}
				{#each visibleFields as field (field.key)}
					<CredentialField
						{field}
						value={fields[field.key] ?? ''}
						stored={isSecretStored(field)}
						error={errors.of(fieldPath(field.key))}
						onChange={(value) => setField(field, value)}
					/>
				{/each}
				{#if connects}
					<!-- min-w-0 twice: a grid item is as wide as its longest unbroken
					     line unless told otherwise, and an address is one. -->
					<div class="grid min-w-0 gap-2 rounded-lg border border-border p-3" role="group" aria-labelledby="credential-account-label">
						<div class="flex min-w-0 flex-wrap items-center justify-between gap-2">
							<p class="flex min-w-0 max-w-full items-center gap-2">
								<span id="credential-account-label" class="shrink-0 text-sm font-medium">{google ? m.credentials_account() : m.credentials_oauth2_account()}</span>
								<StatusBadge
									class="shrink-0"
									status={connection === 'connected' ? 'active' : 'not-connected'}
									label={connection === 'connected' ? m.credentials_connected() : m.credentials_not_connected()}
								/>
								{#if account}
									<span data-testid="credential-account" class="min-w-0 truncate text-xs text-muted-foreground" title={account}>{m.credentials_connected_as({ account })}</span>
								{/if}
							</p>
							<Button type="button" variant="outline" onclick={() => void connect()} disabled={saving || connecting}>
								{#if google}
									{connecting ? m.credentials_connecting() : connection === 'connected' ? m.credentials_reconnect() : m.credentials_connect()}
								{:else}
									{connecting ? m.credentials_oauth2_connecting() : connection === 'connected' ? m.credentials_oauth2_reconnect() : m.credentials_oauth2_connect()}
								{/if}
							</Button>
						</div>
						<p class="text-xs leading-5 text-muted-foreground">{google ? m.credentials_connect_hint() : m.credentials_oauth2_connect_hint()}</p>
						{#if connectResult}
							<p role="status" class={`text-sm ${connectResult.ok ? 'text-success' : 'text-destructive'}`}>{connectResult.ok
								? google
									? m.credentials_connect_ok()
									: m.credentials_oauth2_connect_ok()
								: google
									? m.credentials_connect_failed({ detail: connectResult.detail })
									: m.credentials_oauth2_connect_failed({ detail: connectResult.detail })}</p>
						{/if}
					</div>
				{/if}
				<div class="grid gap-2">
					<label for="credential-domains" class="text-sm font-medium">{m.credentials_allowed_hosts()}</label>
					<Input
						id="credential-domains"
						bind:value={domains}
						placeholder={scope.kind === 'hosts' ? scope.hosts.join(', ') : m.credentials_allowed_hosts_placeholder()}
						aria-invalid={errors.of('allowedDomains') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('allowedDomains') && 'credential-domains-error', 'credential-domains-hint')}
						oninput={() => errors.clear('allowedDomains')}
					/>
					<FieldError id="credential-domains-error" text={errors.of('allowedDomains')} />
					<p id="credential-domains-hint" class="text-xs leading-5 text-muted-foreground">{hostsHint}</p>
				</div>
				{#if testResult}
					{#if testResult.kind === 'ok'}
						<p role="status" class="text-sm text-success">{testResult.detail ? m.credentials_test_connected_detail({ detail: testResult.detail }) : m.credentials_test_connected()}</p>
					{:else if testResult.kind === 'untestable'}
						<p role="status" class="text-sm text-muted-foreground">{m.credentials_test_untestable()}</p>
					{:else}
						<p role="status" class="text-sm text-destructive">{m.credentials_test_failed({ detail: testResult.detail })}</p>
					{/if}
				{/if}
				{#if errors.form}<p role="alert" class="text-sm text-destructive">{errors.form}</p>{/if}
				<Dialog.Footer class="sm:flex-wrap">
					{#if canTest(definition)}
						<Button type="button" variant="outline" onclick={() => void testCurrent()} disabled={saving || testing}>{testing ? m.credentials_testing() : m.credentials_test()}</Button>
					{/if}
					<Button type="button" variant="outline" onclick={() => (editorOpen = false)} disabled={saving}>{m.credentials_cancel()}</Button>
					<Button type="submit" disabled={saving}>{saving ? m.credentials_saving() : m.credentials_save()}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root bind:open={deleteOpen}>
		<Dialog.Content aria-describedby="credential-delete-description">
			<Dialog.Header>
				<Dialog.Title>{m.credentials_delete_title({ name: pendingDelete?.name ?? m.credentials_delete_unnamed() })}</Dialog.Title>
				<Dialog.Description id="credential-delete-description">
					{m.credentials_delete_body()}
				</Dialog.Description>
			</Dialog.Header>
			{#if checkingUsage}
				<p class="text-sm text-muted-foreground">{m.credentials_delete_checking()}</p>
			{:else if deleteUsage.length > 0}
				<div class="space-y-2 text-sm">
					<p>{m.credentials_delete_in_use()}</p>
					<ul class="list-disc space-y-1 pl-5">
						{#each deleteUsage as user (user.workflowId)}
							<li>
								<a class="font-medium text-(--kf-accent-text) underline underline-offset-2" href={`/app/workflows/${encodeURIComponent(user.workflowId)}`}>{user.name}</a>
								{#if user.active}<span class="text-muted-foreground"> ({m.credentials_delete_usage_active()})</span>{/if}
								{#if user.nodes.length > 0}<span class="block text-muted-foreground">{m.credentials_delete_usage_nodes({ nodes: user.nodes.join(', ') })}</span>{/if}
							</li>
						{/each}
					</ul>
				</div>
			{/if}
			{#if deleteError}<p role="alert" class="text-sm text-destructive">{deleteError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (deleteOpen = false)} disabled={deleting}>{m.credentials_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmDelete()} disabled={deleting || checkingUsage}>
					{deleting ? m.credentials_deleting() : deleteUsage.length > 0 ? m.credentials_delete_anyway() : m.credentials_delete()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>

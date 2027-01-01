<script lang="ts">
	import { onDestroy } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import Copy from '@lucide/svelte/icons/copy';

	import { holdPage, message } from '#lib/api/http.js';
	import {
		createCredential,
		getCredential,
		testCredentialPayload,
		updateCredential,
		startCredentialOauth
	} from '#lib/api/generated/credentials/credentials.js';
	import type { CredentialResource, CredentialTypeResource, Field } from '#lib/api/generated/models/index.js';
	import CredentialField from '#lib/components/dashboard/credential-field.svelte';
	import SearchSelect from '#lib/components/dashboard/search-select.svelte';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import {
		connectedAccount,
		connectionState,
		fieldPath,
		fieldProblems,
		isGoogleOAuthType,
		isMicrosoftOAuthType,
		readFromPaste,
		redirectReach,
		serverWrittenField,
		shownFields,
		usesConnect,
		type FieldProblem
	} from '#lib/dashboard/credential-form.js';
	import { defaultScope } from '#lib/dashboard/credential-scope.js';
	import { canTest, testVerdict, type TestVerdict } from '#lib/dashboard/credential-test.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { toast } from 'svelte-sonner';
	import * as m from '#lib/paraglide/messages.js';
	import { copyToClipboard } from '#lib/clipboard.js';

	// The form that creates or edits one credential. The credentials page
	// opens it from its list, and the workflow editor opens it from a node's
	// credential picker, so a missing credential is made without leaving the
	// canvas. Whoever opens it hears about each save through onSaved.
	let {
		types = [],
		onSaved,
		fallbackFocus
	}: {
		/** Every credential type the server offers, for the type picker and its fields. */
		types?: CredentialTypeResource[];
		/**
		 * Called with the stored credential after each save or reconnect.
		 * `created` is true only for the save that made it, so a caller that
		 * acts on a new credential acts once, and never on an edit.
		 */
		onSaved?: (credential: CredentialResource, change: { created: boolean }) => void | Promise<void>;
		/**
		 * Where focus goes on close when the control that opened the form is
		 * gone, as a "create one" link is once there is something to pick.
		 */
		fallbackFocus?: () => HTMLElement | null | undefined;
	} = $props();

	// The control the form was opened from. The dialog hands focus back to it
	// on close; when a save has removed it, fallbackFocus says where instead.
	let opener: Element | null = null;

	function noteOpener() {
		opener = typeof document === 'undefined' ? null : document.activeElement;
	}

	function returnFocus(event: Event) {
		if (opener?.isConnected) return;
		const target = fallbackFocus?.();
		if (!target) return;
		event.preventDefault();
		target.focus();
	}

	/**
	 * With the type and the name filled in, what is left to type is the key:
	 * the caret starts there rather than on a name that is fine as it is.
	 */
	function startAtFirstEmptyField(event: Event) {
		if (editing || !typeID) return;
		const first = [...(form?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>('[data-credential-field] :is(input, textarea):not([type="hidden"])') ?? [])].find((input) => input.value === '');
		if (!first) return;
		event.preventDefault();
		first.focus();
	}

	let open = $state(false);
	// A background request that finds the session gone must not take a half-filled
	// form with it.
	$effect(() => (open ? holdPage() : undefined));
	let typeLocked = $state(false);
	let editing = $state<CredentialResource | null>(null);
	let name = $state('');
	// A new credential is called after its type until someone names it.
	let nameTyped = $state(false);
	let typeID = $state('');
	let fields = $state<Record<string, string>>({});
	let touchedSecrets = $state<Set<string>>(new Set());
	let domains = $state('');
	let saving = $state(false);
	let form = $state<HTMLFormElement | null>(null);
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
	// copy around it says Google only for a Google type, and Microsoft only
	// for a Microsoft one.
	const connects = $derived(usesConnect(typeID, fields));
	const google = $derived(isGoogleOAuthType(typeID));
	const microsoft = $derived(isMicrosoftOAuthType(typeID));

	const definition = $derived(types.find((candidate) => candidate.id === typeID) ?? null);
	const typeOptions = $derived(types.map((candidate) => ({ value: candidate.id, label: candidate.displayName })));
	// Above the dialog, which sits at z-[60] over the import report sheet (z-50): a select list's own z-50 would open beneath it.
	const POPUP_ABOVE_DIALOG = 'z-[70]';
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
		// The toast confirms or names the failure. With no clipboard API the
		// address stays in a selectable field beside the button.
		if (!(await copyToClipboard(redirectUrl))) {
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
		const read = readFromPaste(typeID, field.key, value);
		fields = { ...fields, [field.key]: value, ...read };
		if (field.secret) markTouched(field.key);
		for (const key of [field.key, ...Object.keys(read)]) errors.clear(fieldPath(key));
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
		for (const field of (types.find((candidate) => candidate.id === id)?.fields ?? [])) {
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

	function defaultName(id: string): string {
		const type = types.find((candidate) => candidate.id === id);
		return type ? m.credentials_default_name({ type: type.displayName }) : '';
	}

	function markTouched(key: string) {
		touchedSecrets = new Set(touchedSecrets).add(key);
	}

	function onTypeChange(next: string) {
		typeID = next;
		if (!editing) {
			fields = defaultsFor(next);
			if (!nameTyped) name = defaultName(next);
		}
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

	/**
	 * Opens the form for a new credential. A caller that already knows the
	 * type (a node asking for one) passes it, and may hold it there; without
	 * one the form starts at the type, which everything under it depends on.
	 * The name starts as the type's name, which is what most people call it.
	 */
	export function openCreate(presetType = '', lockType = false) {
		// A popup from an earlier form must not report into this one.
		stopConnectListener();
		noteOpener();
		editing = null;
		name = defaultName(presetType);
		nameTyped = false;
		typeID = presetType;
		typeLocked = Boolean(presetType) && lockType;
		fields = defaultsFor(typeID);
		touchedSecrets = new Set();
		domains = '';
		errors.reset();
		testResult = null;
		connectResult = null;
		open = true;
	}

	export function openEdit(credential: CredentialResource) {
		typeLocked = false;
		stopConnectListener();
		noteOpener();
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
		testResult = null;
		connectResult = null;
		open = true;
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
		if (!typeID) errors.set('type', m.credentials_error_type_required());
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
				await onSaved?.(response.data, { created: false });
				return response.data;
			}
			const response = await createCredential(credentialBody());
			if (response.status !== 201) throw new Error(m.credentials_error_save());
			editing = response.data;
			await onSaved?.(response.data, { created: true });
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
		if (!stored) return;
		open = false;
		toast.success(m.credentials_saved_toast({ name: stored.name }));
	}

	async function refresh(id: string) {
		try {
			const response = await getCredential(id);
			if (response.status !== 200) return;
			if (editing?.id === id) editing = response.data;
			await onSaved?.(response.data, { created: false });
		} catch {
			// The dialog keeps what it showed; the connect result says how it went.
		}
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
				void refresh(stored.id);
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
			// A working connection is a confirmation, so it goes to the one toast
			// system; a failure stays in the dialog with its reason beside the form.
			if (testResult.kind === 'ok') {
				toast.success(testResult.detail ? m.credentials_test_ok_detail_toast({ detail: testResult.detail }) : m.credentials_test_ok_toast());
				testResult = null;
			}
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

<Dialog.Root bind:open>
	<!-- Wider than the default dialog: an OAuth type carries a redirect URL
	     and a JSON type an editor, and both overflowed 384px. -->
	<!-- A layer above the sheets: the import and paste reports open this form
	     while their own sheet stays open, and a sheet mounted after this
	     dialog would otherwise cover it. -->
	<Dialog.Content aria-describedby="credential-form-description" size="md" class="z-[60]" overlayClass="z-[60]" onOpenAutoFocus={startAtFirstEmptyField} onCloseAutoFocus={returnFocus}>
		<Dialog.Header>
			<Dialog.Title>{editing ? m.credentials_edit_title() : m.credentials_new()}</Dialog.Title>
			<Dialog.Description id="credential-form-description">
				{editing ? m.credentials_form_description_edit() : m.credentials_form_description_new()}
			</Dialog.Description>
		</Dialog.Header>
		<form bind:this={form} class="grid min-w-0 gap-4" novalidate onsubmit={(event) => { event.preventDefault(); void save(); }}>
			<div class="grid gap-2">
				<label for="credential-type" class="text-sm font-medium">{m.credentials_type()}<span aria-hidden="true" class="text-destructive"> *</span></label>
				<!-- Sixty types and more: typing finds one. -->
				<SearchSelect
					id="credential-type"
					value={typeID}
					options={typeOptions}
					disabled={Boolean(editing) || typeLocked}
					placeholder={m.credentials_type_placeholder()}
					emptyText={m.credentials_type_no_match()}
					toggleLabel={m.credentials_type_toggle()}
					invalid={Boolean(errors.of('type'))}
					describedby={describedBy(errors.of('type') && 'credential-type-error', definition?.description && 'credential-type-description')}
					onchange={onTypeChange}
					contentClass={POPUP_ABOVE_DIALOG}
				/>
				<FieldError id="credential-type-error" text={errors.of('type')} />
				{#if definition?.description}<p id="credential-type-description" class="text-xs leading-5 text-muted-foreground">{definition.description}</p>{/if}
			</div>
			<div class="grid gap-2">
				<label for="credential-name" class="text-sm font-medium">{m.credentials_name()}<span aria-hidden="true" class="text-destructive"> *</span></label>
				<Input
					id="credential-name"
					bind:value={name}
					placeholder={m.credentials_name_placeholder()}
					aria-required="true"
					aria-invalid={errors.of('name') ? 'true' : undefined}
					aria-describedby={describedBy(errors.of('name') && 'credential-name-error')}
					oninput={() => { nameTyped = true; errors.clear('name'); }}
				/>
				<FieldError id="credential-name-error" text={errors.of('name')} />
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
					<p id="credential-oauth-redirect-help" class="text-xs leading-5 text-muted-foreground">{google ? m.credentials_oauth_redirect_help() : microsoft ? m.credentials_oauth_redirect_help_microsoft() : m.credentials_oauth2_redirect_help()}</p>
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
					selectContentClass={POPUP_ABOVE_DIALOG}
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
							<span id="credential-account-label" class="shrink-0 text-sm font-medium">{google ? m.credentials_account() : microsoft ? m.credentials_account_microsoft() : m.credentials_oauth2_account()}</span>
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
							{:else if microsoft}
								{connecting
									? m.credentials_connecting_microsoft()
									: connection === 'connected'
										? m.credentials_reconnect_microsoft()
										: m.credentials_connect_microsoft()}
							{:else}
								{connecting ? m.credentials_oauth2_connecting() : connection === 'connected' ? m.credentials_oauth2_reconnect() : m.credentials_oauth2_connect()}
							{/if}
						</Button>
					</div>
					<p class="text-xs leading-5 text-muted-foreground">
						{google ? m.credentials_connect_hint() : microsoft ? m.credentials_connect_hint_microsoft() : m.credentials_oauth2_connect_hint()}
					</p>
					{#if connectResult}
						<p role="status" class={`text-sm ${connectResult.ok ? 'text-success' : 'text-destructive'}`}>{connectResult.ok
							? google
								? m.credentials_connect_ok()
								: microsoft
									? m.credentials_connect_ok_microsoft()
									: m.credentials_oauth2_connect_ok()
							: google
								? m.credentials_connect_failed({ detail: connectResult.detail })
								: microsoft
									? m.credentials_connect_failed_microsoft({ detail: connectResult.detail })
									: m.credentials_oauth2_connect_failed({ detail: connectResult.detail })}</p>
					{/if}
				</div>
			{/if}
			{#if typeID}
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
			{/if}
			{#if testResult}
				{#if testResult.kind === 'untestable'}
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
				<Button type="button" variant="outline" onclick={() => (open = false)} disabled={saving}>{m.credentials_cancel()}</Button>
				<Button type="submit" disabled={saving}>{saving ? m.credentials_saving() : m.credentials_save()}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>

<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import Copy from '@lucide/svelte/icons/copy';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import UserRoundPlus from '@lucide/svelte/icons/user-round-plus';

	import { createOwner } from '#lib/api/generated/auth/auth.js';
	import type { SetupOutputBody } from '#lib/api/generated/models/index.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { isExposedPage, readSetup, safeNext, takeSetupCode } from '#lib/dashboard/auth-mode.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * Creates the account that owns this server: the first page of a new one,
	 * and the way to turn sign-in on for one that ran without it. The server
	 * says which of the two it is and whether the visitor has to prove, with the
	 * code from its log, that the server is theirs.
	 */
	const MIN_PASSWORD = 8;
	const CODE_SHAPE = 'XXXX-XXXX-XXXX-XXXX';
	const LOG_COMMAND = "docker compose logs kilasflow | grep 'setup#'";

	const next = $derived(safeNext(page.url.searchParams.get('next')));

	let setup = $state<SetupOutputBody | null>(null);
	let unreachable = $state(false);
	let exposed = $state(false);
	let linked = $state(false);

	let name = $state('');
	let email = $state('');
	let password = $state('');
	let code = $state('');
	let creating = $state(false);
	let form = $state<HTMLFormElement | null>(null);
	const errors = new FormErrors(['name', 'email', 'password', 'code'] as const);

	async function load() {
		unreachable = false;
		const answer = await readSetup();
		if (!answer) {
			unreachable = true;
		} else if (answer.state === 'done') {
			// /login passes a visitor on when there is nothing to sign in to.
			window.location.replace('/login');
		} else {
			setup = answer;
		}
	}

	function readLink() {
		const carried = takeSetupCode(window.location, window.history);
		if (!carried) return;
		code = carried;
		linked = true;
		errors.clear('code');
	}

	onMount(() => {
		readLink();
		exposed = isExposedPage();
		void load();
	});

	async function submit(event: Event) {
		event.preventDefault();
		errors.reset();
		if (!email.trim()) errors.set('email', m.setup_email_required());
		else if (!/^[^@\s]+@[^@\s]+$/.test(email.trim())) errors.set('email', m.setup_email_invalid());
		if ([...password].length < MIN_PASSWORD) errors.set('password', m.setup_password_short());
		if (setup?.codeRequired && !code.trim()) errors.set('code', m.setup_code_required());
		if (errors.blocked) {
			void focusFirstInvalid(form);
			return;
		}
		creating = true;
		try {
			const response = await createOwner({
				email: email.trim(),
				password,
				...(name.trim() ? { name: name.trim() } : {}),
				...(code.trim() ? { code: code.trim() } : {})
			});
			if (response.status !== 200) throw new Error(m.setup_error_unexpected_response());
			// A fresh load rather than a navigation: whatever this tab read from
			// the server before belongs to nobody in particular.
			window.location.assign(next);
			return;
		} catch (thrown) {
			errors.fail(thrown);
		}
		creating = false;
		if (errors.blocked) void focusFirstInvalid(form);
	}
</script>

<!-- The link from the log, pasted into the tab this page is already open in. -->
<svelte:window onhashchange={readLink} />

<svelte:head>
	<title>{m.setup_page_title()}</title>
</svelte:head>

<main class="mx-auto grid min-h-dvh w-full max-w-md place-items-center px-4 py-16">
	{#if unreachable}
		<section class="w-full rounded-xl border border-border bg-card p-6 text-center shadow-sm">
			<p role="alert" class="text-sm">{m.setup_unreachable()}</p>
			<Button class="mt-4" variant="outline" onclick={() => void load()}>{m.setup_retry()}</Button>
		</section>
	{:else if setup}
		<section aria-labelledby="setup-title" class="w-full rounded-xl border border-border bg-card p-6 shadow-sm">
			<div class="flex items-center gap-2">
				<span aria-hidden="true" class="grid size-6 place-items-center rounded bg-primary text-xs font-semibold text-primary-foreground">K</span>
				<h1 id="setup-title" class="text-base font-semibold tracking-tight">{m.setup_title()}</h1>
			</div>
			<p class="mt-1 text-xs leading-5 text-muted-foreground">
				{setup.state === 'open' ? m.setup_open_explanation() : m.setup_new_explanation()}
			</p>

			{#if setup.state === 'open'}
				<div class="mt-4 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs leading-5">
					<h2 class="font-medium">{m.setup_open_changes()}</h2>
					<ul class="mt-1 list-disc space-y-1 pl-4 text-muted-foreground">
						<li>{m.setup_open_change_sign_in()}</li>
						<li>{m.setup_open_change_clients()}</li>
						<li>{m.setup_open_change_keys()}</li>
						<li>{m.setup_open_change_public()}</li>
					</ul>
				</div>
			{/if}

			<form bind:this={form} novalidate class="mt-5 grid gap-4" onsubmit={submit}>
				<div class="grid gap-2">
					<label for="setup-name" class="text-sm font-medium">
						{m.setup_name()} <span class="font-normal text-muted-foreground">({m.setup_optional()})</span>
					</label>
					<Input
						id="setup-name"
						autocomplete="name"
						autofocus
						maxlength={255}
						bind:value={name}
						placeholder={m.setup_name_placeholder()}
						aria-invalid={errors.of('name') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('name') && 'setup-name-error')}
						oninput={() => errors.clear('name')}
					/>
					<FieldError id="setup-name-error" text={errors.of('name')} />
				</div>
				<div class="grid gap-2">
					<label for="setup-email" class="text-sm font-medium">{m.auth_email()}</label>
					<Input
						id="setup-email"
						type="email"
						autocomplete="username"
						maxlength={255}
						bind:value={email}
						placeholder={m.setup_email_placeholder()}
						aria-invalid={errors.of('email') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('email') && 'setup-email-error')}
						oninput={() => errors.clear('email')}
					/>
					<FieldError id="setup-email-error" text={errors.of('email')} />
				</div>
				<div class="grid gap-2">
					<label for="setup-password" class="text-sm font-medium">{m.auth_password()}</label>
					<Input
						id="setup-password"
						type="password"
						autocomplete="new-password"
						bind:value={password}
						aria-invalid={errors.of('password') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('password') ? 'setup-password-error' : 'setup-password-hint')}
						oninput={() => errors.clear('password')}
					/>
					<FieldError id="setup-password-error" text={errors.of('password')} />
					{#if !errors.of('password')}<p id="setup-password-hint" class="text-xs leading-5 text-muted-foreground">{m.setup_password_hint()}</p>{/if}
				</div>
				{#if setup.codeRequired}
					<div class="grid gap-2">
						<label for="setup-code" class="text-sm font-medium">{m.setup_code()}</label>
						<Input
							id="setup-code"
							class="font-mono"
							autocomplete="off"
							autocapitalize="characters"
							spellcheck="false"
							maxlength={64}
							bind:value={code}
							placeholder={CODE_SHAPE}
							aria-invalid={errors.of('code') ? 'true' : undefined}
							aria-describedby={describedBy(errors.of('code') && 'setup-code-error', !linked && 'setup-code-hint')}
							oninput={() => errors.clear('code')}
						/>
						<FieldError id="setup-code-error" text={errors.of('code')} />
						{#if !linked || errors.of('code')}
							<div id="setup-code-hint" class="grid gap-1 text-xs leading-5 text-muted-foreground">
								<p>{m.setup_code_why()}</p>
								{#if setup.container}
									<p>{m.setup_code_command()}</p>
									<div class="flex items-center gap-2">
										<code class="min-w-0 flex-1 overflow-x-auto rounded-md border border-border bg-muted/40 px-2 py-1 font-mono text-2xs whitespace-nowrap text-foreground select-all">{LOG_COMMAND}</code>
										<Button type="button" variant="outline" size="icon" aria-label={m.settings_copy()} onclick={() => void copyToClipboard(LOG_COMMAND)}>
											<Copy aria-hidden="true" />
										</Button>
									</div>
								{:else}
									<p>{m.setup_code_terminal()}</p>
								{/if}
							</div>
						{/if}
					</div>
				{/if}
				{#if exposed}
					<p class="flex items-start gap-2 rounded-lg border border-warning/30 bg-warning/5 px-3 py-2 text-xs leading-5">
						<TriangleAlert aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-warning" />
						<span>{m.auth_not_encrypted()}</span>
					</p>
				{/if}
				{#if errors.form}<p role="alert" class="text-sm text-destructive">{errors.form}</p>{/if}
				<Button type="submit" disabled={creating}>
					<UserRoundPlus aria-hidden="true" />
					{creating ? m.setup_creating() : m.setup_create()}
				</Button>
			</form>
		</section>
	{/if}
</main>

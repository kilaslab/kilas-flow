<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import LogIn from '@lucide/svelte/icons/log-in';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';

	import { message } from '#lib/api/http.js';
	import { login } from '#lib/api/generated/auth/auth.js';
	import { authMode, isExposedPage, readSetup, safeNext } from '#lib/dashboard/auth-mode.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { localizeServerMessage } from '#lib/workflow-editor/server-messages.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * Sign-in for auth-enabled deployments. Without this route the dashboard
	 * renders its shell and every call fails with 401; the only way in was
	 * curl. On success the user returns to where the 401 found them (`next`).
	 */
	const next = $derived(safeNext(page.url.searchParams.get('next')));
	const RESET_COMMAND = 'kilasflow -reset-password';

	// With auth off there is nothing to sign in to, and on a new server there is
	// nobody to sign in as: the first goes on to the app, the second to the page
	// that creates the owner. The form only renders once it is known to be
	// needed.
	let authRequired = $state(false);
	let exposed = $state(false);
	onMount(async () => {
		exposed = isExposedPage();
		if (!(await authMode.authEnabled())) {
			void goto(next, { replace: true });
		} else if ((await readSetup())?.state === 'new') {
			void goto(`/setup?next=${encodeURIComponent(next)}`, { replace: true });
		} else {
			authRequired = true;
		}
	});

	let email = $state('');
	let password = $state('');
	let signingIn = $state(false);
	let error = $state<string | null>(null);

	async function submit(event: Event) {
		event.preventDefault();
		if (!email.trim() || !password) {
			error = m.auth_credentials_required();
			document.getElementById(email.trim() ? 'login-password' : 'login-email')?.focus();
			return;
		}
		signingIn = true;
		error = null;
		try {
			const response = await login({ email: email.trim(), password });
			if (response.status !== 200) throw new Error(m.auth_error_unexpected_response());
			await goto(next);
		} catch (thrown) {
			// A sentence the table does not know comes without a capital, as the
			// server's logs write it.
			const text = localizeServerMessage(message(thrown));
			error = text.charAt(0).toUpperCase() + text.slice(1);
		} finally {
			signingIn = false;
		}
	}
</script>

<svelte:head>
	<title>{m.auth_page_title()}</title>
</svelte:head>

<main class="mx-auto grid min-h-dvh w-full max-w-sm place-items-center px-4 py-16">
	{#if authRequired}
		<section aria-label={m.auth_sign_in()} class="w-full rounded-xl border border-border bg-card p-6 shadow-sm">
			<div class="flex items-center gap-2">
				<span aria-hidden="true" class="grid size-6 place-items-center rounded bg-primary text-xs font-semibold text-primary-foreground">K</span>
				<h1 class="text-base font-semibold tracking-tight">{m.auth_sign_in_to()}</h1>
			</div>
			<p class="mt-1 text-xs leading-5 text-muted-foreground">
				{m.auth_sign_in_explanation()}
			</p>
			<form class="mt-5 grid gap-4" onsubmit={submit}>
				<div class="grid gap-2">
					<label for="login-email" class="text-sm font-medium">{m.auth_email()}</label>
					<Input id="login-email" type="email" autocomplete="username" bind:value={email} placeholder={m.auth_email_placeholder()} autofocus />
				</div>
				<div class="grid gap-2">
					<label for="login-password" class="text-sm font-medium">{m.auth_password()}</label>
					<Input id="login-password" type="password" autocomplete="current-password" bind:value={password} aria-invalid={error ? 'true' : undefined} aria-describedby={error ? 'login-error' : undefined} oninput={() => (error = null)} />
				</div>
				{#if exposed}
					<p class="flex items-start gap-2 rounded-lg border border-warning/30 bg-warning/5 px-3 py-2 text-xs leading-5">
						<TriangleAlert aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-warning" />
						<span>{m.auth_not_encrypted()}</span>
					</p>
				{/if}
				{#if error}
					<p id="login-error" role="alert" class="text-sm text-destructive">{error}</p>
				{/if}
				<Button type="submit" disabled={signingIn}>
					<LogIn aria-hidden="true" />
					{signingIn ? m.auth_signing_in() : m.auth_sign_in()}
				</Button>
			</form>
			<p class="mt-4 text-xs leading-5 text-muted-foreground">
				{m.auth_lost_password()} <code class="font-mono text-2xs wrap-anywhere">{RESET_COMMAND} {email.trim() || m.setup_email_placeholder()}</code>
			</p>
		</section>
	{/if}
</main>

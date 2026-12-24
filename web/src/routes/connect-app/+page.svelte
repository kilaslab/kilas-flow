<script lang="ts">
	import { onMount } from 'svelte';

	import { page } from '$app/state';

	import { answerAppRequest, getAppRequest } from '#lib/api/generated/auth/auth.js';
	import type { AnswerAppRequestInputBodyScopesItem, AppRequestResource } from '#lib/api/generated/models/index.js';
	import { errorStatus, fieldErrors, message } from '#lib/api/http.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { localizeServerMessage } from '#lib/workflow-editor/server-messages.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * Where somebody lets an app in to /mcp. /oauth/authorize sends them here,
	 * and the sign-in page back here if they had to sign in first.
	 *
	 * The name is the app's own word and could be anybody's; where its answer
	 * goes is not, so that is what stands out.
	 */
	const request = $derived(page.url.searchParams.get('request') ?? '');

	let asked = $state<AppRequestResource | null>(null);
	let gone = $state(false);
	/** Another tab signed in somebody else: what the page showed is not whom the answer would be from. */
	let changed = $state(false);
	let failure = $state<string | null>(null);
	let sending = $state<'allow' | 'cancel' | null>(null);
	let leaving = $state(false);
	let problem = $state<string | null>(null);
	let heading = $state<HTMLElement | null>(null);

	let mayWrite = $state(false);
	let mayRun = $state(false);
	// Never ticked for them, whatever the app asked for.
	let mayActivate = $state(false);

	onMount(() => void load());

	/** A sentence the table does not know comes without a capital. */
	function say(error: unknown): string {
		const text = localizeServerMessage(message(error));
		return text.charAt(0).toUpperCase() + text.slice(1);
	}

	async function load() {
		failure = null;
		changed = false;
		gone = !request;
		if (gone) return;
		try {
			const response = await getAppRequest({ request });
			if (response.status !== 200) throw new Error(m.common_request_failed());
			mayWrite = response.data.scopes?.includes('workflow:write') ?? false;
			mayRun = response.data.scopes?.includes('workflow:run') ?? false;
			mayActivate = false;
			asked = response.data;
		} catch (error) {
			if (errorStatus(error) === 404) gone = true;
			else failure = say(error);
		}
	}

	async function answer(allow: boolean) {
		if (sending || !asked) return;
		const viewer = asked.viewer;
		sending = allow ? 'allow' : 'cancel';
		problem = null;
		const scopes: AnswerAppRequestInputBodyScopesItem[] = ['workflow:read'];
		if (mayWrite) scopes.push('workflow:write');
		if (mayRun) scopes.push('workflow:run');
		if (mayWrite && mayActivate) scopes.push('workflow:activate');
		try {
			const response = await answerAppRequest(allow ? { request, viewer, allow, scopes } : { request, viewer, allow });
			if (response.status !== 200) throw new Error(m.common_request_failed());
			leaving = true;
			window.location.assign(response.data.redirectTo);
		} catch (error) {
			if (errorStatus(error) === 404) {
				asked = null;
				gone = true;
			} else if (fieldErrors(error).viewer) {
				asked = null;
				changed = true;
			} else problem = say(error);
		} finally {
			sending = null;
		}
		// The button that had focus is gone; the outcome is what comes next.
		if (leaving || gone || changed) requestAnimationFrame(() => heading?.focus());
	}
</script>

<svelte:head>
	<title>{m.auth_app_page_title()}</title>
	<meta name="robots" content="noindex, nofollow" />
</svelte:head>

{#snippet outcome(title: string, body: string)}
	<h1 bind:this={heading} tabindex="-1" class="focus-region text-lg font-semibold tracking-tight">{title}</h1>
	<p class="mt-1 text-sm leading-6 text-muted-foreground">{body}</p>
{/snippet}

{#snippet fact(name: string, value: string)}
	<div class="flex gap-3">
		<dt class="w-24 shrink-0 text-muted-foreground">{name}</dt>
		<dd class="min-w-0 wrap-anywhere">{value}</dd>
	</div>
{/snippet}

<main class="mx-auto grid min-h-dvh w-full max-w-md content-start px-4 py-8 sm:content-center">
	<div class="w-full rounded-xl border border-border bg-card p-6" aria-busy={!asked && !gone && !changed && !failure}>
		{#if leaving}
			{@render outcome(m.auth_app_leaving(), m.auth_app_leaving_body())}
		{:else if gone}
			{@render outcome(m.auth_app_gone(), m.auth_app_gone_body())}
		{:else if changed}
			{@render outcome(m.auth_app_changed(), m.auth_app_changed_body())}
			<Button class="mt-4" variant="outline" onclick={() => void load()}>{m.auth_app_reload()}</Button>
		{:else if failure}
			{@render outcome(m.auth_app_failed(), failure)}
			<Button class="mt-4" variant="outline" onclick={() => void load()}>{m.common_try_again()}</Button>
		{:else if !asked}
			<p role="status" class="text-sm text-muted-foreground">{m.auth_app_loading()}</p>
		{:else}
			<h1 class="text-lg font-semibold tracking-tight wrap-anywhere">{m.auth_app_title({ name: asked.name })}</h1>
			<p class="mt-1 text-sm leading-6 text-muted-foreground">{m.auth_app_name_unchecked()}</p>

			<div class="mt-4 rounded-lg border border-border bg-muted/40 px-3 py-2">
				<p class="text-xs text-muted-foreground">{m.auth_app_answer_goes_to()}</p>
				<p class="text-base font-semibold wrap-anywhere">
					{asked.onThisComputer ? m.auth_app_on_this_computer({ host: asked.host }) : asked.host}
				</p>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">
					{asked.onThisComputer ? m.auth_app_check_computer() : m.auth_app_check_host()}
				</p>
			</div>

			<dl class="mt-4 grid gap-1 text-sm">
				{@render fact(m.auth_app_workspace(), asked.workspace)}
				{@render fact(m.auth_app_account(), asked.email)}
			</dl>

			<fieldset class="mt-5 grid gap-3" disabled={sending !== null}>
				<legend class="mb-3 text-sm font-medium">{m.auth_app_may()}</legend>
				<label class="flex items-center gap-3 text-sm">
					<Checkbox checked disabled />
					{m.auth_app_may_read()}
				</label>
				<label class="flex items-center gap-3 text-sm">
					<Checkbox bind:checked={mayWrite} />
					{m.auth_app_may_write()}
				</label>
				<label class="flex items-center gap-3 text-sm">
					<Checkbox bind:checked={mayRun} />
					{m.auth_app_may_run()}
				</label>
				<div>
					<label class="flex items-center gap-3 text-sm {mayWrite ? '' : 'text-muted-foreground'}">
						<Checkbox bind:checked={() => mayWrite && mayActivate, (value) => (mayActivate = value)} disabled={!mayWrite} aria-describedby="may-activate-hint" />
						{m.auth_app_may_activate()}
					</label>
					<p id="may-activate-hint" class="pl-7 text-xs leading-5 text-muted-foreground">{m.auth_app_may_activate_hint()}</p>
				</div>
			</fieldset>

			<p class="mt-4 text-xs leading-5 text-muted-foreground">{m.auth_app_data_note()}</p>

			{#if problem}
				<p role="alert" class="mt-4 text-sm leading-6 text-destructive">{problem}</p>
			{/if}

			<div class="mt-5 grid grid-cols-2 gap-2">
				<Button size="lg" variant="outline" onclick={() => void answer(false)} disabled={sending !== null}>{m.auth_app_cancel()}</Button>
				<Button size="lg" onclick={() => void answer(true)} disabled={sending !== null}>
					{sending === 'allow' ? m.auth_app_allowing() : m.auth_app_allow()}
				</Button>
			</div>
		{/if}
	</div>
</main>

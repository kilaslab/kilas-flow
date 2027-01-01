<script lang="ts">
	import Check from '@lucide/svelte/icons/check';
	import X from '@lucide/svelte/icons/x';

	import { page } from '$app/state';

	import { Button } from '#lib/components/ui/button/index.js';
	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * Where a person answers a run that waits for a decision. They came from a
	 * link in a message and have usually never seen the editor, so the page
	 * says what is asked and until when, and the ids only support needs sit
	 * folded away at the end.
	 */
	type WaitInfo = {
		executionId: string;
		workflowId: string;
		nodeId: string;
		mode: string;
		/** Set where a call ends the wait, and not a decision. */
		resumeMethod?: string;
		expiresAt: string;
	};

	/** The server's refusals this page has its own words for, and the two of its own. */
	type Refusal = 'answered' | 'cancelled' | 'expired' | 'embed_denied' | 'not_found' | 'unreachable' | 'failed';

	const token = $derived(page.params.token ?? '');

	let loading = $state(true);
	let info = $state<WaitInfo | null>(null);
	let refusal = $state<Refusal | null>(null);
	let decidedBy = $state('');
	let note = $state('');
	let sending = $state<'approve' | 'reject' | null>(null);
	let decided = $state<'approve' | 'reject' | null>(null);
	let problem = $state<string | null>(null);
	let heading = $state<HTMLElement | null>(null);

	$effect(() => {
		if (token) void load(token);
	});

	function refusalOf(body: unknown): Refusal {
		const code = typeof body === 'object' && body !== null && 'code' in body ? body.code : null;
		switch (code) {
			case 'wait.answered':
				return 'answered';
			case 'wait.cancelled':
				return 'cancelled';
			case 'wait.expired':
				return 'expired';
			case 'wait.embed_denied':
				return 'embed_denied';
			case 'wait.not_found':
			case 'wait.form_page':
				return 'not_found';
			default:
				return 'failed';
		}
	}

	async function load(activeToken: string) {
		loading = true;
		info = null;
		refusal = null;
		problem = null;
		decided = null;
		try {
			// Without /info, a GET is the call that some waits go on with.
			const response = await fetch(`/resume/${encodeURIComponent(activeToken)}/info`, { headers: { Accept: 'application/json' } });
			const body: unknown = await response.json().catch(() => null);
			if (response.ok && typeof body === 'object' && body !== null && 'executionId' in body) info = body as WaitInfo;
			else refusal = refusalOf(body);
		} catch {
			refusal = 'unreachable';
		} finally {
			loading = false;
		}
	}

	async function decide(choice: 'approve' | 'reject') {
		if (!info || sending) return;
		sending = choice;
		problem = null;
		try {
			const response = await fetch(`/resume/${encodeURIComponent(token)}`, {
				method: 'POST',
				headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
				body: JSON.stringify({ approved: choice === 'approve', decidedBy, note })
			});
			if (response.ok) {
				decided = choice;
				focusHeading();
				return;
			}
			const why = refusalOf(await response.json().catch(() => null));
			if (why === 'failed') {
				problem = m.auth_decision_failed();
				return;
			}
			// Someone else was faster, or the time ran out while this page was
			// open: there is nothing left to press.
			info = null;
			refusal = why;
			focusHeading();
		} catch {
			problem = m.auth_server_unreachable();
		} finally {
			sending = null;
		}
	}

	/** The button that had focus is gone; the outcome is what comes next. */
	function focusHeading() {
		requestAnimationFrame(() => heading?.focus());
	}

	const REFUSALS: Record<Refusal, { title: () => string; body: () => string; retry: boolean }> = {
		answered: { title: m.auth_refusal_answered, body: m.auth_refusal_answered_body, retry: false },
		cancelled: { title: m.auth_refusal_cancelled, body: m.auth_refusal_cancelled_body, retry: false },
		expired: { title: m.auth_refusal_expired, body: m.auth_refusal_expired_body, retry: false },
		embed_denied: { title: m.auth_refusal_embed_denied, body: m.auth_refusal_embed_denied_body, retry: false },
		not_found: { title: m.auth_refusal_not_found, body: m.auth_refusal_not_found_body, retry: false },
		unreachable: { title: m.auth_refusal_failed, body: m.auth_server_unreachable, retry: true },
		failed: { title: m.auth_refusal_failed, body: m.auth_refusal_failed_body, retry: true }
	};

	const deadline = $derived(
		info ? new Date(info.expiresAt).toLocaleString(currentLocale(), { weekday: 'long', day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit' }) : ''
	);
	const isApproval = $derived(info !== null && (info.mode === 'approval' || info.mode === ''));
	const waitsForCall = $derived(info !== null && (Boolean(info.resumeMethod) || info.mode === 'webhook' || info.mode === 'callback'));
	const field = 'rounded-md border border-input bg-background px-2 text-sm pointer-coarse:text-base text-foreground placeholder:text-muted-foreground';
</script>

<svelte:head>
	<title>{m.auth_approval_page_title()}</title>
	<meta name="robots" content="noindex, nofollow" />
</svelte:head>

{#snippet outcome(title: string, body: string)}
	<h1 bind:this={heading} tabindex="-1" class="focus-region text-lg font-semibold tracking-tight">{title}</h1>
	<p class="mt-1 text-sm leading-6 text-muted-foreground">{body}</p>
{/snippet}

<main class="mx-auto grid min-h-dvh w-full max-w-md content-start px-4 py-8 sm:content-center">
	<div class="w-full rounded-xl border border-border bg-card p-6" aria-busy={loading}>
		{#if loading}
			<p role="status" class="text-sm text-muted-foreground">{m.auth_approval_loading()}</p>
		{:else if decided}
			<span aria-hidden="true" class="mb-3 grid size-8 place-items-center rounded-lg {decided === 'approve' ? 'bg-success/15 text-success' : 'bg-muted text-muted-foreground'}">
				{#if decided === 'approve'}<Check class="size-4" />{:else}<X class="size-4" />{/if}
			</span>
			{@render outcome(decided === 'approve' ? m.auth_decided_approved() : m.auth_decided_rejected(), m.auth_decided_body())}
		{:else if refusal}
			{@const words = REFUSALS[refusal]}
			{@render outcome(words.title(), words.body())}
			{#if words.retry}
				<Button class="mt-4" variant="outline" onclick={() => void load(token)}>{m.common_try_again()}</Button>
			{/if}
		{:else if info && !isApproval}
			<!-- A wait for a time or a call has no decision to record: Approve and
			     Reject here would post a decision the resume URL cannot read. -->
			{@render outcome(m.auth_not_an_approval(), waitsForCall ? m.auth_waiting_for_call_body() : m.auth_waiting_elsewhere_body())}
		{:else if info}
			{@render outcome(m.auth_approval_requested(), m.auth_approval_body())}
			<p class="mt-1 text-sm leading-6 text-muted-foreground">{m.auth_approval_deadline({ date: deadline })}</p>

			<div class="mt-5 grid gap-4">
				<label class="grid gap-2 text-sm font-medium">
					{m.auth_your_name()}
					<input class="h-7 pointer-coarse:h-8 font-normal {field}" bind:value={decidedBy} autocomplete="name" />
				</label>
				<label class="grid gap-2 text-sm font-medium">
					{m.auth_your_note()}
					<textarea class="min-h-20 py-2 font-normal {field}" bind:value={note} placeholder={m.auth_note_placeholder()}></textarea>
				</label>
			</div>

			{#if problem}
				<p role="alert" class="mt-4 text-sm leading-6 text-destructive">{problem}</p>
			{/if}

			<div class="mt-5 grid grid-cols-2 gap-2">
				<Button size="lg" onclick={() => void decide('approve')} disabled={sending !== null}>
					{sending === 'approve' ? m.auth_recording() : m.auth_approve()}
				</Button>
				<Button size="lg" variant="outline" onclick={() => void decide('reject')} disabled={sending !== null}>
					{sending === 'reject' ? m.auth_recording() : m.auth_reject()}
				</Button>
			</div>

			<details class="mt-5 text-xs text-muted-foreground">
				<summary class="cursor-pointer">{m.auth_approval_details()}</summary>
				<p class="mt-2 font-mono leading-5 break-all">{info.executionId}<br />{info.nodeId}</p>
			</details>
		{/if}
	</div>
</main>

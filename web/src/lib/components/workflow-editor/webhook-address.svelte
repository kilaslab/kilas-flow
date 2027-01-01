<script lang="ts">
	import Check from '@lucide/svelte/icons/check';
	import Copy from '@lucide/svelte/icons/copy';

	import { Button } from '#lib/components/ui/button/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import type { WebhookAddress } from '#lib/workflow-editor/webhook-address.js';

	/**
	 * A webhook node's public address, or the reason there is not one yet.
	 *
	 * It renders a decision made elsewhere and fetches nothing, so the panel's
	 * two hosts and the tests all see the same text for the same answer. The
	 * one thing it never does is print a path-shaped URL: see `WebhookAddress`.
	 */
	let {
		address,
		endpoint = false,
		title,
		tryable = false,
		onRetry
	}: {
		address: WebhookAddress;
		/** An API endpoint's address is the API's own URL, not a webhook's, so it is named that way. */
		endpoint?: boolean;
		/** What this address is called, where it is neither. */
		title?: string;
		/** Whether the trigger can wait for one request before the workflow is active. */
		tryable?: boolean;
		/** Offered when the lookup failed, which is the one state the user can act on from here. */
		onRetry?: () => void;
	} = $props();

	const note = $derived((address.kind === 'ready' || address.kind === 'loading') && address.live ? m.properties_webhook_live() : tryable ? m.properties_webhook_try() : m.properties_webhook_inactive());

	let copied = $state(false);
	let copyFailed = $state(false);
	let resetTimer: ReturnType<typeof setTimeout> | undefined;

	// The confirmation would otherwise fire against a panel that has been torn
	// down, which Svelte reports as a state update outside an effect.
	$effect(() => () => clearTimeout(resetTimer));

	async function copy(url: string) {
		clearTimeout(resetTimer);
		// The toast confirms or names the failure; the URL beside the button
		// stays selectable for a page with no clipboard API.
		copyFailed = !(await copyToClipboard(url));
		copied = true;
		resetTimer = setTimeout(() => {
			copied = false;
			copyFailed = false;
		}, 2500);
	}
</script>

<div class="grid gap-2 rounded-lg border border-border bg-background/40 p-2" data-testid="webhook-address">
	<p class="text-2xs font-medium uppercase tracking-wider text-muted-foreground">{title ?? (endpoint ? m.properties_endpoint_url() : m.properties_webhook_url())}</p>
	{#if address.kind === 'ready'}
		<div class="flex items-start gap-2">
			<!-- Wrapped rather than truncated: the tail of the URL is the minted
			     route, which is the one part a sender cannot guess. -->
			<code class="min-w-0 flex-1 break-all rounded border border-border bg-muted/40 px-1 py-1 font-mono text-2xs leading-4 select-all" data-testid="webhook-url">{address.url}</code>
			<Button type="button" variant="outline" class="min-w-22 shrink-0 px-2 text-2xs" onclick={() => void copy(address.url)}>
				{#if copied && !copyFailed}
					<Check aria-hidden="true" class="size-3.5" />{m.workflows_copied()}
				{:else}
					<Copy aria-hidden="true" class="size-3.5" />{m.workflows_copy_url()}
				{/if}
			</Button>
		</div>
		<!-- Top-aligned, because the note wraps in the narrow panel and a
		     centred dot would float between its two lines. -->
		<p class="flex items-start gap-2 text-2xs leading-4 text-muted-foreground">
			<span aria-hidden="true" class="mt-1 size-1.5 shrink-0 rounded-full {address.live ? 'bg-success' : 'bg-muted-foreground/40'}"></span>
			{note}
		</p>
	{:else if address.kind === 'loading'}
		<!-- The ready answer's two rows in skeleton blocks: the URL beside its
		     28 px copy button, then the live line. Each block is as tall as the
		     text it stands for, which wraps in the narrow panel: it holds that
		     much text, set the same way and invisible. So the fields under this
		     card stay put when the address arrives. The sentence stays for
		     screen readers. -->
		<p role="status" class="sr-only">{m.properties_webhook_loading()}</p>
		<div aria-hidden="true" class="flex items-start gap-2" data-testid="webhook-address-skeleton">
			<span class="kf-skeleton block min-w-0 flex-1 rounded border border-transparent px-1 py-1 font-mono text-2xs leading-4 break-all"><span class="invisible">{'0'.repeat(address.urlLength)}</span></span>
			<span class="kf-skeleton block h-7 w-22 shrink-0 rounded-md"></span>
		</div>
		<span aria-hidden="true" class="kf-skeleton flex items-start gap-2 rounded-sm text-2xs leading-4"><span class="size-1.5 shrink-0"></span><span class="invisible">{note}</span></span>
	{:else if address.kind === 'unavailable'}
		<p class="text-2xs leading-4 text-muted-foreground">{m.properties_webhook_unavailable()}</p>
		{#if onRetry}
			<Button type="button" variant="outline" class="justify-self-start px-2 text-2xs" onclick={onRetry}>{m.common_try_again()}</Button>
		{/if}
	{:else if address.kind === 'unbound'}
		<p class="text-2xs leading-4 text-muted-foreground">{m.properties_webhook_unbound()}</p>
	{:else if address.kind === 'private'}
		<p class="text-2xs leading-4 text-muted-foreground">{m.properties_webhook_private_chat()}</p>
	{:else if address.kind === 'needs-save'}
		<p class="text-2xs leading-4 text-muted-foreground">{m.properties_webhook_needs_save()}</p>
	{:else}
		<p class="text-2xs leading-4 text-muted-foreground">{m.properties_webhook_set_path()}</p>
	{/if}
</div>

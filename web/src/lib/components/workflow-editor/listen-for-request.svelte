<script lang="ts">
	import Check from '@lucide/svelte/icons/check';
	import Copy from '@lucide/svelte/icons/copy';
	import Radio from '@lucide/svelte/icons/radio';

	import { message } from '#lib/api/http.js';
	import type { WebhookListenResource } from '#lib/api/generated/models/index.js';
	import { getWebhookListen, listenForWebhookRequest, stopWebhookListen } from '#lib/api/generated/workflows/workflows.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { absoluteWebhookURL } from '#lib/workflow-editor/webhook-address.js';
	import { timeLeft } from '#lib/workflow-editor/webhook-listen.js';

	/**
	 * Waits for one real request at a webhook's address, so the workflow is built
	 * on what the sender sends. The server keeps the request and runs nothing;
	 * this asks for it every other second and hands it over.
	 */
	let {
		workflowId,
		nodeId,
		onPrepare,
		onRequest
	}: {
		workflowId: string;
		nodeId: string;
		/** Saves what is on the canvas: the server listens with the saved trigger. False when it could not. */
		onPrepare: () => Promise<boolean>;
		onRequest: (request: unknown, files: number) => void;
	} = $props();

	const POLL = 1500;
	const WAIT_SECONDS = 300;

	let listen = $state.raw<WebhookListenResource | null>(null);
	let starting = $state(false);
	let nobody = $state(false);
	let failure = $state<string | null>(null);
	// The end is counted on this clock, which may differ from the server's.
	let ends = $state(0);
	let now = $state(0);
	let copied = $state(false);
	let gone = false;

	const waiting = $derived(listen?.state === 'waiting');
	const url = $derived(listen ? absoluteWebhookURL(listen.url, location.origin) : '');

	async function start() {
		starting = true;
		nobody = false;
		failure = null;
		try {
			if (!(await onPrepare())) {
				failure = m.editor_listen_unsaved();
				return;
			}
			const response = await listenForWebhookRequest(workflowId, nodeId, { restart: true, seconds: WAIT_SECONDS });
			if (gone) return void stopWebhookListen(workflowId, nodeId).catch(() => {});
			if (response.status !== 200) return;
			now = Date.now();
			ends = now + WAIT_SECONDS * 1000;
			listen = response.data;
		} catch (cause) {
			failure = message(cause);
		} finally {
			starting = false;
		}
	}

	async function stop() {
		listen = null;
		await stopWebhookListen(workflowId, nodeId).catch(() => {});
	}

	// One ask at a time, and none once the request is here or nobody waits.
	$effect(() => {
		if (!waiting) return;
		let over = false;
		let timer: ReturnType<typeof setTimeout>;
		const ask = async () => {
			now = Date.now();
			try {
				const response = await getWebhookListen(workflowId, nodeId);
				if (over) return;
				if (response.status === 200 && response.data.state === 'received') {
					listen = null;
					onRequest(response.data.request, response.data.files ?? 0);
					return;
				}
				if (response.status === 200 && response.data.state === 'none') {
					listen = null;
					nobody = true;
					return;
				}
			} catch {
				// The next ask may get through; the server goes on waiting meanwhile.
			}
			if (!over) timer = setTimeout(() => void ask(), POLL);
		};
		timer = setTimeout(() => void ask(), POLL);
		const clock = setInterval(() => (now = Date.now()), 1000);
		return () => {
			over = true;
			clearTimeout(timer);
			clearInterval(clock);
		};
	});

	// A closed dialog waits for nothing, so the address stops answering.
	$effect(() => () => {
		gone = true;
		if (listen) void stopWebhookListen(workflowId, nodeId).catch(() => {});
	});

	async function copy() {
		copied = await copyToClipboard(url);
		setTimeout(() => (copied = false), 2500);
	}
</script>

<div class="grid min-w-0 gap-2 rounded-lg border border-border bg-background/40 p-3" data-testid="listen-for-request">
	{#if waiting && listen}
		<p class="flex items-center gap-2 text-sm font-medium" role="status">
			<Radio aria-hidden="true" class="size-4 shrink-0 text-(--kf-accent-text) motion-safe:animate-pulse" />
			{m.editor_listen_waiting({ methods: listen.methods.join(', ') })}
		</p>
		<div class="flex min-w-0 items-start gap-2">
			<code class="min-w-0 flex-1 break-all rounded border border-border bg-muted/40 px-2 py-1 font-mono text-xs select-all" data-testid="listen-url">{url}</code>
			<Button type="button" variant="outline" class="shrink-0" onclick={() => void copy()}>
				{#if copied}<Check aria-hidden="true" class="size-3.5" />{m.workflows_copied()}{:else}<Copy aria-hidden="true" class="size-3.5" />{m.workflows_copy_url()}{/if}
			</Button>
		</div>
		<div class="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
			<span>{m.editor_listen_nothing_runs()} <span class="tabular-nums" aria-hidden="true">{timeLeft(ends, now)}</span></span>
			<Button type="button" variant="ghost" onclick={() => void stop()}>{m.editor_listen_stop()}</Button>
		</div>
	{:else}
		<div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
			<p class="min-w-0 flex-1 basis-56 text-xs text-muted-foreground" role={nobody ? 'status' : undefined}>{nobody ? m.editor_listen_nobody() : m.editor_listen_offer()}</p>
			<Button type="button" variant="outline" disabled={starting} onclick={() => void start()} data-testid="listen-start"><Radio aria-hidden="true" class="size-3.5" />{m.editor_listen_start()}</Button>
		</div>
		{#if failure}<p role="alert" class="text-xs text-destructive">{failure}</p>{/if}
	{/if}
</div>

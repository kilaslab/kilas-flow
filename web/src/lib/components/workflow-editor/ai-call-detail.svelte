<script lang="ts">
	import { SvelteSet } from 'svelte/reactivity';

	import type { AICallMessage } from '#lib/api/generated/models/index.js';
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';
	import { payloadText, totalTokens, type AiCall } from '#lib/workflow-editor/ai-log.svelte.js';
	import { formatBytes, formatDuration, formatTimestamp } from '#lib/workflow-editor/execution.js';

	/**
	 * What one call took in and gave back.
	 *
	 * A model call shows the messages it added to the conversation and its
	 * response; a tool call shows its input and its output or error. Long text
	 * opens short, and anything the server cut to fit the log says so beside
	 * the text it cut, with both sizes.
	 */
	let { call, level = 3 }: { call: AiCall; /** Of its heading, which is one below what the detail stands under. */ level?: 2 | 3 } = $props();

	/** Text longer than this opens clamped, behind "Show all". */
	const LONG_TEXT_CHARS = 600;

	const expanded = new SvelteSet<string>();
	$effect(() => {
		// Another call's long text starts short again.
		void call.id;
		expanded.clear();
	});

	const tokens = $derived(totalTokens(call));
	const droppedBytes = $derived(call.truncated?.entry);

	const roleLabels: Record<string, () => string> = {
		system: m.executions_ai_role_system,
		user: m.executions_ai_role_user,
		assistant: m.executions_ai_role_assistant,
		tool: m.executions_ai_role_tool
	};

	function bytes(text: string): number {
		return new TextEncoder().encode(text).length;
	}
</script>

{#snippet block(key: string, value: string, original: number | undefined, tone: 'plain' | 'danger')}
	{@const long = value.length > LONG_TEXT_CHARS}
	{@const open = expanded.has(key)}
	<pre
		data-testid="ai-call-text"
		class="overflow-auto rounded-(--kf-radius-sm) p-2 font-mono text-(length:--kf-text-2xs) leading-5 break-words whitespace-pre-wrap {tone === 'danger' ? 'bg-destructive/5 text-destructive' : 'bg-muted'} {long && !open ? 'max-h-[7.25rem] overflow-hidden' : 'max-h-96'}">{value}</pre>
	{#if long}
		<button type="button" class="mt-1 rounded-(--kf-radius-xs) text-xs text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring" aria-expanded={open} onclick={() => (open ? expanded.delete(key) : expanded.add(key))}>
			{open ? m.executions_ai_show_less() : m.executions_ai_show_all()}
		</button>
	{/if}
	{#if original}
		<p data-testid="ai-call-truncated" class="mt-1 text-xs leading-5 text-muted-foreground">
			{m.executions_ai_truncated({ shown: formatBytes(bytes(value)), total: formatBytes(original) })}
		</p>
	{/if}
{/snippet}

{#snippet turn(key: string, message: AICallMessage)}
	<div>
		<p class="text-xs text-muted-foreground">
			{(roleLabels[message.role] ?? (() => message.role))()}{message.name ? ` · ${message.name}` : ''}
		</p>
		<div class="mt-1 space-y-2">
			{#if message.content}
				{@render block(`${key}:content`, message.content, message.truncated?.content, 'plain')}
			{:else if !message.toolCalls?.length && !message.reasoning}
				<p class="text-xs text-muted-foreground">{m.executions_ai_no_content()}</p>
			{/if}
			{#if message.toolCalls?.length}
				<div>
					<p class="text-xs text-muted-foreground">{m.executions_ai_tool_requests()}</p>
					<ul class="mt-1 space-y-1">
						{#each message.toolCalls as request, index (request.id || index)}
							<li>
								<p class="text-xs font-medium">{request.name}</p>
								{#if request.arguments !== undefined && request.arguments !== null}
									<div class="mt-1">{@render block(`${key}:tool:${index}`, payloadText(request.arguments), undefined, 'plain')}</div>
								{/if}
							</li>
						{/each}
					</ul>
					{#if message.truncated?.toolCalls}
						<p data-testid="ai-call-truncated" class="mt-1 text-xs leading-5 text-muted-foreground">
							{m.executions_ai_truncated({ shown: formatBytes(message.toolCalls.reduce((sum, request) => sum + bytes(payloadText(request.arguments)), 0)), total: formatBytes(message.truncated.toolCalls) })}
						</p>
					{/if}
				</div>
			{/if}
			{#if message.reasoning}
				<div>
					<p class="text-xs text-muted-foreground">{m.executions_ai_reasoning()}</p>
					<div class="mt-1">{@render block(`${key}:reasoning`, message.reasoning, message.truncated?.reasoning, 'plain')}</div>
				</div>
			{/if}
			{#if message.images}
				<p class="text-xs leading-5 text-muted-foreground">{m.executions_ai_images({ count: message.images })}</p>
			{/if}
		</div>
	</div>
{/snippet}

<div class="space-y-3" data-testid="ai-call-detail">
	<div>
		<svelte:element this={`h${level}`} class="truncate text-sm font-medium" title={call.name}>{call.name}</svelte:element>
		<dl class="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-xs">
			<div class="flex gap-1">
				<dt class="text-muted-foreground">{m.executions_duration()}</dt>
				<dd class="tabular-nums">{call.durationMs === undefined ? m.executions_ai_status_running() : formatDuration(call.durationMs)}</dd>
			</div>
			{#if tokens !== null}
				<div class="flex gap-1">
					<dt class="text-muted-foreground">{m.executions_ai_tokens_label()}</dt>
					<dd class="tabular-nums">
						{m.executions_ai_tokens_split({ total: tokens.toLocaleString(dateLocale()), prompt: (call.usage?.promptTokens ?? 0).toLocaleString(dateLocale()), completion: (call.usage?.completionTokens ?? 0).toLocaleString(dateLocale()) })}
					</dd>
				</div>
			{/if}
			{#if call.finishReason}
				<div class="flex gap-1">
					<dt class="text-muted-foreground">{m.executions_ai_finish_reason()}</dt>
					<dd class="font-mono text-(length:--kf-text-2xs) leading-4">{call.finishReason}</dd>
				</div>
			{/if}
			{#if call.source}
				<div class="flex gap-1">
					<dt class="text-muted-foreground">{m.executions_ai_provided_by()}</dt>
					<dd>{call.source}</dd>
				</div>
			{/if}
			<div class="flex gap-1">
				<dt class="text-muted-foreground">{m.executions_started()}</dt>
				<dd>{formatTimestamp(call.startedAt)} · {m.executions_ai_item({ n: call.item + 1 })}</dd>
			</div>
		</dl>
	</div>

	{#if droppedBytes}
		<p data-testid="ai-call-truncated" class="rounded-(--kf-radius-sm) border border-border bg-muted/40 p-2 text-xs leading-5 text-muted-foreground">
			{m.executions_ai_payload_dropped({ size: formatBytes(droppedBytes) })}
		</p>
	{/if}

	{#if call.kind !== 'tool'}
		{#if call.messages?.length || call.previousMessages || call.omittedMessages}
			<section class="space-y-2">
				<svelte:element this={`h${level + 1}`} class="text-xs font-medium">{m.executions_ai_messages()}</svelte:element>
				{#if call.previousMessages}
					<p class="text-xs leading-5 text-muted-foreground">{m.executions_ai_previous_messages({ count: call.previousMessages })}</p>
				{/if}
				{#if call.omittedMessages}
					<p data-testid="ai-call-truncated" class="text-xs leading-5 text-muted-foreground">{m.executions_ai_omitted_messages({ count: call.omittedMessages })}</p>
				{/if}
				{#each call.messages ?? [] as message, index (index)}
					{@render turn(`in:${index}`, message)}
				{/each}
			</section>
		{/if}
		{#if call.response}
			<section class="space-y-2">
				<svelte:element this={`h${level + 1}`} class="text-xs font-medium">{m.executions_ai_response()}</svelte:element>
				{@render turn('out', call.response)}
			</section>
		{/if}
	{:else}
		{#if call.input !== undefined && call.input !== null}
			<section>
				<svelte:element this={`h${level + 1}`} class="text-xs font-medium">{m.executions_input()}</svelte:element>
				<div class="mt-1">{@render block('input', payloadText(call.input), call.truncated?.input, 'plain')}</div>
			</section>
		{/if}
		{#if call.output}
			<section>
				<svelte:element this={`h${level + 1}`} class="text-xs font-medium">{m.executions_output()}</svelte:element>
				<div class="mt-1">{@render block('result', call.output, call.truncated?.output, 'plain')}</div>
			</section>
		{/if}
	{/if}

	{#if call.error}
		<section>
			<svelte:element this={`h${level + 1}`} class="text-xs font-medium text-destructive">{m.executions_error()}</svelte:element>
			<div class="mt-1">{@render block('error', call.error, call.truncated?.error, 'danger')}</div>
		</section>
	{:else if call.status === 'waiting'}
		<p class="text-xs text-muted-foreground" aria-live="polite">{m.executions_ai_waiting()}</p>
	{:else if call.status === 'running'}
		<p class="text-xs text-muted-foreground" aria-live="polite">{m.executions_ai_still_running()}</p>
	{/if}
</div>

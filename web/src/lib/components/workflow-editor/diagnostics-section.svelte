<script lang="ts" module>
	export type { DiagnosticRow } from '#lib/workflow-editor/diagnostic-groups.js';
</script>

<script lang="ts">
	import * as m from '#lib/paraglide/messages.js';
	import { credentialAttachment, type CredentialAttachHost } from '#lib/workflow-editor/credential-attach.js';
	import { importReason } from '#lib/workflow-editor/import-reasons.svelte.js';
	import { groupDiagnostics, type DiagnosticGroup, type DiagnosticNode, type DiagnosticRow } from '#lib/workflow-editor/diagnostic-groups.js';

	import AttachCredential from './attach-credential.svelte';

	/**
	 * The diagnostics of an import or export, by severity, each cause read
	 * once with the nodes it hit.
	 *
	 * A list rather than a table: the reason is the one part that explains
	 * anything, and in a 30rem drawer a five-column table pushed it off to
	 * the right. Each entry leads with the reason and puts the nodes, the
	 * source type and the field under it, wrapping rather than scrolling.
	 */
	let {
		issues,
		emptyNote,
		onSelectNode = null,
		canSelectNode = () => true,
		credentialHost = null
	}: {
		issues: DiagnosticRow[];
		emptyNote: string;
		/**
		 * The editor that owns the draft the report describes. Given, an entry
		 * saying a node arrived without its credential offers to attach one,
		 * and reads as resolved once the nodes carry one.
		 */
		credentialHost?: CredentialAttachHost | null;
		/** When given, a named node is a button that shows it on the canvas. */
		onSelectNode?: ((nodeID: string) => void) | null;
		/** Whether a node is still there to show: one deleted since stays plain text. */
		canSelectNode?: (nodeID: string) => boolean;
	} = $props();

	/** How many node names an entry shows before "+N more". */
	const SHOWN_NODES = 6;

	// Blocking first: it decides whether the workflow runs, the other two
	// decide how closely. The label and its two sentences are message
	// references rather than strings so that a locale switch reaches them;
	// the vocabulary still matches the migration guide's.
	const order = ['blocking', 'lossy', 'dropped'] as const;
	const meta: Record<(typeof order)[number], { heading: () => string; meaning: () => string; action: () => string; rule: string }> = {
		blocking: {
			heading: m.workflows_severity_blocking,
			meaning: m.workflows_severity_blocking_meaning,
			action: m.workflows_severity_blocking_action,
			rule: 'border-l-destructive'
		},
		lossy: {
			heading: m.workflows_severity_lossy,
			meaning: m.workflows_severity_lossy_meaning,
			action: m.workflows_severity_lossy_action,
			rule: 'border-l-warning'
		},
		dropped: {
			heading: m.workflows_severity_dropped,
			meaning: m.workflows_severity_dropped_meaning,
			action: m.workflows_severity_dropped_action,
			rule: 'border-l-border'
		}
	};

	const sections = $derived(
		order
			.map((severity) => {
				const rows = issues.filter((issue) => issue.severity === severity);
				return { severity, count: rows.length, groups: groupDiagnostics(rows) };
			})
			.filter((section) => section.count > 0)
	);

	function nodeName(node: DiagnosticNode): string {
		return node.name || node.id || m.workflows_noun_capitalised();
	}

	function typeLabel(group: DiagnosticGroup): string {
		return [group.type, group.versions.map((version) => `v${String(version)}`).join(', ')].filter(Boolean).join(' ');
	}
</script>

{#if issues.length === 0}
	<p class="rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs leading-5 text-muted-foreground">{emptyNote}</p>
{:else}
	<div class="grid min-w-0 gap-4" data-diagnostics>
		{#each sections as section (section.severity)}
			{@const info = meta[section.severity]}
			<section aria-label={m.workflows_diagnostics_label({ heading: info.heading() })} class="min-w-0">
				<div class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
					<h3 class="text-xs font-semibold">
						{info.heading()}
						<span class="font-normal text-muted-foreground">· {section.count}</span>
					</h3>
					<p class="w-full text-xs leading-5 text-muted-foreground">
						{info.meaning()}
						{info.action()}
					</p>
				</div>
				<ul class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border" aria-label={m.workflows_diagnostics_caption({ heading: info.heading() })}>
					{#each section.groups as group, index (index)}
						{@const type = typeLabel(group)}
						{@const attachment = credentialAttachment(group, credentialHost)}
						<li
							class="grid min-w-0 gap-1 border-l-2 px-3 py-2 {attachment?.resolved ? 'border-l-success' : info.rule}"
							data-diagnostic
							data-severity={section.severity}
							data-resolved={attachment?.resolved ? 'true' : undefined}
						>
							<p class="text-xs leading-5 wrap-anywhere {attachment?.resolved ? 'text-muted-foreground' : 'text-foreground'}" data-diagnostic-reason>
								{#if attachment?.resolved}<span class="mr-1 rounded-sm bg-success/10 px-1 font-medium text-success" data-diagnostic-resolved>{m.workflows_diagnostic_resolved()}</span>{/if}{importReason(group.reason)}
							</p>
							{#if group.replacement}
								<!-- The importer's advice for a placeholder, kept apart from the
								     reason so the reason stays the diagnosis. -->
								<p class="text-xs leading-5 wrap-anywhere text-muted-foreground" data-diagnostic-replacement>
									<span class="font-medium text-foreground">{m.workflows_diagnostic_replacement()}</span>
									{importReason(group.replacement)}
								</p>
							{/if}
							{#if attachment && credentialHost}
								<AttachCredential {attachment} host={credentialHost} nodesLabel={group.nodes.map(nodeName).join(', ')} />
							{/if}
							<dl class="flex min-w-0 flex-wrap gap-x-3 gap-y-1 text-2xs leading-4 text-muted-foreground">
								<div class="flex min-w-0 gap-1">
									<dt class="shrink-0">{m.workflows_column_node()}</dt>
									<dd class="min-w-0 wrap-anywhere" data-diagnostic-nodes>
										{#if group.nodes.length === 0}
											<span class="font-medium text-foreground">{m.workflows_noun_capitalised()}</span>
										{:else}
											{#if group.nodes.length > 1}<span>{m.workflows_diagnostic_node_count({ count: group.nodes.length })}</span>{' '}{/if}
											{#each group.nodes.slice(0, SHOWN_NODES) as node, position (node.id === undefined ? `name:${String(position)}` : `id:${node.id}`)}
												{#if position > 0}<span aria-hidden="true">, </span>{/if}
												{#if onSelectNode && node.id && canSelectNode(node.id)}
													<button
														type="button"
														class="font-medium text-foreground underline decoration-border underline-offset-2 hover:decoration-current focus-visible:outline-2 focus-visible:outline-offset-2"
														aria-label={m.workflows_diagnostic_open_node({ name: nodeName(node) })}
														data-diagnostic-node={node.id}
														onclick={() => node.id && onSelectNode?.(node.id)}>{nodeName(node)}</button
													>
												{:else}
													<span class="font-medium text-foreground">{nodeName(node)}</span>
												{/if}
											{/each}
											{#if group.nodes.length > SHOWN_NODES}
												<span title={group.nodes.slice(SHOWN_NODES).map(nodeName).join(', ')}>{' '}{m.workflows_diagnostic_more_nodes({ count: group.nodes.length - SHOWN_NODES })}</span>
											{/if}
										{/if}
									</dd>
								</div>
								{#if type}
									<div class="flex min-w-0 gap-1">
										<dt class="shrink-0">{m.workflows_column_source_type()}</dt>
										<dd class="min-w-0 font-mono break-all">{type}</dd>
									</div>
								{/if}
								{#if group.field}
									<div class="flex min-w-0 gap-1">
										<dt class="shrink-0">{m.workflows_column_field()}</dt>
										<dd class="min-w-0 font-mono break-all">{group.field}</dd>
									</div>
								{/if}
							</dl>
						</li>
					{/each}
				</ul>
			</section>
		{/each}
	</div>
{/if}

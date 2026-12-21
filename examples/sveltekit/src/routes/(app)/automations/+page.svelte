<script lang="ts">
	import { goto } from '$app/navigation';
	import { createAutomation, listAutomations, type Automation } from '#lib/orderly/workspace.ts';
	import { refresh } from '#lib/sessions.ts';
	import type { PageProps } from './$types';

	let { data, form }: PageProps = $props();

	// The customer's folder, read and added to straight from the browser with
	// the workspace session the page was rendered with.
	let session = $derived(data.session);
	let automations = $state<Automation[] | null>(null);
	let error = $state<string | null>(null);
	let creating = $state(false);

	const refreshWorkspace = () => refresh({ kind: 'workspace' });

	$effect(() => {
		let live = true;
		listAutomations(data.baseUrl, data.session, refreshWorkspace).then(
			(result) => {
				if (!live) return;
				automations = result.automations;
				session = result.session;
			},
			(failure: Error) => {
				if (live) error = failure.message;
			}
		);
		return () => {
			live = false;
		};
	});

	async function create() {
		creating = true;
		error = null;
		try {
			const name = `Automation ${new Date().toLocaleString('en-GB', { dateStyle: 'short', timeStyle: 'short' })}`;
			const created = await createAutomation(data.baseUrl, session, refreshWorkspace, name);
			session = created.session;
			await goto(`/automations/${encodeURIComponent(created.id)}`);
		} catch (failure) {
			error = (failure as Error).message;
			creating = false;
		}
	}
</script>

<header class="page-head">
	<div>
		<h1>Automations</h1>
		<p>Workflows that run when something happens in your shop. Each one opens in the KilasFlow editor.</p>
	</div>
	{#if data.canEdit}
		<div class="actions">
			<form method="POST" action="?/order">
				<button class="btn" type="submit" data-testid="simulate-order">Place a test order</button>
			</form>
			<button class="btn btn-primary" type="button" onclick={create} disabled={creating} data-testid="new-automation">
				New automation
			</button>
		</div>
	{/if}
</header>

{#if form?.message}
	<p class={form.error ? 'notice notice-error' : 'notice'} role="status" data-testid="order-status">{form.message}</p>
{/if}
{#if error}
	<p class="notice notice-error" role="alert">{error}</p>
{/if}

<section class="card">
	{#if automations === null}
		<p class="empty">Loading automations…</p>
	{:else if automations.length === 0}
		<p class="empty">No automations yet.</p>
	{:else}
		<ul class="list" data-testid="automation-list">
			{#each automations as automation (automation.id)}
				<li data-testid="automation-row" data-workflow-id={automation.id}>
					<a href="/automations/{encodeURIComponent(automation.id)}">
						<span>{automation.name}</span>
						<span class={automation.active ? 'pill pill-on' : 'pill'}>{automation.active ? 'Active' : 'Draft'}</span>
					</a>
				</li>
			{/each}
		</ul>
	{/if}
</section>

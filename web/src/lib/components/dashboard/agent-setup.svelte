<script lang="ts">
	import Copy from '@lucide/svelte/icons/copy';

	import { copyToClipboard } from '#lib/clipboard.js';
	import AppsSignIn from '#lib/components/dashboard/apps-sign-in.svelte';
	import OptionSelect from '#lib/components/dashboard/option-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { AGENT_GUIDE_URL, agentAddress, agentName, AGENTS, agentSetup, type Agent } from '#lib/dashboard/agent-setup.js';
	import * as m from '#lib/paraglide/messages.js';

	/** What to do with a new key to connect an AI agent. The key itself is shown above this. */
	let { appSignIn }: { appSignIn: boolean } = $props();

	let agent = $state<Agent>('claude-code');
	const address = agentAddress();
	const options = AGENTS.map((value) => ({ value, label: agentName(value) }));
	const setup = $derived(agentSetup(agent, address));
</script>

<div class="grid grid-cols-[minmax(0,1fr)] gap-2">
	<p id="agent-address-label" class="text-sm font-medium">{m.settings_agent_address()}</p>
	<div class="flex items-center gap-2">
		<code aria-labelledby="agent-address-label" class="min-w-0 flex-1 truncate rounded-md border border-border bg-muted/40 px-2 py-1 font-mono text-xs select-all" title={address}>{address}</code>
		<Button variant="outline" aria-label={m.settings_agent_copy_address()} onclick={() => void copyToClipboard(address)}>
			<Copy aria-hidden="true" />{m.settings_copy()}
		</Button>
	</div>
</div>

<div class="grid grid-cols-[minmax(0,1fr)] gap-2">
	<div class="flex items-center gap-2">
		<label for="agent-kind" class="text-sm font-medium">{m.settings_agent_which()}</label>
		<OptionSelect id="agent-kind" bind:value={agent} {options} class="w-36" />
		{#if setup.ready}
			<Button variant="outline" class="ml-auto" aria-label={m.settings_agent_copy_setup({ agent: agentName(agent) })} onclick={() => void copyToClipboard(setup.text)}>
				<Copy aria-hidden="true" />{m.settings_copy()}
			</Button>
		{/if}
	</div>
	<div class="grid grid-cols-[minmax(0,1fr)] gap-2" aria-live="polite">
		<p class="text-xs leading-5 wrap-anywhere text-muted-foreground">{setup.step}</p>
		<pre class="rounded-md border border-border bg-muted/40 px-2 py-1 font-mono text-xs leading-5 wrap-anywhere whitespace-pre-wrap">{setup.text}</pre>
		<p class="text-xs leading-5 text-muted-foreground">
			{setup.then}
			<a class="text-(--kf-accent-text) underline underline-offset-2" href={AGENT_GUIDE_URL} target="_blank" rel="noreferrer">{m.settings_agent_guide()}<span class="sr-only"> {m.nav_help_opens_new_tab()}</span></a>
		</p>
	</div>
</div>

<AppsSignIn on={appSignIn} />

<script lang="ts">
	import { agentAddress, APP_SIGN_IN_GUIDE_URL } from '#lib/dashboard/agent-setup.js';
	import * as m from '#lib/paraglide/messages.js';

	/** Said where a key for an agent is made: the apps that have no use for one. */
	let { on }: { on: boolean } = $props();
</script>

<p class="text-xs leading-5 wrap-anywhere text-muted-foreground">
	{#if on}
		{m.settings_agent_apps_sign_in({ address: agentAddress() })}
	{:else}
		{m.settings_agent_apps_sign_in_off()}
		<a class="text-(--kf-accent-text) underline underline-offset-2" href={APP_SIGN_IN_GUIDE_URL} target="_blank" rel="noreferrer">{m.settings_agent_apps_turn_on()}<span class="sr-only"> {m.nav_help_opens_new_tab()}</span></a>
	{/if}
</p>

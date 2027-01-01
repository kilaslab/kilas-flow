<script lang="ts">
	import * as m from '#lib/paraglide/messages.js';
	import { readerZone } from '#lib/workflow-editor/workflow-settings.js';

	/**
	 * Which clock a Schedule step's hours are read on. It is a setting of the
	 * whole workflow, out of sight from here, and a time on the wrong clock
	 * looks exactly like a right one until the run comes hours off.
	 */
	let { zone, readOnly = false, onZone, onOpenSettings }: {
		/** The workflow's own zone, '' when it leaves it to the server. */
		zone: string;
		readOnly?: boolean;
		onZone: (zone: string) => void;
		onOpenSettings?: () => void;
	} = $props();

	const mine = readerZone();
	const link = 'rounded text-(--kf-accent-text) underline underline-offset-2 focus-visible:outline-2 focus-visible:outline-offset-1';
</script>

<p class="text-2xs leading-4 {zone ? 'text-muted-foreground' : 'text-warning'}" data-testid="schedule-zone">
	{zone === '' ? m.properties_zone_server() : zone === mine ? m.properties_zone_mine({ zone }) : m.properties_zone_other({ zone, mine })}
	{#if !readOnly && zone !== mine}
		<button type="button" class={link} onclick={() => onZone(mine)}>{m.properties_zone_use({ zone: mine })}</button>
	{:else if !readOnly && onOpenSettings}
		<button type="button" class={link} onclick={onOpenSettings}>{m.properties_zone_change()}</button>
	{/if}
</p>

<script lang="ts">
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';

	/** What the figures of a period leave out: nothing, as a rule, and then nothing shows. */
	let { sampled, missing }: { sampled: boolean; missing: number } = $props();
</script>

{#if missing > 0}
	<p class="mt-1 text-xs text-(--kf-warning)" data-testid="api-missing">{m.endpoints_missing({ count: missing.toLocaleString(dateLocale()) })}</p>
{/if}
{#if sampled}
	<p class="mt-1 text-xs text-muted-foreground">{m.endpoints_sampled()}</p>
{/if}

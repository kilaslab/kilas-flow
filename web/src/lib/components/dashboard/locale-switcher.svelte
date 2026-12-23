<script lang="ts">
	import { cn } from '#lib/utils.js';
	import OptionSelect from '#lib/components/dashboard/option-select.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { currentLocale, localeOptions, rememberLocale, setLocale } from '#lib/i18n/locale.svelte.js';

	/**
	 * The language switcher.
	 *
	 * It sits in the sidebar rather than the dashboard header because that
	 * header is `lg:hidden` on the editor route — a control there would be
	 * missing from the one screen where a user reads the most copy. The mobile
	 * sheet renders the same component, so small viewports reach it too.
	 *
	 * It is the dashboard's styled select (OptionSelect, FEAT-f3hx3a), so its
	 * list follows the theme rather than drawing the operating system's menu
	 * in the dark theme. The trigger is a combobox named "Language"; a choice
	 * applies as soon as it is picked, through the one module that owns the
	 * locale.
	 *
	 * Settings shows it too, where people look for it first; `plain` leaves the
	 * sidebar's colours off.
	 */
	let { plain = false }: { plain?: boolean } = $props();
</script>

<OptionSelect
	aria-label={m.common_language()}
	value={currentLocale()}
	options={localeOptions()}
	onchange={(next) => {
		if (setLocale(next)) rememberLocale(next);
	}}
	class={cn('w-full', plain ? 'max-w-60' : 'border-sidebar-border bg-sidebar text-sidebar-foreground dark:bg-sidebar focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sidebar-ring')}
/>

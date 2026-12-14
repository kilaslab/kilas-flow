<script lang="ts">
	import type { Component } from 'svelte';
	import Monitor from '@lucide/svelte/icons/monitor';
	import Moon from '@lucide/svelte/icons/moon';
	import Sun from '@lucide/svelte/icons/sun';

	import * as Dropdown from '#lib/components/ui/dropdown-menu/index.js';
	import {
		isThemePreference,
		setThemePreference,
		THEME_PREFERENCES,
		themePreference,
		type ThemePreference
	} from '#lib/design-system/theme.svelte.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * The theme choice (FEAT-a3dwj2): system, light or dark.
	 *
	 * It sits in the sidebar footer with Help and the language, for the reason
	 * they do: the dashboard header is hidden on the editor route, and the
	 * editor is where a theme is looked at longest. It is a menu of three radio
	 * items, not a row of three buttons, because the collapsed rail is one
	 * icon wide and the mobile sheet renders the same component.
	 *
	 * The trigger carries the current choice in its name and its icon, so the
	 * state reads without opening the menu and never by colour alone.
	 */
	let { collapsed = false }: { collapsed?: boolean } = $props();

	// Written out rather than looked up by a composed key, so the tree-shaker
	// keeps exactly the messages this menu reaches.
	const OPTIONS: Record<ThemePreference, { label: () => string; icon: Component }> = {
		system: { label: m.nav_theme_system, icon: Monitor },
		light: { label: m.nav_theme_light, icon: Sun },
		dark: { label: m.nav_theme_dark, icon: Moon }
	};

	const current = $derived(themePreference());
	const CurrentIcon = $derived(OPTIONS[current].icon);
	const name = $derived(m.nav_theme_current({ theme: OPTIONS[current].label() }));
</script>

<Dropdown.Root>
	<Dropdown.Trigger
		data-theme-menu
		aria-label={name}
		title={collapsed ? name : undefined}
		class="flex h-7 w-full items-center rounded-md text-[0.8125rem] font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-sidebar-accent-foreground active:bg-sidebar-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring {collapsed
			? 'justify-center px-0'
			: 'gap-3 px-2'}"
	>
		<CurrentIcon aria-hidden="true" class={collapsed ? 'size-4' : 'size-3.5'} />
		{#if !collapsed}
			<span class="min-w-0 flex-1 truncate text-left">{m.nav_theme()}</span>
			<span class="text-xs font-normal">{OPTIONS[current].label()}</span>
		{/if}
	</Dropdown.Trigger>
	<Dropdown.Content side="top" align="start" class="w-44">
		<Dropdown.Label>{m.nav_theme()}</Dropdown.Label>
		<Dropdown.RadioGroup
			value={current}
			onValueChange={(next) => {
				if (isThemePreference(next)) setThemePreference(next);
			}}
		>
			{#each THEME_PREFERENCES as option (option)}
				{@const Icon = OPTIONS[option].icon}
				<Dropdown.RadioItem value={option}>
					<Icon aria-hidden="true" class="size-3.5 text-muted-foreground" />
					{OPTIONS[option].label()}
				</Dropdown.RadioItem>
			{/each}
		</Dropdown.RadioGroup>
	</Dropdown.Content>
</Dropdown.Root>

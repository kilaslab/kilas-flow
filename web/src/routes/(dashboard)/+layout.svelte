<script lang="ts">
	import { goto } from '$app/navigation';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import LogOut from '@lucide/svelte/icons/log-out';
	import Menu from '@lucide/svelte/icons/menu';
	import PanelLeftClose from '@lucide/svelte/icons/panel-left-close';
	import PanelLeftOpen from '@lucide/svelte/icons/panel-left-open';

	import { toast } from 'svelte-sonner';

	import { setSignedOutListener } from '#lib/api/http.js';
	import { logout } from '#lib/api/generated/auth/auth.js';
	import { authMode } from '#lib/dashboard/auth-mode.js';
	import type { PrincipalResource } from '#lib/api/generated/models/index.js';
	import DashboardNav from '#lib/components/dashboard/dashboard-nav.svelte';
	import HelpMenu from '#lib/components/dashboard/help-menu.svelte';
	import OwnerInvite from '#lib/components/dashboard/owner-invite.svelte';
	import LocaleSwitcher from '#lib/components/dashboard/locale-switcher.svelte';
	import ThemeMenu from '#lib/components/dashboard/theme-menu.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Sheet from '#lib/components/ui/sheet/index.js';
	import { EDITOR_SIDEBAR_BREAKPOINT, isEditorRoute, sidebarCollapsed as collapsedFor } from '#lib/dashboard/sidebar.js';
	import { crumbName } from '#lib/dashboard/crumb.svelte.js';
	import { sectionForPath, sectionLabel } from '#lib/dashboard/nav-sections.js';
	import * as m from '#lib/paraglide/messages.js';
	import { DEFAULT_THEME_COLOR, watchThemeColor } from '#lib/design-system/theme-color.js';
	import { mediaQuery } from '#lib/workflow-editor/media.svelte.js';
	let { children } = $props();
	let principal = $state<PrincipalResource | null>(null);
	let mobileNavOpen = $state(false);

	async function signOut() {
		try {
			await logout();
		} finally {
			await goto('/login');
		}
	}
	// (removed duplicated mobileNavOpen declaration)

	// Collapsed = icons-only rail. Default expanded until the client reports
	// its stored preference, so SSR and first paint never mismatch hydration.
	let storedCollapsed = $state(false);
	// A narrow editor starts with the rail so the canvas keeps its width; what
	// the user toggles to there lasts the session and is never stored.
	let editorChoice = $state<boolean | null>(null);
	const compact = mediaQuery(`(max-width: ${EDITOR_SIDEBAR_BREAKPOINT - 0.02}px)`);
	const editorRoute = $derived(isEditorRoute(page.url.pathname));
	const editorCompact = $derived(editorRoute && compact.current);
	const sidebarCollapsed = $derived(collapsedFor({ stored: storedCollapsed, editorRoute, compact: compact.current, editorChoice }));

	const STORAGE_KEY = 'kilasflow.sidebar.collapsed';

	// The browser chrome follows --kf-bg for whichever theme <html> carries.
	let themeColor = $state(DEFAULT_THEME_COLOR);
	onMount(() => watchThemeColor((hex) => (themeColor = hex)));

	// The session ended where something would be lost by leaving.
	onMount(() => {
		setSignedOutListener(() =>
			toast.warning(m.auth_session_ended(), {
				id: 'signed-out',
				duration: Infinity,
				description: m.auth_session_ended_body(),
				action: { label: m.auth_sign_in(), onClick: () => void window.open('/login', '_blank', 'noopener') }
			})
		);
		return () => setSignedOutListener(null);
	});

	onMount(() => {
		// Auth-off deployments never reach /auth/me: the health probe says the
		// mode, so the shell shows no user menu without a failed request.
		void authMode.principal().then((signedIn) => {
			principal = signedIn;
		});
		try {
			storedCollapsed = localStorage.getItem(STORAGE_KEY) === 'true';
		} catch {
			storedCollapsed = false;
		}
	});

	function toggleSidebar() {
		if (editorCompact) {
			editorChoice = !sidebarCollapsed;
			return;
		}
		storedCollapsed = !storedCollapsed;
		try {
			localStorage.setItem(STORAGE_KEY, String(storedCollapsed));
		} catch {
			// Private mode / blocked storage: the toggle still works for the session.
		}
	}

	// The top bar carries only the breadcrumb (FEAT-npc3ge): the page's title
	// is the H1 in the content, so a section is named once per screen. The
	// trail runs from the workspace root through the section; a detail route
	// (an execution, a data table) adds its name as the current crumb.
	const section = $derived(sectionForPath(page.url.pathname));
	const detailID = $derived(['executions', 'datastores'].includes(section) ? (page.params.id ?? '') : '');
	const detailCrumb = $derived(crumbName(detailID) ?? detailID);
</script>

<svelte:head>
	<meta name="theme-color" content={themeColor} />
</svelte:head>

<!-- The first Tab stop: past the menu to the page itself. A button, because a
     link to #dashboard-content would put the hash in the address, and with it
     in the page a reader goes back to. -->
<button
	type="button"
	class="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:h-7 focus:rounded-md focus:border focus:border-border focus:bg-popover focus:px-3 focus:text-sm focus:font-medium focus:text-popover-foreground"
	onclick={() => document.getElementById('dashboard-content')?.focus()}
>
	{m.common_skip_to_content()}
</button>
<div
	data-dashboard-shell
	data-sidebar-collapsed={sidebarCollapsed ? 'true' : 'false'}
	class="min-h-dvh bg-background lg:grid {sidebarCollapsed
		? 'lg:grid-cols-[3.5rem_minmax(0,1fr)]'
		: 'lg:grid-cols-[13rem_minmax(0,1fr)]'}"
>
	<aside class="hidden border-r border-sidebar-border bg-sidebar lg:sticky lg:top-0 lg:flex lg:h-dvh lg:flex-col">
		<div
			class="flex border-b border-sidebar-border {sidebarCollapsed
				? 'flex-col items-center gap-1 py-2'
				: 'h-11 flex-row items-center justify-between px-3'}">
			<a
				href="/app/workflows"
				class="flex items-center gap-2 rounded-md focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-sidebar-ring"
				title={sidebarCollapsed ? 'KilasFlow' : undefined}
			>
				<span aria-hidden="true" class="grid size-5 place-items-center rounded bg-sidebar-primary text-2xs font-semibold tracking-tight text-sidebar-primary-foreground">K</span>
				{#if !sidebarCollapsed}
					<span class="text-sm font-semibold tracking-tight text-sidebar-foreground">KilasFlow</span>
				{/if}
			</a>
			<button
				type="button"
				onclick={toggleSidebar}
				aria-expanded={!sidebarCollapsed}
				aria-label={sidebarCollapsed ? m.common_expand_sidebar() : m.common_collapse_sidebar()}
				title={sidebarCollapsed ? m.common_expand_sidebar() : m.common_collapse_sidebar()}
				class="grid size-7 place-items-center rounded-md text-sidebar-foreground/70 transition-colors hover:bg-accent hover:text-sidebar-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sidebar-ring"
			>
				{#if sidebarCollapsed}
					<PanelLeftOpen aria-hidden="true" class="size-4" />
				{:else}
					<PanelLeftClose aria-hidden="true" class="size-4" />
				{/if}
			</button>
		</div>
		<div class="flex-1 {sidebarCollapsed ? 'px-1' : 'px-2'} py-2">
			<DashboardNav collapsed={sidebarCollapsed} />
		</div>
		<div class="grid gap-1 border-t border-sidebar-border {sidebarCollapsed ? 'px-1' : 'px-2'} py-2">
			<HelpMenu collapsed={sidebarCollapsed} />
			<ThemeMenu collapsed={sidebarCollapsed} />
			<LocaleSwitcher />
		</div>
	</aside>

	<section class="min-w-0">
		<header class="sticky top-0 z-20 flex h-11 items-center gap-2 border-b border-border bg-background/95 px-3 backdrop-blur {editorRoute ? 'lg:hidden' : ''}">
			<Sheet.Root bind:open={mobileNavOpen}>
				<Sheet.Trigger>
					{#snippet child({ props })}
						<Button {...props} variant="ghost" size="icon" class="lg:hidden" aria-label={m.common_open_workspace_navigation()}>
							<Menu aria-hidden="true" />
						</Button>
					{/snippet}
				</Sheet.Trigger>
				<Sheet.Content side="left" class="w-[min(19rem,86vw)] p-0" aria-label={m.common_workspace_navigation()}>
					<div class="flex h-11 items-center border-b border-border px-3">
						<a href="/app/workflows" class="flex items-center gap-2 rounded-md focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring">
							<span aria-hidden="true" class="grid size-5 place-items-center rounded bg-primary text-2xs font-semibold tracking-tight text-primary-foreground">K</span>
							<span class="text-sm font-semibold tracking-tight">KilasFlow</span>
						</a>
					</div>
					<div class="px-2 py-2">
						<DashboardNav onNavigate={() => (mobileNavOpen = false)} />
					</div>
					<div class="grid gap-1 border-t border-border px-2 py-2">
						<HelpMenu />
						<ThemeMenu />
						<LocaleSwitcher />
					</div>
				</Sheet.Content>
			</Sheet.Root>

		<!-- The top bar carries only the breadcrumb (FEAT-npc3ge): a location
		     trail, deliberately without links. Section navigation is the
		     sidebar's one job and every detail route keeps its own back
		     control, so a clickable crumb would be a second link named exactly
		     like the sidebar's — two affordances pretending to be one. The
		     trail states the current section, then the item's name. -->
		<nav aria-label={m.common_breadcrumb()} class="min-w-0 flex-1">
			<ol class="flex min-w-0 items-center gap-1 text-xs">
				<li class="shrink-0 truncate font-medium text-muted-foreground" aria-current={detailCrumb ? undefined : 'page'}>
					{sectionLabel(section)}
				</li>
				{#if detailCrumb}
					<li aria-hidden="true" class="shrink-0 text-muted-foreground">/</li>
					<li class="min-w-0 truncate text-muted-foreground" aria-current="page" title={detailCrumb}>{detailCrumb}</li>
				{/if}
			</ol>
		</nav>
			{#if principal}
				<span class="hidden max-w-44 truncate text-xs text-muted-foreground sm:inline" title={principal.email ?? principal.name ?? principal.label ?? m.common_signed_in()}>{principal.email ?? principal.name ?? principal.label ?? m.common_signed_in()}</span>
				<Button variant="ghost" class="shrink-0 px-2 text-xs" onclick={() => void signOut()}>
					<LogOut aria-hidden="true" class="size-3.5" />
					{m.common_sign_out()}
				</Button>
			{/if}
		</header>
		{#if !editorRoute}<OwnerInvite />{/if}

		<main id="dashboard-content" tabindex="-1" class:min-h-0={editorRoute} class={editorRoute ? 'focus-region h-[calc(100dvh-2.75rem)] overflow-hidden lg:h-dvh' : 'focus-region min-w-0 px-4 py-5 sm:px-5'}>
			{@render children()}
		</main>
	</section>
</div>

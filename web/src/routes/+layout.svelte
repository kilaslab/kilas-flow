<script lang="ts">
	import { onMount } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import { QueryClientProvider } from '@tanstack/svelte-query';

	import '../app.css';
	import { Toaster } from '#lib/components/ui/sonner/index.js';
	import { pageOpened } from '#lib/page-error.js';
	import { createKilasFlowQueryClient } from '#lib/query-client.js';
	import { followSystemTheme } from '#lib/design-system/theme.svelte.js';
	import * as m from '#lib/paraglide/messages.js';
	import { applyDocumentLanguage, currentLocale } from '#lib/i18n/locale.svelte.js';

	let { children } = $props();
	const queryClient = createKilasFlowQueryClient();

	// The single writer of `<html lang>`. app.html keeps `lang="en"` as the
	// pre-hydration default of the base locale, and this effect corrects it to
	// the locale the reader actually chose. Importing the locale layer here,
	// above every route, is also what installs paraglide's getLocale override
	// before the first message is read.
	$effect(() => {
		const value = currentLocale();
		applyDocumentLanguage(value);
	});

	// app.html sets the reader's theme before the first paint; from here a
	// "system" choice keeps following the OS while the app is open. Mounted
	// above every route so the embedded editor follows it too, unless its
	// host named a theme (see holdTheme).
	onMount(followSystemTheme);

	// The error page opens an address again by itself once; a page that opened ends that count.
	afterNavigate(() => {
		if (!page.error) pageOpened();
	});

	// The loading mark app.html shows until there is something to look at.
	onMount(() => document.getElementById('kf-boot')?.remove());
</script>

<QueryClientProvider client={queryClient}>
	<div class="min-h-full">
		{@render children()}
	</div>
</QueryClientProvider>

<!-- The one toast system for every route, the embedded editor included
     (FEAT-3ykb4v AC2). Bottom centre, clear of the editor's Execute button. -->
<Toaster containerAriaLabel={m.common_notifications()} position="bottom-center" offset={{ bottom: 'var(--kf-toast-bottom, 64px)' }} mobileOffset={{ bottom: 'var(--kf-toast-bottom, 64px)' }} />

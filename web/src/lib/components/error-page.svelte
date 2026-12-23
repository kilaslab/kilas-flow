<script lang="ts">
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';

	import { Button } from '#lib/components/ui/button/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { mayReloadAlone, serverAnswers, whenServerIsBack } from '#lib/page-error.js';

	/**
	 * What is shown in place of a page that could not be opened: an address
	 * that leads nowhere, a part of the app the server could not deliver
	 * because it is restarting, or anything else.
	 *
	 * While the server is away it watches for it and opens the page that was
	 * asked for as soon as it is back, so nobody has to keep pressing Reload. A
	 * server that was never away gets one such try, then the button is left.
	 */
	let {
		status,
		unreachable = false,
		class: className = 'min-h-dvh',
		reload = () => location.reload()
	}: {
		status: number;
		unreachable?: boolean;
		class?: string;
		reload?: () => void;
	} = $props();

	/** The server answers and the page still does not load: watching it any longer promises nothing. */
	let answering = $state(false);
	const missing = $derived(status === 404);
	const away = $derived(unreachable && !answering);
	const heading = $derived(missing ? m.common_error_missing_title() : away ? m.common_error_unreachable_title() : m.common_error_failed_title());
	const body = $derived(missing ? m.common_error_missing_body() : away ? m.common_error_unreachable_body() : m.common_error_failed_body());

	let checking = $state(false);
	let stillAway = $state(false);

	$effect(() => {
		if (!unreachable) return;
		return whenServerIsBack((wasAway) => {
			if (wasAway || mayReloadAlone(location.href)) reload();
			else answering = true;
		});
	});

	async function tryAgain() {
		if (checking) return;
		// Reloading into a server that is away would trade this page for the
		// browser's own error page, so it is asked first.
		checking = true;
		stillAway = false;
		const answers = await serverAnswers();
		checking = false;
		if (answers) reload();
		else stillAway = true;
	}
</script>

<svelte:head>
	<title>{m.common_error_page_title({ title: heading })}</title>
</svelte:head>

<div class="grid place-items-center px-4 py-16 {className}" data-testid="error-page">
	<div class="w-full max-w-sm text-center">
		<span aria-hidden="true" class="mx-auto grid size-8 place-items-center rounded-lg bg-primary text-sm font-semibold text-primary-foreground">K</span>
		<h1 class="mt-4 text-base font-semibold tracking-tight">{heading}</h1>
		<p class="mt-1 text-sm leading-6 text-muted-foreground">{body}</p>
		<div class="mt-4 flex justify-center gap-2">
			{#if !missing}
				<Button onclick={() => void tryAgain()} disabled={checking}>
					<RefreshCw aria-hidden="true" />
					{m.common_try_again()}
				</Button>
			{/if}
			<!-- After a fault of the app's own the way out is a fresh start; with
			     the server away a reload would only end on the browser's page. -->
			<Button href="/app/workflows" variant={missing ? 'default' : 'outline'} data-sveltekit-reload={missing || away ? undefined : ''}>
				<ArrowLeft aria-hidden="true" />
				{m.common_error_back()}
			</Button>
		</div>
		<p role="status" class="mt-3 min-h-5 text-xs leading-5 text-muted-foreground">{stillAway ? m.common_error_still_away() : ''}</p>
	</div>
</div>

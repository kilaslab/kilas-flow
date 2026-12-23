<script lang="ts">
	import type { Snippet } from 'svelte';

	import * as m from '#lib/paraglide/messages.js';
	import { appearanceProperties, brandDocument, rememberedEmbedTheme, rememberEmbedTheme, resolveTheme, themeDocument } from '#lib/embed/brand-root.js';
	import { holdTheme } from '#lib/design-system/theme.svelte.js';
	import { markEmbedded } from '#lib/embed/embedded.js';
	import { embedSession, type EmbedSession } from '#lib/embed/session.svelte.js';

	/**
	 * Everything an embedded surface shares: the host handshake, the host's
	 * accent, theme, font and radius, the waiting state and the error card.
	 *
	 * The editor at /embed/{id}, the run list at /embed/{id}/executions and
	 * the data table grid at /embed/datastores/{id} are three routes, each its
	 * own frame load and its own handshake, and all sit inside this one shell
	 * so a host's branding reaches them identically. The
	 * surface itself is the `children` snippet, rendered with the session only
	 * once that session exists.
	 */
	let {
		workflowId = '',
		datastoreId,
		title,
		children
	}: {
		/** The workflow a workflow surface is open on. */
		workflowId?: string;
		/**
		 * The table the data table grid is open on. Given, the frame accepts
		 * only a datastore session for exactly this table (FEAT-9ep5pw).
		 */
		datastoreId?: string;
		/** The document title for a session's brand name, which is absent when the host sent none. */
		title?: (brand: string | undefined) => string;
		children: Snippet<[EmbedSession]>;
	} = $props();

	markEmbedded();

	// The session module attaches the token the moment it accepts the host's
	// message, before `session` is readable, and clears it when the frame is
	// torn down. That is deliberately not an effect here: an effect runs after
	// its children's, and the surface's first queries go out from those. The
	// locale arrives the same way — the module applies it before publishing
	// the session — so the copy below is already in the host's language.
	const embed = embedSession(() =>
		datastoreId !== undefined ? { kind: 'datastore', id: datastoreId } : { kind: 'workflow', id: workflowId }
	);
	const branding = $derived(embed.session?.branding ?? {});
	// Overlays portalled to <body> sit outside the shell below, so the accent
	// also goes on <html> while this route is mounted (removed on destroy).
	$effect(() => brandDocument(document.documentElement, branding.accent));

	// The host's theme (FEAT-yrnkz0). `system` follows the viewer's
	// prefers-color-scheme and keeps following it while the frame is open. The
	// palette, font and radius go on <html> for the same reason the accent
	// does: dialogs portalled to <body> must match the editor around them.
	let prefersLight = $state(false);
	$effect(() => {
		if (branding.theme !== 'system') return;
		const query = window.matchMedia('(prefers-color-scheme: light)');
		prefersLight = query.matches;
		const follow = (event: MediaQueryListEvent) => (prefersLight = event.matches);
		query.addEventListener('change', follow);
		return () => query.removeEventListener('change', follow);
	});
	// Until the session arrives the frame keeps the colours the host named last
	// time, which app.html already painted it in.
	const opening = rememberedEmbedTheme();
	const theme = $derived(embed.session ? resolveTheme(branding.theme, prefersLight) : opening);
	const appearance = $derived(appearanceProperties(branding));
	// A theme the host named is the host's decision: it holds `data-theme`
	// against the reader's own stored choice for as long as it applies, and
	// that choice is written back when the hold is released. A session that
	// names no theme takes no hold, so the editor follows the reader's choice
	// like the dashboard does.
	$effect(() => {
		const release = theme ? holdTheme() : undefined;
		const undo = themeDocument(document.documentElement, theme, appearance);
		return () => {
			undo();
			release?.();
		};
	});
	$effect(() => {
		if (embed.session) rememberEmbedTheme(theme);
	});
	const shellStyle = $derived(
		[
			branding.accent ? `--kf-accent-src: ${branding.accent};` : '',
			...Object.entries(appearance).map(([name, value]) => `${name}: ${value};`)
		].join(' ') || undefined
	);
	const pageTitle = $derived(
		title ? title(branding.name) : branding.name ? m.embed_page_title_branded({ brand: branding.name }) : m.embed_page_title()
	);
</script>

<svelte:head>
	<title>{pageTitle}</title>
	<!-- An embedded editor must never be indexed or linked out of its host. -->
	<meta name="robots" content="noindex, nofollow" />
</svelte:head>

<!--
	The embed shell is deliberately bare: no sidebar, no workspace header, no
	navigation to any other page. It shares the canvas with the dashboard but
	none of its chrome, so a host page cannot accidentally expose the internal
	product surface.

	The host's accent is one value: --kf-accent-src on this [data-kf-brand]
	shell. app.css re-derives every accent step here (fill, hover, pressed,
	the text on the fill, links, focus ring, node and row selection), and the
	text on the fill flips between ink and white by the accent's lightness.
	The value is sanitised by sanitizeBranding before it gets here.
-->
<main
	data-embed-shell
	data-kf-brand
	data-theme={theme}
	class="flex h-dvh min-h-0 flex-col overflow-clip bg-background text-foreground"
	style={shellStyle}
>
	{#if embed.waiting}
		<div aria-live="polite" class="grid flex-1 place-items-center text-sm text-muted-foreground">
			{m.embed_waiting()}
		</div>
	{:else if embed.error || !embed.session}
		<div class="grid flex-1 place-items-center p-6">
			<div role="alert" class="max-w-md rounded-xl border border-destructive/25 bg-destructive/5 p-5 text-center">
				<h1 class="font-semibold">{m.embed_could_not_open()}</h1>
				<p class="mt-1 text-sm leading-6 text-muted-foreground">{embed.error ?? m.embed_no_session()}</p>
			</div>
		</div>
	{:else}
		<!--
			Mounted only once the session exists, so every query inside is created
			with the token already attached.
		-->
		{@render children(embed.session)}
	{/if}
</main>

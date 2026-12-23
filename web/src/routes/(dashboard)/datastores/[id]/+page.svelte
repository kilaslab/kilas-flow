<script lang="ts">
	import { page } from '$app/state';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';

	import { nameCrumb } from '#lib/dashboard/crumb.svelte.js';
	import type { DatastoreResource } from '#lib/api/generated/models/index.js';
	import DatastoreGrid from '#lib/datastore/datastore-grid.svelte';
	import * as m from '#lib/paraglide/messages.js';

	// The grid itself is shared with the embedded data table grid
	// (FEAT-9ep5pw); the dashboard adds its way back, its title, the page
	// width and the column editor.
	const id = $derived(page.params.id ?? '');
	let detail = $state<DatastoreResource | null>(null);
</script>

<svelte:head>
	<title>{m.datastores_detail_page_title({ name: detail?.name ?? m.datastores_noun() })}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max) 2xl:max-w-none">
	<a
		href="/datastores"
		class="inline-flex items-center gap-2 rounded text-xs text-muted-foreground underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2"
	>
		<ArrowLeft aria-hidden="true" class="size-3.5" />{m.nav_datastores()}
	</a>

	<DatastoreGrid datastoreId={id} backHref="/datastores" onDetail={(next) => { detail = next; if (next) nameCrumb(next.id, next.name); }} />
</section>

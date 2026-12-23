<script lang="ts">
	import { page } from '$app/state';

	import ErrorPage from '#lib/components/error-page.svelte';

	// Inside the dashboard's own frame, so the navigation stays where it was
	// and another section is one click away.
</script>

<ErrorPage status={page.status} unreachable={page.error?.unreachable} class="min-h-[60dvh]" />

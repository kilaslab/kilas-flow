<script lang="ts">
	import { page } from '$app/state';

	import ErrorPage from '#lib/components/error-page.svelte';
</script>

<ErrorPage status={page.status} unreachable={page.error?.unreachable} />

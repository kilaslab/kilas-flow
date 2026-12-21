<script lang="ts">
	import { page } from '$app/state';
	import type { LayoutProps } from './$types';

	let { data, children }: LayoutProps = $props();

	const links = [
		{ href: '/automations', label: 'Automations' },
		{ href: '/orders', label: 'Orders' },
		{ href: '/usage', label: 'Usage' }
	];
</script>

<div class="shell" style:--accent={data.tenant.accent}>
	<aside class="sidebar">
		<div class="brand">
			<span class="brand-mark" aria-hidden="true">{data.tenant.name[0]}</span>
			<span data-testid="tenant-name">{data.tenant.name}</span>
		</div>
		<nav class="nav">
			{#each links as link (link.href)}
				<a href={link.href} aria-current={page.url.pathname.startsWith(link.href) ? 'page' : undefined}>{link.label}</a>
			{/each}
		</nav>
		<div class="who">
			<strong data-testid="user-name">{data.user.name}</strong>
			{data.user.role} · {data.user.email}
			<form method="POST" action="/logout">
				<button class="btn" type="submit" style="margin-top: 10px">Sign out</button>
			</form>
		</div>
	</aside>
	<main class="main">
		{@render children()}
	</main>
</div>

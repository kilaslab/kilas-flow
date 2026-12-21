<script lang="ts">
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
</script>

<main class="login">
	<div class="card">
		<h1>Sign in to Orderly</h1>
		<p class="muted">A pretend order-management SaaS with two customers. Each one is a KilasFlow tenant.</p>
		<form method="POST">
			{#each data.users as user (user.id)}
				<button class="btn" type="submit" name="user" value={user.id} data-testid="login-{user.id}">
					<span><strong>{user.name}</strong> <span class="muted">· {user.tenantName}</span></span>
					<span class="pill">{user.role}</span>
				</button>
			{/each}
		</form>
	</div>
</main>

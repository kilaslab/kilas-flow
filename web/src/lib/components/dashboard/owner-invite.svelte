<script lang="ts">
	import { onMount } from 'svelte';
	import LockOpen from '@lucide/svelte/icons/lock-open';
	import X from '@lucide/svelte/icons/x';

	import { Button } from '#lib/components/ui/button/index.js';
	import { authMode, readSetup } from '#lib/dashboard/auth-mode.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * The invitation on a server that runs without a sign-in because it did so
	 * before it was upgraded. It is not shown where the operator switched
	 * sign-in off themselves: there the server says it has nothing to set up.
	 */
	const HIDDEN = 'kilasflow.owner-invite.hidden';
	let invited = $state(false);

	onMount(async () => {
		try {
			if (sessionStorage.getItem(HIDDEN) === 'true') return;
		} catch {
			// Blocked storage: the invitation shows on every visit.
		}
		if (await authMode.authEnabled()) return;
		invited = (await readSetup())?.state === 'open';
	});

	function hide() {
		invited = false;
		try {
			sessionStorage.setItem(HIDDEN, 'true');
		} catch {
			// As above.
		}
	}
</script>

{#if invited}
	<aside aria-label={m.setup_invite_action()} class="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-warning/30 bg-warning/5 px-3 py-2 text-xs leading-5">
		<LockOpen aria-hidden="true" class="size-3.5 shrink-0 text-warning" />
		<p class="min-w-0 flex-1 basis-64">{m.setup_invite()}</p>
		<Button href="/setup" variant="outline">{m.setup_invite_action()}</Button>
		<Button variant="ghost" size="icon" aria-label={m.setup_invite_hide()} title={m.setup_invite_hide()} onclick={hide}>
			<X aria-hidden="true" />
		</Button>
	</aside>
{/if}

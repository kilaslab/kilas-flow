<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * The confirmation before executions are deleted, for one run or for a
	 * selection (FEAT-zn5rqy).
	 *
	 * It says how many runs go, because a selection can be wider than the
	 * screen, and how many stay because they have not finished, because the API
	 * refuses those and a count that quietly shrank would read as a bug. With
	 * nothing deletable it offers no confirm at all rather than a button that
	 * does nothing.
	 */
	let {
		open = $bindable(false),
		count,
		unfinished = 0,
		busy = false,
		error = null,
		onConfirm,
		onCloseAutoFocus
	}: {
		open?: boolean;
		/** How many executions confirming will delete. */
		count: number;
		/** How many selected executions are kept because they have not finished. */
		unfinished?: number;
		busy?: boolean;
		error?: string | null;
		onConfirm: () => void;
		/** Where focus goes when the dialog closes, for a list whose row is gone by then. */
		onCloseAutoFocus?: (event: Event) => void;
	} = $props();

	const title = $derived(
		count === 0 ? m.executions_delete_title_none() : count === 1 ? m.executions_delete_title_one() : m.executions_delete_title_many({ count })
	);
	const unfinishedNote = $derived(
		unfinished === 0
			? null
			: count === 0
				? m.executions_delete_none_finished()
				: unfinished === 1
					? m.executions_delete_unfinished_one()
					: m.executions_delete_unfinished_many({ count: unfinished })
	);
</script>

<!-- Closing is refused while a delete is in flight: the requests would carry on
     behind a dialog that no longer shows what they did. -->
<Dialog.Root bind:open onOpenChange={(next) => { if (!next && busy) open = true; }}>
	<Dialog.Content aria-describedby="delete-execution-description" {onCloseAutoFocus}>
		<Dialog.Header>
			<Dialog.Title>{title}</Dialog.Title>
			<Dialog.Description id="delete-execution-description">
				{#if count === 1}{m.executions_delete_description_one()}{:else if count > 1}{m.executions_delete_description_many({ count })}{/if}
				{#if unfinishedNote}{unfinishedNote}{/if}
			</Dialog.Description>
		</Dialog.Header>
		{#if error}<p role="alert" class="text-sm text-destructive">{m.executions_delete_failed({ message: error })}</p>{/if}
		<Dialog.Footer>
			<Button type="button" variant="outline" onclick={() => (open = false)} disabled={busy}>{m.executions_cancel()}</Button>
			{#if count > 0}
				<Button type="button" variant="destructive" onclick={onConfirm} disabled={busy} data-testid="confirm-delete-executions">
					{busy ? m.executions_deleting() : count === 1 ? m.executions_delete_confirm_one() : m.executions_delete_confirm_many({ count })}
				</Button>
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>

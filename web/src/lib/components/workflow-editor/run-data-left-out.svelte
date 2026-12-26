<script lang="ts">
	import Download from '@lucide/svelte/icons/download';
	import { toast } from 'svelte-sonner';

	import { message } from '#lib/api/http.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { formatBytes } from '#lib/workflow-editor/execution.js';
	import { downloadRun } from '#lib/workflow-editor/shown-run.js';

	/** Stands where a step's data would, when there is too much of it to show. */
	let { bytes, executionId }: { bytes: number; executionId?: string | null } = $props();

	let downloading = $state(false);

	async function download() {
		if (!executionId || downloading) return;
		downloading = true;
		try {
			await downloadRun(executionId);
		} catch (error) {
			toast.error(m.executions_download_run_failed({ message: message(error) }));
		} finally {
			downloading = false;
		}
	}
</script>

<div class="px-3 py-6 text-center" data-testid="run-data-left-out">
	<p class="text-xs font-medium">{m.executions_data_left_out({ size: formatBytes(bytes) })}</p>
	<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.executions_data_left_out_body()}</p>
	{#if executionId}
		<Button class="mt-3" variant="outline" disabled={downloading} onclick={() => void download()}>
			<Download aria-hidden="true" class="size-3.5" />
			{downloading ? m.executions_downloading_run() : m.executions_download_run()}
		</Button>
	{/if}
</div>

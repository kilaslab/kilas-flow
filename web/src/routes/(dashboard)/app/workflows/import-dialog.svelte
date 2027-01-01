<script lang="ts">
	import { goto } from '$app/navigation';
	import { onDestroy, untrack } from 'svelte';
	import Upload from '@lucide/svelte/icons/upload';

	import { message } from '#lib/api/http.js';
	import { convertWorkflowFragment, importWorkflow } from '#lib/api/generated/interop/interop.js';
	import type { ConvertedFragmentResource, ImportedWorkflowResource, ImportFile } from '#lib/api/generated/models/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { fetchImportText, ImportUrlError, parseImportUrl } from '#lib/dashboard/import-url.js';
	import { holdsSeveral, importFile } from '#lib/dashboard/import-several.js';
	import { unwrapTemplate } from '#lib/dashboard/template-envelope.js';
	import { withoutLargePins } from '#lib/workflow-editor/large-pins.js';
	import {
		atMappingCap,
		blockedReferences,
		importRequest,
		PreviewScheduler,
		previewRequest,
		type WorkflowIdChoices
	} from '#lib/dashboard/workflow-id-map.js';
	import * as m from '#lib/paraglide/messages.js';

	import CalledWorkflows from '#lib/components/dashboard/called-workflows.svelte';
	import FilePicker from '#lib/components/dashboard/file-picker.svelte';

	// Read when somebody opens the dialog: the report brings the node
	// catalogue's looks along, a quarter of what the workflow list would
	// otherwise load before it shows anything.
	const loadSeveral = () => import('./import-several.svelte');
	const loadReport = () => import('#lib/components/workflow-editor/import-report.svelte');

	/**
	 * n8n import beside workflow creation: a file upload, a URL and a paste box
	 * that send the document to the importer exactly as given. A URL is read by
	 * the browser (#lib/dashboard/import-url), so it reaches the importer through
	 * the same request as the other two. The browser parses
	 * the text only to build the request value — it never judges the document,
	 * because the importer is the authority on what is valid n8n JSON and it
	 * produces good diagnostics, while a browser-side pre-check would produce
	 * a second, worse set of error messages for the same input. The one thing
	 * it does is take a workflow out of an n8n template download's envelope
	 * (#lib/dashboard/template-envelope), which the importer read as a
	 * workflow with no nodes.
	 *
	 * Once there is a document, it is also previewed through the convert
	 * endpoint, which saves nothing. The preview lists the n8n workflow IDs
	 * that Execute Workflow nodes and workflow tools call, and the "Called
	 * workflows" section lets each be mapped to a workflow of this workspace;
	 * the map is previewed again as it changes and sent with the import as
	 * `workflowIds`. A document the preview cannot read shows no section: the
	 * import itself is what reports why.
	 *
	 * Several files, or a file that holds a list of workflows, are imported
	 * together (./import-several), which connects the calls between them.
	 */
	let {
		onImported,
		workflows = []
	}: {
		onImported: () => void;
		/** This workspace's workflows, offered as the targets of the map. */
		workflows?: readonly { id: string; name: string }[];
	} = $props();

	let open = $state(false);
	let fileName = $state<string | null>(null);
	let fileText = $state<string | null>(null);
	let url = $state('');
	let pasted = $state('');
	let name = $state('');
	let error = $state<string | null>(null);
	let importing = $state(false);
	let result = $state<ImportedWorkflowResource | null>(null);
	// What is imported together, once the source turns out to hold several.
	let several = $state.raw<ImportFile[] | null>(null);
	let fileInput = $state<HTMLInputElement | null>(null);
	let choices = $state<WorkflowIdChoices>({});
	let preview = $state<ConvertedFragmentResource | null>(null);
	let previewing = $state(false);
	let previewProblem = $state<string | null>(null);
	// The last URL read for a preview, so picking a mapping does not fetch
	// the address again.
	let fetchedUrl: { url: string; text: string } | null = null;
	type PreviewAnswer =
		| { result: ConvertedFragmentResource | null }
		| { several: ImportFile[] }
		| { failure: unknown; mapped: boolean };
	const scheduler = new PreviewScheduler<PreviewAnswer>(350, (outcome) => {
		previewing = false;
		const answer: PreviewAnswer = 'value' in outcome ? outcome.value : { failure: outcome.error, mapped: false };
		if ('several' in answer) {
			several = answer.several;
		} else if ('result' in answer) {
			preview = answer.result;
			previewProblem = null;
		} else if (answer.mapped) {
			// A refused map (a picked workflow deleted meanwhile, say) keeps
			// the rows on screen with the server's reason.
			previewProblem = message(answer.failure);
		} else {
			// A document the importer or the URL refuses has nothing to map,
			// and the import itself says why.
			preview = null;
			previewProblem = null;
		}
	});
	onDestroy(() => scheduler.cancel());

	const references = $derived(preview?.workflowReferences ?? null);
	const sortedWorkflows = $derived([...workflows].sort((a, b) => a.name.localeCompare(b.name)));
	const blocked = $derived(blockedReferences(references ?? [], preview?.unsupported ?? []));
	const confirmed = $derived(
		Object.fromEntries((references ?? []).filter((r) => r.workflowId).map((r) => [r.n8nWorkflowId, r.workflowId ?? '']))
	);
	const mappingCapped = $derived(atMappingCap(choices, references ?? []));
	// The report used to open scrolled to the bottom: the focus trap lands
	// on the first focusable element, which is the closing "Open" button.
	// Scrolling the dialog back to the top keeps the verdict on screen.
	let dialogScroll = $state<HTMLElement | null>(null);

	// The webhook addresses are labelled by node name, and the imported
	// document is the only place those names live: a node id says nothing to
	// the person who has to paste the URL into another system.
	const importedNodeNames = $derived(
		new Map((result?.workflow.latestVersion.document.nodes ?? []).map((node) => [node.id, node.name]))
	);

	$effect(() => {
		if (result) dialogScroll?.scrollTo({ top: 0 });
	});

	/** The source's value, or null when there is none to read. */
	async function previewDocument(source: { file: string | null; url: string; pasted: string }): Promise<unknown> {
		let raw: string;
		if (source.file !== null) {
			raw = source.file;
		} else if (source.url.trim() !== '') {
			if (!parseImportUrl(source.url)) return null;
			if (fetchedUrl?.url !== source.url) {
				fetchedUrl = { url: source.url, text: await fetchImportText(source.url) };
			}
			raw = fetchedUrl.text;
		} else {
			raw = source.pasted;
		}
		if (!raw.trim()) return null;
		try {
			return JSON.parse(raw);
		} catch {
			return null;
		}
	}

	// What was refused is about the text that was there: changing it takes the
	// sentence away.
	$effect(() => {
		void url;
		void pasted;
		error = null;
	});

	// Previews the document again whenever it or the map changes.
	$effect(() => {
		if (!open || result || several) return;
		const source = { file: fileText, url, pasted };
		const picked = { ...choices };
		if (source.file === null && !source.url.trim() && !source.pasted.trim()) {
			scheduler.cancel();
			untrack(() => {
				preview = null;
				previewProblem = null;
				previewing = false;
			});
			return;
		}
		const request = untrack(() => previewRequest(null, picked, references ?? []));
		const mapped = request.workflowIds !== undefined;
		untrack(() => (previewing = true));
		scheduler.request(async (): Promise<PreviewAnswer> => {
			let workflow: unknown;
			try {
				workflow = await previewDocument(source);
			} catch (failure) {
				return { failure, mapped: false };
			}
			if (workflow == null) return { result: null };
			if (holdsSeveral(workflow)) return { several: [{ ...(fileName ? { name: fileName } : {}), content: workflow }] };
			workflow = withoutLargePins(unwrapTemplate(workflow).workflow);
			try {
				const response = await convertWorkflowFragment({ ...request, workflow });
				if (response.status !== 200) throw new Error(m.workflows_unexpected_import());
				return { result: response.data };
			} catch (failure) {
				return { failure, mapped };
			}
		});
	});

	function choose(n8nWorkflowId: string, workflowId: string) {
		choices = { ...choices, [n8nWorkflowId]: workflowId };
	}

	function reset() {
		fileName = null;
		fileText = null;
		url = '';
		pasted = '';
		name = '';
		error = null;
		importing = false;
		result = null;
		choices = {};
		preview = null;
		previewing = false;
		previewProblem = null;
		fetchedUrl = null;
		several = null;
		scheduler.cancel();
		if (fileInput) fileInput.value = '';
	}

	function onOpenChange(next: boolean) {
		open = next;
		if (!next) reset();
	}

	async function onFileChange(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const files = [...(input.files ?? [])];
		const file = files[0];
		error = null;
		if (files.length > 1) {
			try {
				several = await Promise.all(files.map(async (one) => importFile(one.name, await one.text())));
			} catch {
				error = m.workflows_error_file_read();
			}
			return;
		}
		if (!file) {
			fileName = null;
			fileText = null;
			return;
		}
		try {
			fileText = await file.text();
			fileName = file.name;
		} catch {
			fileName = null;
			fileText = null;
			error = m.workflows_error_file_read();
		}
	}

	function clearFile() {
		fileName = null;
		fileText = null;
		error = null;
		if (fileInput) fileInput.value = '';
	}

	function urlProblem(thrown: unknown): string {
		if (!(thrown instanceof ImportUrlError)) return message(thrown);
		if (thrown.problem === 'invalid') return m.workflows_error_url_invalid();
		if (thrown.problem === 'status') return m.workflows_error_url_status({ status: thrown.status ?? 0 });
		return m.workflows_error_url_unreachable();
	}

	async function submitImport() {
		// One source is read: the chosen file, else the URL, else the paste. The
		// form disables the later ones while an earlier one is filled.
		const fromUrl = fileText === null && url.trim() !== '';
		if (!fromUrl && !(fileText ?? pasted).trim()) {
			error = m.workflows_error_choose_source();
			return;
		}
		importing = true;
		error = null;
		try {
			let raw: string;
			try {
				raw = fromUrl ? await fetchImportText(url) : (fileText ?? pasted);
			} catch (thrown) {
				error = urlProblem(thrown);
				return;
			}
			let document: unknown;
			try {
				document = JSON.parse(raw);
			} catch {
				// Syntax only: whether the parsed value *is* an n8n workflow is
				// the importer's call, answered as a 422 with the exact reason.
				error = fromUrl
					? m.workflows_error_invalid_json_url()
					: fileName
						? m.workflows_error_invalid_json_named({ name: fileName })
						: m.workflows_error_invalid_json();
				return;
			}
			if (holdsSeveral(document)) {
				several = [{ ...(fileName ? { name: fileName } : {}), content: document }];
				return;
			}
			const template = unwrapTemplate(document);
			const chosenName = name.trim() || template.name;
			const response = await importWorkflow(
				importRequest(withoutLargePins(template.workflow), chosenName || undefined, choices, references ?? [])
			);
			if (response.status !== 201) throw new Error(m.workflows_unexpected_import());
			result = response.data;
			onImported();
		} catch (thrown) {
			error = message(thrown);
		} finally {
			importing = false;
		}
	}

	async function openWorkflow() {
		if (!result) return;
		open = false;
		const id = result.workflow.id;
		reset();
		await goto(`/app/workflows/${id}`);
	}
</script>

<Dialog.Root {open} {onOpenChange}>
	<Dialog.Trigger>
		{#snippet child({ props })}
			<Button {...props} variant="outline">
				<Upload aria-hidden="true" />
				{m.workflows_import_n8n()}
			</Button>
		{/snippet}
	</Dialog.Trigger>
	<Dialog.Content
		aria-describedby="import-n8n-description"
		bind:ref={dialogScroll}
		size={result || several ? 'lg' : 'md'}
		class="max-h-[85vh] overflow-y-auto"
	>
		{#if several}
			{#await loadSeveral() then { default: ImportSeveral }}
				<ImportSeveral
					files={several}
					onBack={reset}
					onClose={() => onOpenChange(false)}
					{onImported}
					onDone={() => dialogScroll?.scrollTo({ top: 0 })}
				/>
			{/await}
		{:else}
		<Dialog.Header>
			<Dialog.Title>{result ? m.workflows_imported_title({ name: result.workflow.name }) : m.workflows_import_title()}</Dialog.Title>
			<Dialog.Description id="import-n8n-description">
				{#if result}
					{m.workflows_import_result_description()}
				{:else}
					{m.workflows_import_description()}
				{/if}
			</Dialog.Description>
		</Dialog.Header>
		{#if result}
			{#await loadReport() then { default: ImportReport }}
				<ImportReport
					issues={result.unsupported ?? []}
					workflowName={result.workflow.name}
					webhooks={result.webhooks ?? []}
					nodeNames={importedNodeNames}
				/>
			{/await}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={reset}>{m.workflows_import_another()}</Button>
				<Button type="button" onclick={() => void openWorkflow()}>{m.workflows_open_in_editor()}</Button>
			</Dialog.Footer>
		{:else}
			<form
				class="grid gap-4"
				onsubmit={(event) => {
					event.preventDefault();
					void submitImport();
				}}
			>
				<div class="grid gap-2">
					<label for="import-file" class="text-sm font-medium">{m.workflows_export_file()}</label>
					<div class="flex items-center gap-2">
						<FilePicker
							id="import-file"
							accept="application/json,.json"
							multiple
							class="flex-1"
							bind:ref={fileInput}
							{fileName}
							onchange={(event) => void onFileChange(event)}
							data-testid="import-file-picker"
						/>
						{#if fileName}
							<Button type="button" variant="ghost" class="h-6 shrink-0 px-2 text-xs" onclick={clearFile}>{m.workflows_clear()}</Button>
						{/if}
					</div>
				</div>
				<div class="grid gap-2">
					<label for="import-url" class="text-sm font-medium">{m.workflows_import_url_label()}</label>
					<Input
						id="import-url"
						type="url"
						bind:value={url}
						placeholder={'https://example.com/workflow.json'}
						autocomplete="off"
						disabled={fileText !== null}
						aria-describedby="import-url-hint"
					/>
					<p id="import-url-hint" class="text-xs text-muted-foreground">{m.workflows_import_url_hint()}</p>
				</div>
				<div class="grid gap-2">
					<label for="import-paste" class="text-sm font-medium">{m.workflows_or_paste()}</label>
					<Textarea
						id="import-paste"
						bind:value={pasted}
						placeholder={'{"name": "My workflow", "nodes": […]}'}
						rows={6}
						class="max-h-48 overflow-y-auto font-mono text-xs"
						disabled={fileText !== null || url.trim() !== ''}
					/>
					{#if fileText !== null}
						<p class="text-xs text-muted-foreground">{m.workflows_paste_disabled()}</p>
					{:else if url.trim() !== ''}
						<p class="text-xs text-muted-foreground">{m.workflows_paste_disabled_url()}</p>
					{/if}
				</div>
				<div class="grid gap-2">
					<label for="import-name" class="text-sm font-medium">{m.workflows_name_label()} <span class="font-normal text-muted-foreground">{m.workflows_optional()}</span></label>
					<Input id="import-name" bind:value={name} placeholder={m.workflows_name_default_placeholder()} />
				</div>
				<CalledWorkflows
					{references}
					{choices}
					workflows={sortedWorkflows}
					{blocked}
					{confirmed}
					checking={previewing}
					atCap={mappingCapped}
					problem={previewProblem}
					onChoose={choose}
				/>
				{#if error}
					<p role="alert" class="text-sm text-destructive">{error}</p>
				{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (open = false)} disabled={importing}>{m.workflows_cancel()}</Button>
					<Button type="submit" disabled={importing}>{importing ? m.workflows_importing() : m.workflows_import_submit()}</Button>
				</Dialog.Footer>
			</form>
		{/if}
		{/if}
	</Dialog.Content>
</Dialog.Root>

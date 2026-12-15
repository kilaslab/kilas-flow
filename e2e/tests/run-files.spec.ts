import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-eqzpzq AC4: a file a node produced can be viewed (images, PDF, text,
// JSON) or downloaded from the run's data, read from
// GET /executions/{id}/binary/{binaryId}. A file of any other type is only
// ever saved, never opened in the editor.

const FILES_CODE = [
	"const notes = await this.helpers.prepareBinaryData(Buffer.from('hello files'), 'notes.txt', 'text/plain')",
	"const data = await this.helpers.prepareBinaryData(Buffer.from('{\"a\":1,\"b\":[true]}'), 'data.json', 'application/json')",
	"const page = await this.helpers.prepareBinaryData(Buffer.from('<script>window.ranFromFile = 1</script>'), 'page.html', 'text/html')",
	'return [{ json: { made: 3 }, binary: { notes, data, page } }]'
].join('\n');

const DOCUMENT = {
	schemaVersion: 1,
	name: 'Run files',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'files',
			name: 'Make files',
			type: 'kilasflow.jsCode',
			typeVersion: 1,
			position: { x: 240, y: 0 },
			parameters: { mode: 'runOnceForAllItems', jsCode: FILES_CODE }
		}
	],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'files', port: 'main' } }],
	settings: {}
};

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');

test('a run’s files open with View and save with Download; HTML only downloads', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(canvas(page).locator('.svelte-flow__node[data-id="files"]')).toBeVisible();

	await page.getByTestId('toolbar-run').click();
	await expect(canvas(page).locator('.svelte-flow__node[data-id="files"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	await canvas(page).locator('.svelte-flow__node[data-id="files"]').click();
	const lastRun = page.getByRole('region', { name: 'Last run of Make files' });
	await expect(lastRun).toBeVisible();

	// Text shows as it is.
	await lastRun.getByRole('button', { name: 'View notes.txt' }).click();
	const dialog = page.getByTestId('binary-file-dialog');
	await expect(dialog).toBeVisible();
	await expect(dialog.getByRole('heading', { name: 'notes.txt' })).toBeVisible();
	await expect(dialog.getByTestId('binary-file-text')).toHaveText('hello files');
	await page.keyboard.press('Escape');
	await expect(dialog).toHaveCount(0);

	// JSON is indented like the rest of the run data.
	await lastRun.getByRole('button', { name: 'View data.json' }).click();
	await expect(dialog.getByTestId('binary-file-text')).toHaveText('{\n  "a": 1,\n  "b": [\n    true\n  ]\n}');

	// Download from the dialog saves the file under its own name.
	const fromDialog = page.waitForEvent('download');
	await dialog.getByTestId('binary-file-dialog-download').click();
	const saved = await fromDialog;
	expect(saved.suggestedFilename()).toBe('data.json');
	await page.keyboard.press('Escape');

	// HTML is never offered for viewing; it is only saved, with its bytes intact.
	await expect(lastRun.getByRole('button', { name: 'View page.html' })).toHaveCount(0);
	const download = page.waitForEvent('download');
	await lastRun.getByRole('button', { name: 'Download page.html' }).click();
	const html = await download;
	expect(html.suggestedFilename()).toBe('page.html');
	const stream = await html.createReadStream();
	const chunks: Buffer[] = [];
	for await (const chunk of stream) chunks.push(chunk as Buffer);
	expect(Buffer.concat(chunks).toString('utf8')).toBe('<script>window.ranFromFile = 1</script>');
	// Saving opened nothing: the editor is still where it was, in the one tab.
	await expect(page).toHaveURL(new RegExp(`/app/workflows/${workflow.id}$`));
	expect(page.context().pages()).toHaveLength(1);

	// The server itself refuses to serve that file as anything a browser runs.
	const list = await fetch(`${server.baseURL}/api/v1/executions?workflowId=${workflow.id}&limit=1`).then((response) => response.json());
	const executionId = list.items[0]?.id as string;
	expect(executionId).toBeTruthy();
	const execution = await fetch(`${server.baseURL}/api/v1/executions/${executionId}`).then((response) => response.json());
	const runs = execution.nodeRuns as { nodeId: string; output: { binary: Record<string, { id: string }> }[][] }[];
	const pageFile = runs.find((run) => run.nodeId === 'files')!.output[0]![0]!.binary.page!.id;
	const raw = await fetch(`${server.baseURL}/api/v1/executions/${executionId}/binary/${pageFile}`);
	expect(raw.status).toBe(200);
	expect(raw.headers.get('content-type')).toBe('application/octet-stream');
	expect(raw.headers.get('x-content-type-options')).toBe('nosniff');
	expect(raw.headers.get('content-disposition')).toMatch(/^attachment/);

	// A file id the execution never held answers 404.
	const missing = await fetch(`${server.baseURL}/api/v1/executions/${executionId}/binary/not-a-file`);
	expect(missing.status).toBe(404);
});

test('Execute step runs a node that made files again, and the files open from the step’s own run', async ({ page, server }) => {
	const document = {
		...DOCUMENT,
		name: 'Run files reused',
		nodes: [
			...DOCUMENT.nodes,
			{ id: 'pass', name: 'Pass on', type: 'kilasflow.noOp', typeVersion: 1, position: { x: 480, y: 0 } }
		],
		connections: [
			...DOCUMENT.connections,
			{ id: 'c2', kind: 'main', source: { nodeId: 'files', port: 'main' }, target: { nodeId: 'pass', port: 'main' } }
		]
	};
	const workflow = await createWorkflow(server.baseURL, document);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const pass = canvas(page).locator('.svelte-flow__node[data-id="pass"]');
	await expect(pass).toBeVisible();

	await page.getByTestId('toolbar-run').click();
	await expect(pass.locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	// Execute step reuses what is above a step only when it holds no file, since
	// a file belongs to the run that stored it. So Make files runs again in the
	// step's run, and the file Pass on hands on is that run's own.
	await pass.click();
	await page.getByRole('button', { name: 'Execute step Pass on' }).click();
	const executions = async () =>
		(await fetch(`${server.baseURL}/api/v1/executions?workflowId=${workflow.id}`).then((response) => response.json())).items as { id: string; status: string }[];
	await expect.poll(async () => (await executions()).map((run) => run.status)).toEqual(['succeeded', 'succeeded']);
	const [step] = await executions();
	const stepRun = await fetch(`${server.baseURL}/api/v1/executions/${step!.id}`).then((response) => response.json());
	const statuses = Object.fromEntries((stepRun.nodeRuns as { nodeId: string; status: string }[]).map((run) => [run.nodeId, run.status]));
	expect(statuses).toMatchObject({ files: 'succeeded', pass: 'succeeded' });
	await expect(canvas(page).locator('.svelte-flow__node[data-id="files"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
	await expect(pass.locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	const lastRun = page.getByRole('region', { name: 'Last run of Pass on' });
	await expect(lastRun).toBeVisible();
	await lastRun.getByRole('button', { name: 'View notes.txt' }).click();
	const dialog = page.getByTestId('binary-file-dialog');
	await expect(dialog.getByTestId('binary-file-text')).toHaveText('hello files');
	await expect(dialog.getByText('could not be loaded', { exact: false })).toHaveCount(0);
});

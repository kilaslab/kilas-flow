import type { FrameLocator, Page } from '@playwright/test';

import { addColumn, apiJson, createDatastore, insertRow } from '../fixtures/datastore';
import { createWorkflow } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { startStub, type StubServer } from '../helpers/stub';
import { expect, test as base, type KfTheme } from './fixtures';
import { pinResponses } from './pin';

// What a host's customer sees, in the second language: the editor around a
// failed trial, a built-in node opened, and a data table. The surfaces spec
// covers the dashboard; these three hold what only an embedded frame does
// (one Execute, the trial label, titles instead of a schema) and the words of
// the nodes, which no English picture shows.

// A server of its own: it admits the host page's origin, and what these tests
// create stays out of the lists the surfaces spec photographs.
const test = base.extend<object, { host: StubServer }>({
	host: [
		async ({}, use) => {
			const host = await startStub();
			await use(host);
			await host.close();
		},
		{ scope: 'worker' }
	],
	server: [
		async ({ host }, use) => {
			const server = await startServer({ allowedOrigin: host.origin });
			await use(server);
			await server.close();
		},
		{ scope: 'worker' }
	]
});

const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}) => ({ id, name, type, typeVersion: 1, position: { x, y }, parameters });
const link = (id: string, from: string, to: string, port = 'main') => ({ id, kind: 'main', source: { nodeId: from, port }, target: { nodeId: to, port: 'main' } });

const RESTOCK = {
	schemaVersion: 1,
	name: 'Cek stok harian',
	nodes: [
		node('start', 'Mulai', 'kilasflow.manual', 0, 100),
		node('stock', 'Ambil stok', 'kilasflow.set', 240, 100, { assignments: { stok: 3 } }),
		node('low', 'Stok menipis?', 'kilasflow.if', 480, 100, {
			conditions: { combinator: 'and', conditions: [{ leftValue: { mode: 'expression', value: '{{ $json.stok }}' }, operator: { type: 'number', operation: 'lt' }, rightValue: 5 }] }
		}),
		node('stop', 'Hentikan', 'kilasflow.stopAndError', 740, 0, { errorMessage: 'Stok tinggal 3, pesan ulang ke pemasok.' }),
		node('ok', 'Selesai', 'kilasflow.noOp', 740, 200)
	],
	connections: [link('c1', 'start', 'stock'), link('c2', 'stock', 'low'), link('c3', 'low', 'stop', 'true'), link('c4', 'low', 'ok', 'false')],
	settings: {}
};

/** Frames a workflow's editor or a table's grid in the host page, in Indonesian. */
async function openEmbed(page: Page, baseURL: string, host: StubServer, theme: KfTheme, subject: { workflow: string } | { datastore: string }): Promise<FrameLocator> {
	await pinResponses(page);
	const mint = 'workflow' in subject ? { workflowId: subject.workflow, scopes: ['workflow:read', 'workflow:write', 'workflow:run'], testRuns: true } : { datastoreId: subject.datastore, scopes: ['datastore:read', 'datastore:write'] };
	const session = await apiJson(baseURL, 'POST', '/embed-sessions', { ...mint, origin: host.origin }, 201);
	const query = new URLSearchParams({ server: baseURL, ...subject, token: session.token, scopes: mint.scopes.join(','), locale: 'id', theme, testRuns: String('testRuns' in mint) });
	await page.goto(host.url(`/host?${query}`));
	const frame = page.frameLocator('#e2e-frame');
	await expect(frame.locator('html')).toHaveAttribute('lang', 'id');
	return frame;
}

async function settle(page: Page): Promise<void> {
	await page.waitForLoadState('networkidle');
	const frame = page.frames().find((candidate) => candidate.url().includes('/embed/'))!;
	await frame.evaluate(() => document.fonts.ready);
	await frame.addStyleTag({ content: '*,*::before,*::after{transition:none!important;animation:none!important;caret-color:transparent!important}' });
	await page.mouse.move(0, 0);
}

test('an embedded editor after a failed trial, and a node opened in it', async ({ page, server, host, kfTheme }) => {
	const workflow = await createWorkflow(server.baseURL, RESTOCK);
	const frame = await openEmbed(page, server.baseURL, host, kfTheme, { workflow: workflow.id });
	const canvas = frame.getByTestId('workflow-canvas');
	await expect(canvas.locator('.svelte-flow__node')).toHaveCount(5);
	await expect(frame.getByRole('button', { name: /^Jalankan/ })).toHaveCount(1);

	await frame.getByTestId('canvas-execute').click();
	await expect(frame.getByRole('alert').filter({ hasText: 'Hentikan: Stok tinggal 3, pesan ulang ke pemasok.' })).toBeVisible();
	await settle(page);
	await expect(page).toHaveScreenshot('embed-editor-id.png');

	await canvas.locator('.svelte-flow__node').filter({ hasText: 'Stok menipis?' }).dblclick();
	await expect(frame.getByRole('dialog')).toBeVisible();
	await settle(page);
	await expect(page).toHaveScreenshot('embed-node-id.png');
});

test('an embedded data table reads as a table', async ({ page, server, host, kfTheme }) => {
	const store = await createDatastore(server.baseURL, 'Pelanggan');
	for (const [name, type] of [['nama_lengkap', 'string'], ['tanggal_lahir', 'dateOnly'], ['poin', 'number'], ['aktif', 'boolean'], ['referensi', 'string']] as const) await addColumn(server.baseURL, store.id, name, type);
	await insertRow(server.baseURL, store.id, { nama_lengkap: 'Budi Santoso', tanggal_lahir: '1994-05-12', poin: 120, aktif: true, referensi: '0a69f999-8fac-4e9c-a221-aab012345678' });
	await insertRow(server.baseURL, store.id, { nama_lengkap: 'Sari Dewi', poin: 45, aktif: false });
	const frame = await openEmbed(page, server.baseURL, host, kfTheme, { datastore: store.id });
	await expect(frame.getByRole('columnheader').filter({ hasText: 'Tanggal lahir' })).toBeVisible();
	await expect(frame.getByText('12 Mei 1994')).toBeVisible();
	await settle(page);
	await expect(page).toHaveScreenshot('embed-datastore-id.png');
});

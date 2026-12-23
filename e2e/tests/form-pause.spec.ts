import type { Browser } from '@playwright/test';

import { test, expect } from '../fixtures';
import { apiJson } from '../fixtures/datastore';
import { createWorkflow } from '../helpers/seed';

// A form whose workflow pauses for a few seconds: the visitor used to read
// "Form submitted" at once and never the ending its author wrote. The pages
// run no script, so the visitors here have none either.

const node = (id: string, name: string, type: string, parameters: Record<string, unknown>) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x: 0, y: 0 }, parameters });
const fields = (label: string) => ({ values: [{ fieldLabel: label, fieldType: 'text' }] });
const first = node('form', 'Form', 'formTrigger', { path: 'table', formTitle: 'Book a table', formFields: fields('Name') });
const second = node('more', 'More', 'form', { options: { formTitle: 'How many' }, formFields: fields('Guests') });
const pause = node('pause', 'Pause', 'wait', { resume: 'timeInterval', amount: 5, unit: 'seconds' });
const ending = (parameters: Record<string, unknown>) => node('end', 'End', 'form', { operation: 'completion', ...parameters });

async function publish(baseURL: string, name: string, nodes: Array<{ id: string }>): Promise<{ id: string; address: string }> {
	const connections = nodes.slice(1).map((target, index) => ({ id: `c${index}`, kind: 'main', source: { nodeId: nodes[index].id, port: 'main' }, target: { nodeId: target.id, port: 'main' } }));
	const workflow = await createWorkflow(baseURL, { schemaVersion: 1, name, nodes, connections, settings: {} });
	const [hook] = await apiJson(baseURL, 'GET', `/workflows/${workflow.id}/webhooks`);
	await apiJson(baseURL, 'POST', `/workflows/${workflow.id}/activate`, {});
	return { id: workflow.id, address: baseURL + hook.url };
}

const visitor = async (browser: Browser, locale: string) => (await browser.newContext({ javaScriptEnabled: false, locale })).newPage();

test('a pause between the last page and the ending', async ({ browser, server }) => {
	const { id, address } = await publish(server.baseURL, 'Table', [first, second, pause, ending({ respondWith: 'text', completionTitle: 'Your table is ready', completionMessage: 'Table 7 by the window.' })]);
	const page = await visitor(browser, 'en-US');
	await page.goto(address);
	await page.getByLabel('Name').fill('Ada');
	await page.getByRole('button', { name: 'Submit' }).click();
	await page.getByLabel('Guests').fill('4');
	await page.getByRole('button', { name: 'Submit' }).click();

	await expect(page.getByRole('heading', { name: 'One moment' })).toBeVisible();
	await expect(page.getByRole('status')).toContainText('Your answers were received');
	await expect(page.getByRole('heading', { name: 'Your table is ready' })).toBeVisible({ timeout: 20_000 });
	await expect(page.getByText('Table 7 by the window.')).toBeVisible();

	// The author's last screen survives a reload, and Back sends nothing again.
	await page.reload();
	await expect(page.getByRole('heading', { name: 'Your table is ready' })).toBeVisible();
	await page.goBack();
	await expect(page.getByRole('heading').first()).toBeVisible();
	const runs = await apiJson(server.baseURL, 'GET', `/executions?workflowId=${id}`);
	expect(runs.items).toHaveLength(1);
	await page.context().close();
});

test('a pause right after the first page, and an ending that leads elsewhere', async ({ browser, server }) => {
	const target = `${server.baseURL}/api/v1/health`;
	const { address } = await publish(server.baseURL, 'Elsewhere', [first, pause, ending({ respondWith: 'redirect', redirectUrl: target })]);
	const page = await visitor(browser, 'id-ID');
	await page.goto(address);
	await page.getByLabel('Name').fill('Ada');
	await page.getByRole('button', { name: 'Kirim' }).click();
	await expect(page.getByRole('heading', { name: 'Tunggu sebentar' })).toBeVisible();
	await page.waitForURL(target, { timeout: 20_000 });
	await page.context().close();
});

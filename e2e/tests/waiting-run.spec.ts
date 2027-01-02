import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow, runWorkflow } from '../helpers/seed';

// The page of a run that waits says what for, and links where that happens.

const waiting = (parameters: Record<string, unknown>) => ({
	schemaVersion: 1,
	name: 'Ask for a date',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{ id: 'wait', name: 'Wait', type: 'kilasflow.wait', typeVersion: 1, position: { x: 240, y: 0 }, parameters }
	],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'wait', port: 'main' } }],
	settings: {}
});

async function startWaiting(baseURL: string, parameters: Record<string, unknown>): Promise<string> {
	const { id } = await createWorkflow(baseURL, waiting(parameters));
	const run = await runWorkflow(baseURL, id);
	await expect.poll(async () => (await apiJson(baseURL, 'GET', `/executions/${run}`)).status).toBe('waiting');
	return run;
}

const FORM = { resume: 'form', formTitle: 'Pick a date', formFields: { values: [{ fieldLabel: 'Date', fieldType: 'date', requiredField: true }] } };

test('a run that waits for a form links the form, and goes on when it is submitted', async ({ page, server }) => {
	for (const limit of [{}, { limitWaitTime: true, limitAmount: 2 }]) {
		const run = await startWaiting(server.baseURL, { ...FORM, ...limit });
		await page.goto(`${server.baseURL}/executions/${run}`);
		const notice = page.getByTestId('waiting-form');
		await expect(notice).toContainText('Waiting for a form');
		const popup = page.waitForEvent('popup');
		await notice.getByRole('link', { name: 'Open form' }).click();
		const form = await popup;
		await form.locator('input[type="date"]').fill('2027-01-04');
		await form.getByRole('button', { name: 'Submit' }).click();
		await expect.poll(async () => (await apiJson(server.baseURL, 'GET', `/executions/${run}`)).status).toBe('succeeded');
		await form.close();
	}
});

test('a form wait started in the editor is answered from there', async ({ page, server }) => {
	const { id } = await createWorkflow(server.baseURL, waiting(FORM));
	await page.goto(`${server.baseURL}/app/workflows/${id}`);
	await page.getByTestId('canvas-execute').click();
	await expect(page.getByTestId('run-note-answer')).toHaveText('Open form');
	await expect(page.getByTestId('run-note-answer')).toHaveAttribute('href', /\/form-waiting\//);
});

test('a run that waits for a call shows the address to call', async ({ page, server }) => {
	const run = await startWaiting(server.baseURL, { resume: 'webhook' });
	await page.goto(`${server.baseURL}/executions/${run}`);
	await expect(page.getByTestId('waiting-url')).toContainText('/resume/');
	await expect(page.getByTestId('waiting-form')).toHaveCount(0);
});

test('the approval page of a run that waits for a click ends nothing, and the link says it was received', async ({ page, server }) => {
	const run = await startWaiting(server.baseURL, { resume: 'webhook', httpMethod: 'GET' });
	const status = async () => (await apiJson(server.baseURL, 'GET', `/executions/${run}`)).status;
	const link = new URL((await apiJson(server.baseURL, 'GET', `/executions/${run}`)).resumeUrl as string, server.baseURL).pathname;
	await page.goto(`${server.baseURL}${link.replace('/resume/', '/approve/')}`);
	await expect(page.getByRole('heading', { name: 'Nothing to approve' })).toBeVisible();
	expect(await status()).toBe('waiting');
	await page.goto(`${server.baseURL}${link}`);
	await expect(page.getByRole('heading', { name: 'Received', exact: true })).toBeVisible();
	await expect.poll(status).toBe('succeeded');
	await page.goto(`${server.baseURL}${link}`);
	await expect(page.getByRole('heading', { name: 'Already received' })).toBeVisible();
});

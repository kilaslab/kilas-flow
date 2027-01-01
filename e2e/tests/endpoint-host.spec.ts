// The workspace's own API domain on the API page: a domain that is not proven yet
// is answered with the DNS record to make, and a proven one is the base URL.
import { test, expect } from '../fixtures';
import { ordersApiDocument } from '../fixtures/api-endpoints';
import { createWorkflow } from '../helpers/seed';

const record = { type: 'TXT', name: '_kilasflow.api.example.test', value: 'kilasflow=abc123', found: false };

test('a domain that is not proven shows its DNS record, and is saved once the record is there', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, ordersApiDocument());
	expect((await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/activate`, { method: 'POST' })).status).toBe(200);

	// This server's only workspace is its own, which needs no record, so its
	// first two answers are the ones another workspace gets. The third is its own.
	let asked = 0;
	await page.route('**/api/v1/endpoints/host', (route) =>
		route.request().method() === 'PUT' && ++asked <= 2
			? route.fulfill({
					status: 422,
					contentType: 'application/problem+json',
					body: JSON.stringify({
						title: 'Unprocessable Entity',
						status: 422,
						detail: 'prove that api.example.test is this workspace’s',
						errors: [{ location: 'body.host', message: 'the DNS has no such record', value: record }]
					})
				})
			: route.fallback()
	);

	await page.goto(`${server.baseURL}/apis`);
	await page.getByTestId('api-host-open').click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Domain', { exact: true }).fill('api.example.test');
	await dialog.getByRole('button', { name: 'Save domain' }).click();

	const proof = dialog.getByTestId('api-host-proof');
	await expect(proof.getByText(record.name, { exact: true })).toBeVisible();
	await expect(proof.getByText(record.value, { exact: true })).toBeVisible();
	await expect(proof.getByRole('button', { name: 'Copy Value' })).toBeVisible();
	await expect(dialog.getByRole('alert')).toBeHidden();

	await dialog.getByRole('button', { name: 'Check again' }).click();
	await expect(dialog.getByRole('alert')).toHaveText("The record isn't there yet.");

	await dialog.getByRole('button', { name: 'Check again' }).click();
	await expect(dialog).toBeHidden();
	await expect(page.getByText('//api.example.test', { exact: false }).first()).toBeVisible();

	await expect(page.getByTestId('api-host-open')).toHaveText('Change domain');
});

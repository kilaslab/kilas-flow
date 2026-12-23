import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createEmbedSession, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { expectSelectValue, pickOption } from '../helpers/styled-select';

// FEAT-t58m89. The embed's execution history: `/embed/{id}/executions` lists
// the session workflow's runs (status and trigger filters, paging) and opens a
// run's read-only trace in the same frame, posting
// `kilasflow:execution-selected` to the host; `/embed/{id}?execution={run}`
// opens that trace directly. A run of another workflow answers 404 under the
// embed token, and the frame says so instead of showing a blank inspector.

function twoStepWorkflow(name: string): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'set1', name: 'Set One', type: 'kilasflow.set', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { assignments: { v: 'x' } } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'set1', port: 'main' } }],
		settings: {}
	};
}

interface HostOptions {
	serverURL: string;
	hostURL: string;
	workflowId: string;
	token: string;
	scopes: string[];
	surface?: 'executions';
	execution?: string;
	locale?: string;
}

async function openHost(page: Page, options: HostOptions): Promise<void> {
	const query = new URLSearchParams({
		server: options.serverURL,
		workflow: options.workflowId,
		token: options.token,
		scopes: options.scopes.join(',')
	});
	if (options.surface) query.set('surface', options.surface);
	if (options.execution) query.set('execution', options.execution);
	if (options.locale) query.set('locale', options.locale);
	await page.goto(`${options.hostURL}?${query.toString()}`);
}

type HostEvent = { origin: string; type: string; executionId?: string; workflowId?: string; code?: string };

const hostEvents = (page: Page) => page.evaluate(() => (window as unknown as { __e2eEvents: HostEvent[] }).__e2eEvents);

test('the embedded run list opens a read-only trace and tells the host which run', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, twoStepWorkflow('E2E Embed Runs'));
	const executionId = await runWorkflow(server.baseURL, workflow.id);
	const finished = await waitForExecution(server.baseURL, executionId);
	expect(finished.status).toBe('succeeded');
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });

	await openHost(page, {
		serverURL: server.baseURL,
		hostURL: stub.url('/host'),
		workflowId: workflow.id,
		token: session.token,
		scopes: session.scopes,
		surface: 'executions'
	});
	const frame = page.frameLocator('#e2e-frame');

	const list = frame.getByTestId('embed-executions');
	await expect(list.getByRole('heading', { name: 'Runs' })).toBeVisible({ timeout: 30_000 });
	const row = list.locator(`[data-testid="embed-execution-row"][data-execution-id="${executionId}"]`);
	await expect(row).toBeVisible();
	await expect(row).toContainText('Succeeded');
	await expect(row).toContainText('Manual');

	// Filters narrow through the server: a status the run does not have empties
	// the list, clearing restores it.
	const status = list.getByRole('combobox', { name: 'Status', exact: true });
	const trigger = list.getByRole('combobox', { name: 'Trigger', exact: true });
	await pickOption(frame, status, 'Failed');
	await expectSelectValue(status, 'failed');
	await expect(row).toHaveCount(0);
	await expect(list.getByRole('button', { name: 'Clear filters' }).first()).toBeVisible();
	await list.getByRole('button', { name: 'Clear filters' }).first().click();
	await expect(row).toBeVisible();
	await expectSelectValue(status, '');
	await pickOption(frame, trigger, 'Manual');
	await expectSelectValue(trigger, 'manual');
	await expect(row).toBeVisible();

	// Opening the run shows its trace in the same frame and tells the host.
	await row.getByTestId('embed-open-execution').click();
	const trace = frame.getByTestId('embed-execution-trace');
	await expect(trace).toBeVisible();
	// The run's id is for the host's support, so it waits behind a fold.
	await expect(trace.getByTestId('embed-execution-id')).toBeHidden();
	await trace.getByText('Technical detail', { exact: true }).click();
	await expect(trace.getByTestId('embed-execution-id')).toBeVisible();
	await expect(trace.getByTestId('embed-execution-id')).toHaveText(executionId);
	await expect(trace.getByTestId('embed-execution-trigger')).toContainText('Manual');
	const step = trace.locator('[data-testid="execution-canvas"] .svelte-flow__node[data-id="set1"]');
	await expect(step).toBeVisible();
	await step.click();
	await expect(trace.locator('[data-run-pane="out"] [data-mode="schema"]')).toHaveAttribute('aria-checked', 'true');
	await expect(trace.locator('[data-run-pane="out"] [data-schema-field="v"]')).toBeVisible();
	await expect
		.poll(async () => (await hostEvents(page)).find((event) => event.type === 'kilasflow:execution-selected'))
		.toMatchObject({ origin: server.baseURL, executionId, workflowId: workflow.id });

	// The trace is read-only: none of the dashboard's run controls are offered.
	for (const name of ['Stop', 'Retry', 'Delete']) {
		await expect(trace.getByRole('button', { name, exact: true })).toHaveCount(0);
	}

	await trace.getByTestId('embed-back-to-runs').click();
	await expect(row).toBeVisible();
	await expect(trace).toHaveCount(0);
});

test('?execution= opens one run directly, and another workflow\'s run is refused by name', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, twoStepWorkflow('E2E Embed Trace'));
	const other = await createWorkflow(server.baseURL, twoStepWorkflow('E2E Embed Trace Other'));
	const own = await runWorkflow(server.baseURL, workflow.id);
	const foreign = await runWorkflow(server.baseURL, other.id);
	await waitForExecution(server.baseURL, own);
	await waitForExecution(server.baseURL, foreign);
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });
	const base = { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, token: session.token, scopes: session.scopes };

	await openHost(page, { ...base, execution: own });
	const frame = page.frameLocator('#e2e-frame');
	const trace = frame.getByTestId('embed-execution-trace');
	await expect(trace.getByTestId('embed-execution-id')).toContainText(own, { timeout: 30_000 });
	await expect(trace.locator('[data-testid="execution-canvas"] .svelte-flow__node[data-id="set1"]')).toBeVisible();
	// No editor behind it: the trace replaces the canvas editor.
	await expect(frame.getByRole('button', { name: 'Add step' })).toHaveCount(0);

	await openHost(page, { ...base, execution: foreign });
	await expect(frame.getByText('This run does not exist, or it belongs to another workflow.')).toBeVisible({ timeout: 30_000 });
	await expect(frame.getByTestId('embed-execution-id')).toHaveCount(0);
	await expect
		.poll(async () => (await hostEvents(page)).find((event) => event.type === 'kilasflow:error'))
		.toMatchObject({ code: 'not-found' });
});

test('the run list follows the session locale', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, twoStepWorkflow('E2E Embed Runs Locale'));
	const executionId = await runWorkflow(server.baseURL, workflow.id);
	await waitForExecution(server.baseURL, executionId);
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });

	await openHost(page, {
		serverURL: server.baseURL,
		hostURL: stub.url('/host'),
		workflowId: workflow.id,
		token: session.token,
		scopes: session.scopes,
		surface: 'executions',
		locale: 'id'
	});
	const list = page.frameLocator('#e2e-frame').getByTestId('embed-executions');
	await expect(list.getByRole('heading', { name: 'Run', exact: true })).toBeVisible({ timeout: 30_000 });
	await expect(list.locator(`[data-testid="embed-execution-row"][data-execution-id="${executionId}"]`)).toContainText('Berhasil');
	await list.getByTestId('embed-open-execution').first().click();
	await expect(page.frameLocator('#e2e-frame').getByTestId('embed-back-to-runs')).toHaveText(/Semua run/);
});

test('on a phone, a run\'s start time stays clear of its duration', async ({ page, server, stub }) => {
	await page.setViewportSize({ width: 390, height: 780 });
	const workflow = await createWorkflow(server.baseURL, twoStepWorkflow('E2E Embed Runs Phone'));
	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });
	await openHost(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, token: session.token, scopes: session.scopes, surface: 'executions', locale: 'id' });

	const row = page.frameLocator('#e2e-frame').getByTestId('embed-execution-row').first();
	await expect(row).toBeVisible({ timeout: 30_000 });
	const start = (await row.getByTestId('embed-open-execution').boundingBox())!;
	const duration = (await row.getByRole('cell').nth(2).boundingBox())!;
	expect(start.x + start.width).toBeLessThanOrEqual(duration.x);
});

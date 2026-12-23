import { test, expect } from '../fixtures';
import { createEmbedSession, createWorkflow } from '../helpers/seed';

// Saving never changes what an active workflow runs. The editor says when the
// revision saved last is not the live one, and one button puts it live. And a
// run that left something out says so beside "Run succeeded".

async function api(baseURL: string, method: string, path: string, body?: unknown, wantStatus = 200): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, {
		method,
		headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	expect(response.status, `${method} ${path}`).toBe(wantStatus);
	return response.json();
}

function webhookWorkflow(name: string, reply: string): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'hook', name: 'Webhook', type: 'kilasflow.webhook', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { path: 'live-version', httpMethod: 'POST' } },
			// Placed where Tidy up will not leave it, so the test has an edit to make.
			{ id: 'set', name: 'Reply', type: 'kilasflow.set', typeVersion: 1, position: { x: 40, y: 400 }, parameters: { assignments: { reply } } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'hook', port: 'main' }, target: { nodeId: 'set', port: 'main' } }],
		settings: {}
	};
}

/** An active workflow with a saved revision that is not live. */
async function changedSinceActivation(baseURL: string, name: string): Promise<string> {
	const workflow = await createWorkflow(baseURL, webhookWorkflow(name, 'before'));
	await api(baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	await api(baseURL, 'PUT', `/workflows/${workflow.id}`, webhookWorkflow(name, 'after'));
	return workflow.id;
}

async function live(baseURL: string, workflowId: string): Promise<{ current: boolean; reply: unknown }> {
	const workflow = await api(baseURL, 'GET', `/workflows/${workflowId}`);
	return {
		current: workflow.activeVersion.id === workflow.latestVersion.id,
		reply: workflow.activeVersion.document.nodes.find((node: { id: string }) => node.id === 'set').parameters.assignments.reply
	};
}

test('the editor says when saved changes are not live, and puts them live in one step', async ({ page, server }) => {
	const id = await changedSinceActivation(server.baseURL, 'E2E Live Version');
	expect(await live(server.baseURL, id)).toEqual({ current: false, reply: 'before' });

	await page.goto(`${server.baseURL}/app/workflows/${id}`);
	const header = page.locator('[data-workflow-editor] header');
	const note = page.getByTestId('not-live-note');
	await expect(note).toContainText('still runs the previous version');
	await expect(header).toContainText('Saved, not live yet');
	await note.getByRole('button', { name: 'Publish changes' }).click();
	await expect(note).toHaveCount(0);
	await expect(header).toContainText('All changes saved');
	expect(await live(server.baseURL, id)).toEqual({ current: true, reply: 'after' });

	// An edit alone changes nothing that is live, and is announced as unsaved.
	await page.getByTestId('tidy-up').click();
	await expect(header).toContainText('Unsaved changes');
	await expect(note).toHaveCount(0);
	await page.getByTestId('toolbar-save').click();
	await expect(note).toBeVisible();

	// With another edit on the canvas, the one button saves it and puts it live.
	await page.getByTestId('undo-toolbar').click();
	await note.getByRole('button', { name: 'Save and publish' }).click();
	await expect(note).toHaveCount(0);
	await expect(header).toContainText('All changes saved');
	expect((await live(server.baseURL, id)).current).toBe(true);
});

test('an embedded editor offers the step to a session that may publish, and only says it to one that may not', async ({ page, server, stub }) => {
	const id = await changedSinceActivation(server.baseURL, 'E2E Embedded Live Version');
	const open = async (scopes: string[]) => {
		const session = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin, scopes });
		await page.goto(
			`${stub.url('/host')}?server=${encodeURIComponent(server.baseURL)}` +
				`&workflow=${encodeURIComponent(id)}` +
				`&token=${encodeURIComponent(session.token)}` +
				`&scopes=${encodeURIComponent(session.scopes.join(','))}`
		);
		return page.frameLocator('#e2e-frame').getByTestId('not-live-note');
	};

	const told = await open(['workflow:write']);
	await expect(told).toBeVisible({ timeout: 30_000 });
	await expect(told.getByRole('button')).toHaveCount(0);

	const offered = await open(['workflow:write', 'workflow:publish']);
	await offered.getByRole('button', { name: 'Publish changes' }).click({ timeout: 30_000 });
	await expect(offered).toHaveCount(0);
	expect(await live(server.baseURL, id)).toEqual({ current: true, reply: 'after' });
});

test('a run that did not save every field says which, in the editor and on its own page', async ({ page, server }) => {
	const table = await api(server.baseURL, 'POST', '/datastores', { name: 'E2E Unsaved Fields', columns: [{ name: 'name', type: 'string' }] }, 201);
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Unsaved Fields',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'set', name: 'Answers', type: 'kilasflow.set', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { assignments: { name: 'Ada', phone: '0812' } } },
			{
				id: 'save',
				name: 'Save the answers',
				type: 'kilasflow.datastore',
				typeVersion: 1,
				position: { x: 480, y: 0 },
				parameters: { resource: 'row', operation: 'insert', dataTableId: { __rl: true, mode: 'id', value: table.id }, columns: { mappingMode: 'autoMapInputData', value: {} } }
			}
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'set', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'set', port: 'main' }, target: { nodeId: 'save', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('canvas-execute').click();
	const warnings = page.getByTestId('run-warnings');
	await expect(warnings).toContainText('Save the answers: Not saved, because the data table has no column with this name: phone', { timeout: 30_000 });

	const opened = page.context().waitForEvent('page');
	await page.getByRole('link', { name: 'View execution' }).click();
	await expect((await opened).getByTestId('run-warnings')).toContainText('phone');
});

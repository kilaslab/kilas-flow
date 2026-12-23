import { test, expect } from '../fixtures';
import { createEmbedSession, createWorkflow } from '../helpers/seed';

// A host that mints with testRuns shows its user an editor whose every run is
// a trial. The toolbar says so with a label and no switch, the canvas holds the
// one Execute an embedded editor has, and the run it queues is recorded as a test run.
test('an editor minted with testRuns starts test runs and cannot be switched to real ones', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Embed Test Runs',
		nodes: [{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } }],
		connections: [],
		settings: {}
	});
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, testRuns: true });
	expect(session.testRuns).toBe(true);

	await page.goto(
		`${stub.url('/host')}?server=${encodeURIComponent(server.baseURL)}` +
			`&workflow=${encodeURIComponent(workflow.id)}` +
			`&token=${encodeURIComponent(session.token)}` +
			`&scopes=${encodeURIComponent(session.scopes.join(','))}` +
			`&testRuns=${session.testRuns}`
	);
	const frame = page.frameLocator('#e2e-frame');
	await expect(frame.getByTestId('toolbar-test-runs')).toHaveText('Test mode', { timeout: 30_000 });
	await expect(frame.getByRole('button', { name: /Test (run|mode)/ })).toHaveCount(0);
	await expect(frame.getByRole('button', { name: /^Execute/ })).toHaveText(['Execute workflow']);

	const queued = page.waitForResponse((response) => /\/workflows\/[^/]+\/run(-draft)?$/.test(new URL(response.url()).pathname));
	await frame.getByTestId('canvas-execute').click();
	const response = await queued;
	expect(response.status()).toBe(202);
	expect(await response.json()).toMatchObject({ test: true });
});

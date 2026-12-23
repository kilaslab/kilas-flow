import type { Locator } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createCredential, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// FEAT-xj5tv6 AC5: a service's logo keeps its real colours on the canvas, the
// red ones (Gmail, YouTube, Redis, Qdrant, Reddit) included, so an error must
// never rest on red alone. A healthy Gmail node shows none of the error
// signals; a failing or invalid one shows a mark, a ring and words.

const mail = (id: string, name: string, x: number, credential: string, messageId: unknown = 'm1') => ({
	id,
	name,
	type: 'kilasflow.gmail',
	typeVersion: 1,
	position: { x, y: 0 },
	parameters: { resource: 'message', operation: 'get', messageId },
	credentials: { gmailOAuth2: credential }
});

/** What a node shows with its colours taken away. */
async function signals(node: Locator) {
	await expect(node.locator('[data-brand-mark="gmail"]')).toBeVisible();
	return node.evaluate(async (element) => {
		// A badge fades and grows in (kf-run-settle): read what it settles on,
		// not a frame on the way. An endless animation, a spinner's, is not waited for.
		const settling = element.getAnimations({ subtree: true }).filter((animation) => animation.effect?.getComputedTiming().iterations !== Infinity);
		await Promise.all(settling.map((animation) => animation.finished.catch(() => undefined)));
		const tile = element.querySelector('.kf-node-tile')!;
		const ring = getComputedStyle(tile, '::after');
		const badge = element.querySelector('[data-run-badge="error"]');
		const mark = element.querySelector('[data-invalid-mark]');
		const shown = (target: Element | null) => !!target && target.getBoundingClientRect().width >= 14 && Number(getComputedStyle(target).opacity) > 0;
		return {
			failedBadge: shown(badge) && !!badge!.querySelector('svg'),
			failedName: badge?.getAttribute('aria-label') ?? null,
			failedRing: ring.content !== 'none' && ring.outlineStyle === 'solid' && parseFloat(ring.outlineWidth) >= 2,
			invalidMark: shown(mark) ? mark!.textContent!.trim() : null
		};
	});
}

const HEALTHY = { failedBadge: false, failedName: null, failedRing: false, invalidMark: null };
const FAILED = { failedBadge: true, failedName: 'Failed', failedRing: true, invalidMark: null };

test('a Gmail node looks failed only when it failed, on the editor canvas and on the replay', async ({ page, server }) => {
	const credential = await createCredential(server.baseURL, { name: 'E2E Red Logo', type: 'gmailOAuth2', fields: { clientId: 'e2e', clientSecret: 'e2e' } });
	// The server under test may only call 127.0.0.1, so the first Gmail step
	// fails without touching the network and the second is never reached.
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Red Logo',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			mail('read', 'Read order', 240, credential.id),
			mail('archive', 'Archive order', 480, credential.id)
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'read', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'read', port: 'main' }, target: { nodeId: 'archive', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const canvas = page.locator('[data-testid="workflow-canvas"]');
	const node = (scope: Locator, id: string) => scope.locator(`.svelte-flow__node[data-id="${id}"]`);

	expect(await signals(node(canvas, 'read'))).toEqual(HEALTHY);
	expect(await signals(node(canvas, 'archive'))).toEqual(HEALTHY);
	await expect(node(canvas, 'read')).toHaveAttribute('aria-label', 'Read order');

	await page.getByTestId('toolbar-run').click();
	await expect(node(canvas, 'read').getByRole('img', { name: 'Failed' })).toBeVisible();
	// The badge grows in as the run settles; it is judged at its full size.
	await expect.poll(() => signals(node(canvas, 'read'))).toEqual(FAILED);
	expect(await signals(node(canvas, 'archive'))).toEqual(HEALTHY);

	const execution = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	expect(execution.status).toBe('failed');
	await page.goto(`${server.baseURL}/executions/${execution.id}`);
	const replay = page.locator('[data-testid="execution-canvas"]');
	await expect(node(replay, 'read').getByRole('img', { name: 'Failed' })).toBeVisible();
	await expect.poll(() => signals(node(replay, 'read'))).toEqual(FAILED);
	expect(await signals(node(replay, 'archive'))).toEqual(HEALTHY);
	await expect(node(replay, 'read')).toHaveAttribute('aria-label', /^Read order: Failed/);
	await expect(node(replay, 'archive')).not.toHaveAttribute('aria-label', /Failed/);
});

test('an invalid Gmail node shows its mark and says why, before a run and beside the badge of one', async ({ page, server }) => {
	const credential = await createCredential(server.baseURL, { name: 'E2E Red Logo Invalid', type: 'gmailOAuth2', fields: { clientId: 'e2e', clientSecret: 'e2e' } });
	// An expression that reads a node the workflow lacks: marked while
	// editing, and accepted by the server, which fails the step when it runs.
	const unknown = { mode: 'expression', value: "{{ $('Nope').item.json.id }}" };
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Red Logo Invalid',
		nodes: [{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } }, mail('read', 'Read order', 240, credential.id, unknown)],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'read', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const node = page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="read"]');
	const why = /^Read order: .*No node named "Nope" in this workflow/;
	await expect(node).toHaveAttribute('aria-label', why);
	expect(await signals(node)).toEqual({ ...HEALTHY, invalidMark: '!' });

	await page.getByTestId('toolbar-run').click();
	await expect(node.getByRole('img', { name: 'Failed' })).toBeVisible();
	expect(await signals(node)).toEqual({ ...FAILED, invalidMark: '!' });
	await expect(node).toHaveAttribute('aria-label', why);
	const mark = (await node.locator('[data-invalid-mark]').boundingBox())!;
	const badge = (await node.locator('[data-run-badge="error"]').boundingBox())!;
	expect(mark.x + mark.width, 'the two marks do not overlap').toBeLessThanOrEqual(badge.x);
});

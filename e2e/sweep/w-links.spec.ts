import { ALL, events, mint, openHost } from './host';
import { reviewedAgentDocument, startReviewedAgentStub } from '../helpers/reviewed-agent';
import { startServer } from '../helpers/server';
import { flow, Hunt, n, scene, wire } from './hunt';

const text = (s: string) => s.replace(/\s+/g, ' ').slice(0, 600);

// Links in the frame: what a click on each does under the SDK's sandbox.
scene('embed-links', async (h) => {
	const id = await h.make(flow('Links', [n('c', 'When chat message received', 'chatTrigger', 0, 0), n('s', 'Reply', 'set', 240, 0, { assignments: { output: 'See [our page](https://example.com/help)' } }), { ...n('t', 'Telegram', '', 480, 0), type: 'pack.telegram', disabled: true } as any], [wire('c', 's')]));
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id, scopes: ALL, actor: { id: 'u1' } }) }]);
	const f = frames[0];
	page.context().on('page', (p) => h.log(`a new tab: ${p.url()}`));
	await f.locator('.svelte-flow__node[data-id="t"]').click({ timeout: 30000 });
	await page.waitForTimeout(500);
	await h.step('docs link', async () => { await f.getByRole('link', { name: 'Docs' }).click(); await page.waitForTimeout(800); await h.shot('docs'); h.log(`frames ${page.frames().map((x) => x.url()).join(' ')}`); });
	await f.locator('.svelte-flow__node[data-id="t"]').press('ArrowDown');
	await f.getByTestId('workflow-chat-button').click();
	await f.getByTestId('workflow-chat-input').fill('halo');
	await page.keyboard.press('Enter');
	await page.waitForTimeout(2500);
	await h.shot('chat');
	await h.step('View execution', async () => { await f.getByRole('link', { name: 'View execution' }).first().click({ timeout: 3000 }); await page.waitForTimeout(1500); await h.shot('left'); h.log(`frames ${page.frames().map((x) => x.url()).join(' ')}`); h.log(text(await f.locator('body').innerText())); });
	h.log(JSON.stringify(await events(page)));
});

// A person in the frame has to approve something: is there a way?
scene('embed-review', async (h0) => {
	const agent = await startReviewedAgentStub();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${agent.port}`, allowedOrigin: h0.stub.origin });
	const h = new Hunt(h0.page, h0.name, server, h0.stub);
	const id = await h.make(reviewedAgentDocument('Refunds with a yes', agent.port));
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id, scopes: ALL, allow: { nodeTypes: undefined }, actor: { id: 'u1' } }) }]);
	const f = frames[0];
	page.context().on('page', (p) => h.log(`a new tab: ${p.url()}`));
	await f.getByTestId('canvas-execute').click({ timeout: 30000 });
	await page.waitForTimeout(4000);
	await h.shot('asked');
	h.log(text(await f.getByTestId('run-question').innerText()));
	await h.step('open the review page', async () => {
		await f.getByTestId('run-question').getByRole('link').click({ timeout: 3000 });
		await page.waitForTimeout(1200);
		await h.shot('clicked');
		h.log(`frames ${page.frames().map((x) => x.url()).join(' ')}`);
	});
	h.log(JSON.stringify(await events(page)));
	await server.close();
	await agent.close();
});

// A frame of 900 px, as beside a host's own menu: move a step with the mouse.
scene('embed-narrow-drag', async (h) => {
	const id = await h.make(flow('Pindah', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Set One', 'set', 240, 0, { assignments: { v: 'x' } })], [wire('m', 's')]));
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id }), style: 'width:900px;height:600px' }]);
	const node = frames[0].locator('.svelte-flow__node[data-id="s"]');
	await node.waitFor({ timeout: 30000 });
	await page.waitForTimeout(600);
	const at = await h.centre(node);
	await h.drag(at, { x: at.x, y: at.y + 90 });
	await page.waitForTimeout(500);
	await h.shot('after-a-drag');
	h.log(`dialogs after a drag: ${await frames[0].getByRole('dialog').count()}`);
});

// Sessions of half a minute, and a reader whose clock is 20 minutes ahead: how often is the host asked?
scene('embed-asked-too-often', async (h) => {
	const id = await h.make(flow('Sering', [n('m', 'Manual Trigger', 'manual', 0, 0)]));
	for (const [name, ttl, ahead] of [['30 s sessions', 30, 0], ['clock 20 min ahead', 900, 20 * 60_000]] as const) {
		const page = await h.page.context().newPage();
		if (ahead) await page.addInitScript((ms) => { const real = Date.now.bind(Date); Date.now = () => real() + ms; }, ahead);
		let asked = 0;
		await page.exposeFunction('newSession', async () => { asked += 1; return mint(h, { workflowId: id, ttlSeconds: ttl }); });
		const { frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id, ttlSeconds: ttl }) }], { page, renew: true });
		await frames[0].locator('.svelte-flow__node').first().waitFor({ timeout: 30000 });
		await page.waitForTimeout(8000);
		h.log(`${name}: the host was asked ${asked} times in 8 seconds`);
		await page.close();
	}
});

// Copy a step in one editor, paste it in another, and the menu's Copy and Paste.
scene('embed-clipboard', async (h) => {
	const doc = (name: string) => flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Set One', 'set', 240, 0, { assignments: { v: 'x' } })], [wire('m', 's')]);
	const [a, b] = [await h.make(doc('A')), await h.make(doc('B'))];
	await h.page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
	const { page, frames } = await openHost(h, [{ kind: 'editor', id: a, session: await mint(h, { workflowId: a }), style: 'height:400px' }, { kind: 'editor', id: b, session: await mint(h, { workflowId: b }), style: 'height:400px' }]);
	await frames[0].locator('.svelte-flow__node[data-id="s"]').click({ timeout: 30000 });
	await page.keyboard.press('ControlOrMeta+c');
	await page.waitForTimeout(400);
	await h.shot('copied');
	const pane = frames[1].getByTestId('workflow-canvas');
	await pane.click({ position: { x: 40, y: 150 } });
	await page.keyboard.press('ControlOrMeta+v');
	await page.waitForTimeout(600);
	await h.shot('pasted');
	h.check('the step is in the second editor', (await frames[1].locator('.svelte-flow__node').count()) === 3, String(await frames[1].locator('.svelte-flow__node').count()));
});

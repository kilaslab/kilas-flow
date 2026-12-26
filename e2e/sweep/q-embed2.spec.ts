import { ALL, events, mint, openHost } from './host';
import { flow, n, scene, wire } from './hunt';

const text = (s: string) => s.replace(/\s+/g, ' ').slice(0, 600);

// Opened with a session that has ended already (a page left open in a tab), and a host that gives no new one.
scene('embed-expired-from-the-start', async (h) => {
	const id = await h.make(flow('Old', [n('m', 'Manual Trigger', 'manual', 0, 0)]));
	const session = { ...(await mint(h, { workflowId: id })), token: 'kfe1.aaaa.bbbb' };
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session }, { kind: 'executions', id, session, style: 'height:300px' }]);
	await page.waitForTimeout(4000);
	await h.shot('refused');
	for (const f of frames) h.log(text(await f.locator('body').innerText()));
	h.log(JSON.stringify(await events(page)));
	await h.step('then a good one', async () => {
		const good = await mint(h, { workflowId: id });
		await page.evaluate((s) => { (window as any).kf[0].setSession(s); (window as any).kf[1].setSession(s); }, good);
		await page.waitForTimeout(2500);
		await h.shot('renewed');
		for (const f of frames) h.log(text(await f.locator('body').innerText()));
	});
});

scene('embed-credentials-after-renewal', async (h) => {
	const one = await h.api('POST', '/credentials', { name: 'CRM milik toko', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'a' }, allowedDomains: ['127.0.0.1'] }, 201);
	const id = await h.make(flow('Creds', [n('m', 'Manual Trigger', 'manual', 0, 0), { ...n('h', 'HTTP Request', 'httpRequest', 240, 0, { url: h.stub.url('/ok'), method: 'GET', authentication: 'httpHeaderAuth' }), credentials: { httpHeaderAuth: { id: one.id, name: one.name } } } as any], [wire('m', 'h')]));
	const good = await mint(h, { workflowId: id });
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: { ...good, token: 'kfe1.aaaa.bbbb' } }]);
	await page.waitForTimeout(3000);
	await page.evaluate((s) => (window as any).kf[0].setSession(s), good);
	await frames[0].locator('.svelte-flow__node[data-id="h"]').click({ timeout: 20000 });
	await page.waitForTimeout(800);
	await h.shot('panel');
	h.log(text(await frames[0].getByTestId('node-inspector').innerText()));
});

// A real 20 second session, renewed by the page as the docs show.
scene('embed-short-session', async (h) => {
	const id = await h.make(flow('Short', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Set One', 'set', 240, 0, { assignments: { v: 'x' } })], [wire('m', 's')]));
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id, ttlSeconds: 70 }) }], { renew: true });
	let asked = 0;
	await page.exposeFunction('newSession', async () => { asked += 1; return mint(h, { workflowId: id, ttlSeconds: 70 }); });
	const f = frames[0];
	await f.locator('.svelte-flow__node[data-id="s"]').click({ timeout: 30000 });
	for (let i = 0; i < 18; i += 1) { await page.keyboard.press('ArrowRight'); await page.waitForTimeout(5000); }
	await page.keyboard.press('ControlOrMeta+s');
	await page.waitForTimeout(800);
	h.log(`asked ${asked}; ${JSON.stringify((await h.stored(id)).nodes[1].position)}`);
	h.log(JSON.stringify(await events(page)));
	await h.shot('end');
});

// Keys and focus: what the page below the frame does while someone works in it.
scene('embed-keys-and-scroll', async (h) => {
	const id = await h.make(flow('Keys', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Set One', 'set', 240, 0, { assignments: { v: 'x' } })], [wire('m', 's')]));
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id }) }], { before: '<div style="height:500px">Above</div>', after: '<div style="height:1200px">Below</div>' });
	const f = frames[0];
	const y = () => page.evaluate(() => scrollY);
	await f.getByTestId('toolbar-save').waitFor({ timeout: 30000 });
	await page.waitForTimeout(800);
	h.check('opening the editor does not scroll the page', (await y()) === 0, String(await y()));
	h.log(`focus after open ${await page.evaluate(() => document.activeElement?.tagName)}`);
	await page.evaluate(() => scrollTo(0, 450));
	const before = await y();
	await f.locator('.svelte-flow__node[data-id="s"]').click();
	await page.waitForTimeout(400);
	for (const key of ['ArrowDown', 'ArrowDown', ' ', 'PageDown', 'Escape', 'Tab', 'Tab']) { await page.keyboard.press(key); await page.waitForTimeout(120); h.log(`${key}: page at ${await y()} (was ${before})`); }
	await h.step('wheel on the canvas', async () => {
		const box = (await f.getByTestId('workflow-canvas').boundingBox())!;
		await page.mouse.move(box.x + 200, box.y + 200);
		await page.mouse.wheel(0, 300);
		await page.waitForTimeout(300);
		h.log(`wheel: page at ${await y()}`);
	});
	await f.getByTestId('toolbar-add-step').click();
	await page.waitForTimeout(400);
	h.log(`picker: page at ${await y()}`);
	await page.keyboard.press('Escape');
	await page.keyboard.press('?');
	await page.waitForTimeout(400);
	h.log(`shortcuts: page at ${await y()}`);
	await h.shot('end');
	await page.keyboard.press('Escape');
	await h.step('tab gets out of the frame', async () => {
		await page.locator('#hostsave').focus();
		const seen: string[] = [];
		for (let i = 0; i < 60; i += 1) { await page.keyboard.press('Tab'); seen.push(await page.evaluate(() => document.activeElement?.tagName ?? '')); }
		h.log(`host focus: ${[...new Set(seen)].join(',')} in ${seen.length} tabs; last ${seen.at(-1)}`);
	});
});

scene('embed-chat-reply', async (h) => {
	const id = await h.make(flow('Chat', [n('c', 'When chat message received', 'chatTrigger', 0, 0), n('s', 'Set One', 'set', 240, 0, { assignments: { output: 'Halo juga' } })], [wire('c', 's')]));
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id, scopes: ALL, actor: { id: 'u1', displayName: 'Rina' } }), options: { locale: 'id' }, style: 'height:420px' }]);
	const f = frames[0];
	await f.getByTestId('toolbar-save').waitFor({ timeout: 30000 });
	h.log(`run on a chat ${JSON.stringify(await page.evaluate(() => (window as any).kf[0].run()))}`);
	await page.waitForTimeout(500);
	await h.shot('chat-open');
	await f.getByTestId('workflow-chat-input').fill('halo');
	await page.keyboard.press('Enter');
	await page.waitForTimeout(2500);
	await h.shot('answered');
	h.log(JSON.stringify(await events(page)));
});

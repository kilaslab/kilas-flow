import { flow, n, norm, scene, wire } from './hunt';

const DOC = (name: string) => flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url: 'https://example.com/a' }), n('z', 'Last', 'noOp', 480, 0)], [wire('m', 'h'), wire('h', 'z')]);

scene('two-tabs-save', async (h) => {
	const id = await h.make(DOC('Two tabs'));
	const p = h.page;
	const q = await p.context().newPage();
	h.watch(q, 'tab2 ');
	await h.open(id);
	await h.open(id, q);
	const type = async (page: typeof p, text: string) => {
		await page.bringToFront();
		await h.node('h', page).click();
		await page.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true }).fill(text);
		await page.waitForTimeout(100);
	};
	await type(p, 'https://example.com/one');
	await h.save(id);
	await type(q, 'https://example.com/two');
	const stored = await h.save(id, q);
	h.check('the second tab does not overwrite', stored.nodes[1].parameters.url === 'https://example.com/one', stored.nodes[1].parameters.url);
	await h.shot('conflict', q);
	// Edit on after the conflict, then keep mine: which text is stored, and is the rest still marked unsaved?
	await type(q, 'https://example.com/two-later');
	await q.getByRole('button', { name: /mine/i }).first().click();
	await q.waitForTimeout(500);
	await h.shot('kept-mine', q);
	const after = (await h.stored(id)).nodes[1].parameters.url;
	const shown = await q.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true }).inputValue().catch(() => '(panel closed)');
	h.check('keep mine stores what is on the canvas', after === shown, { stored: after, shown, saveEnabled: await q.getByTestId('toolbar-save').isEnabled() });
	h.log(`strips: ${(await q.getByRole('status').allTextContents()).join(' | ')} / ${(await q.getByRole('alert').allTextContents()).join(' | ')}`);
	const final = await h.save(id, q);
	h.log(`saved again: ${final.nodes[1].parameters.url}`);
	// The first tab, unchanged, comes back into focus with an old copy.
	await p.bringToFront();
	await p.evaluate(() => { window.dispatchEvent(new Event('visibilitychange')); document.dispatchEvent(new Event('visibilitychange')); window.dispatchEvent(new Event('focus')); });
	await p.waitForTimeout(800);
	h.log(`first tab shows: ${await p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true }).inputValue().catch(() => 'no panel')}`);
	await type(p, 'https://example.com/three');
	await h.save(id);
	await h.shot('first-tab-again');
	await p.getByRole('button', { name: /reload|theirs/i }).first().click().catch((e) => h.log(`no reload button: ${String(e).slice(0, 100)}`));
	await p.waitForTimeout(500);
	await h.node('h').click();
	h.log(`after reload theirs: ${await p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true }).inputValue()} save enabled ${await p.getByTestId('toolbar-save').isEnabled()} strips ${(await p.getByRole('alert').allTextContents()).join('|')}`);
});

scene('api-changes-it-meanwhile', async (h) => {
	const id = await h.make(DOC('API meanwhile'));
	const p = h.page;
	await h.open(id);
	await h.node('h').click();
	const url = p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true });
	await url.fill('https://example.com/mine');
	const theirs = DOC('API meanwhile');
	theirs.nodes[2].name = 'Renamed by API';
	await h.api('PUT', `/workflows/${id}`, theirs);
	// A refetch on focus offers it.
	await p.clock.install().catch(() => undefined);
	await p.clock.fastForward(40_000).catch(() => undefined);
	await p.evaluate(() => { document.dispatchEvent(new Event('visibilitychange')); window.dispatchEvent(new Event('visibilitychange')); });
	await p.waitForTimeout(800);
	h.log(`strips: ${(await p.getByRole('status').allTextContents()).join(' | ').slice(0, 300)}`);
	await h.shot('offered');
	await p.getByTestId('toolbar-save').click();
	await p.waitForTimeout(600);
	await h.shot('conflict');
	h.log(`strips: ${(await p.getByRole('alert').allTextContents()).join(' | ').slice(0, 300)}`);
	await p.getByRole('button', { name: /save mine/i }).first().click().catch((e) => h.log(`no such button ${String(e).slice(0, 80)}`));
	await p.waitForTimeout(700);
	await h.shot('overwritten');
	const d = await h.stored(id);
	h.log(`stored ${d.nodes[1].parameters.url} ${d.nodes[2].name}; canvas says ${await h.node('z').textContent()}; url ${await url.inputValue().catch(() => 'panel gone')}`);
	h.check('the canvas stays as it was after keeping mine', await url.isVisible());
	h.log(`strips left: ${(await p.getByRole('status').allTextContents()).join(' | ').slice(0, 300)} / ${(await p.getByRole('alert').allTextContents()).join(' | ').slice(0, 300)}`);
});

scene('old-answer-arrives-after-a-save', async (h) => {
	// A read that was under way when Save was pressed, on a slow line, answers with the revision before it.
	const id = await h.make(DOC('Late answer'));
	const p = h.page;
	await h.open(id);
	await h.node('h').click();
	const url = p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true });
	await p.route(`**/api/v1/workflows/${id}`, async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		const response = await route.fetch();
		await new Promise((r) => setTimeout(r, 1500));
		await route.fulfill({ response });
	});
	await p.clock.install();
	await url.fill('https://example.com/saved');
	await p.clock.fastForward(40_000);
	const asked = p.waitForRequest((r) => r.method() === 'GET' && r.url().endsWith(`/workflows/${id}`), { timeout: 4000 }).then(() => true, () => false);
	await p.evaluate(() => { document.dispatchEvent(new Event('visibilitychange')); window.dispatchEvent(new Event('visibilitychange')); });
	h.log(`a read was started: ${await asked}`);
	await p.keyboard.press('ControlOrMeta+s');
	await p.waitForTimeout(500);
	h.log(`stored: ${(await h.stored(id)).nodes[1].parameters.url}`);
	await p.waitForTimeout(2000);
	await p.clock.runFor(2000).catch(() => undefined);
	await h.shot('later');
	if (!(await url.isVisible())) await h.node('h').click();
	h.check('the saved edit is still on the canvas', (await url.inputValue()) === 'https://example.com/saved', await url.inputValue());
	await url.fill('https://example.com/next');
	await p.keyboard.press('ControlOrMeta+s');
	await p.waitForTimeout(600);
	h.check('the next save is not refused', (await h.stored(id)).nodes[1].parameters.url === 'https://example.com/next', (await p.getByRole('alert').allTextContents()).join('|'));
	await h.shot('next');
});

scene('leave-with-unsaved', async (h) => {
	const id = await h.make(DOC('Leave'));
	const p = h.page;
	await p.goto(`${h.base}/app/workflows`);
	await p.getByRole('link', { name: 'Leave' }).first().click();
	await p.getByTestId('toolbar-save').waitFor();
	await p.waitForTimeout(400);
	const edit = async (text: string) => {
		await h.node('h').click();
		await p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true }).fill(text);
	};
	await edit('https://example.com/1');
	const dialog = p.getByTestId('unsaved-leave-dialog');
	await p.goBack();
	await p.waitForTimeout(400);
	h.check('Back asks', await dialog.isVisible(), p.url());
	await h.shot('back-asks');
	await dialog.getByRole('button', { name: /cancel/i }).click();
	h.check('Cancel stays', p.url().endsWith(id), p.url());
	await p.waitForTimeout(300);
	await p.goBack();
	await p.waitForTimeout(400);
	h.check('Back asks again', await dialog.isVisible(), p.url());
	await dialog.getByRole('button', { name: /without/i }).click();
	await p.waitForTimeout(700);
	h.log(`left to ${p.url()} history ${await p.evaluate(() => history.length)}`);
	await h.shot('left');
	h.check('nothing was stored', (await h.stored(id)).nodes[1].parameters.url === 'https://example.com/a');
	await p.goBack().catch(() => undefined);
	await p.waitForTimeout(700);
	h.log(`Back after leaving goes to ${p.url()}`);
	await h.open(id);
	await edit('https://example.com/2');
	await p.getByRole('link', { name: /^Executions/ }).first().click();
	await p.waitForTimeout(300);
	h.check('a link asks', await dialog.isVisible());
	await dialog.getByRole('button', { name: /^Save/ }).click();
	await p.waitForTimeout(900);
	h.check('saved and left', (await h.stored(id)).nodes[1].parameters.url === 'https://example.com/2' && !p.url().endsWith(id), p.url());
	await h.open(id);
	await edit('https://example.com/3');
	let asked = false;
	p.on('dialog', async (d) => { asked = d.type() === 'beforeunload'; await d.dismiss(); });
	await p.close({ runBeforeUnload: true });
	await new Promise((r) => setTimeout(r, 800));
	h.check('closing the tab asks', asked);
});

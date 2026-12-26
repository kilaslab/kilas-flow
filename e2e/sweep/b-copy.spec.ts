import { flow, n, scene, test, wire } from './hunt';

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

const A = flow('Source flow', [
	n('start', 'Manual Trigger', 'manual', 0, 0),
	n('set', 'Shape', 'set', 240, 0, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: { mode: 'expression', value: "{{ $('Manual Trigger').item.json.id }}" } }] } }),
	n('use', 'Use', 'set', 480, 0, { assignments: { assignments: [{ id: '1', name: 'y', type: 'string', value: { mode: 'expression', value: "{{ $('Shape').item.json.x }}-{{ $node['Shape'].json.x }}" } }] } }),
	n('note', 'Sticky Note', 'stickyNote', 0, 200, { content: 'note', width: 240, height: 160 })
], [wire('start', 'set'), wire('set', 'use')]);
const B = flow('Target flow', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Shape', 'noOp', 240, 0)], [wire('m', 's')]);

scene('copy-between-tabs', async (h) => {
	const [a, b] = [await h.make(A), await h.make(B)];
	const p = h.page;
	await h.open(a);
	const other = await p.context().newPage();
	h.watch(other, 'tab2 ');
	await h.open(b, other);
	await p.bringToFront();
	await h.clear();
	await p.keyboard.press('ControlOrMeta+a');
	await p.keyboard.press('ControlOrMeta+c');
	await p.waitForTimeout(300);
	h.log(`note: ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	await other.bringToFront();
	await h.clear(other);
	await other.keyboard.press('ControlOrMeta+v');
	await other.waitForTimeout(500);
	h.log(`note: ${await other.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	await h.shot('pasted', other);
	const selected = await h.canvas(other).locator('.svelte-flow__node.selected').count();
	h.check('the pasted nodes are selected', selected === 4, `${selected} selected`);
	const d = await h.save(b, other);
	h.log(d.nodes.map((x: any) => `${x.name} ${JSON.stringify(x.position)}`).join(' | '));
	h.check('six nodes and three wires', d.nodes.length === 6 && d.connections.length === 3, [d.nodes.length, d.connections.length]);
	const use = d.nodes.find((x: any) => x.name === 'Use');
	const shape = d.nodes.filter((x: any) => x.name.startsWith('Shape') && x.type === 'kilasflow.set')[0];
	h.check('references follow the copy', JSON.stringify(use?.parameters).includes(`$('${shape?.name}')`), [shape?.name, use?.parameters]);
	h.check('names are unique', new Set(d.nodes.map((x: any) => x.name)).size === d.nodes.length);
	// Delete what was pasted at once: only those must go.
	await other.keyboard.press('Delete');
	await other.waitForTimeout(200);
	const left = await h.save(b, other);
	h.check('Delete right after a paste removes the pasted nodes only', left.nodes.length === 2, left.nodes.map((x: any) => x.name));
	// Paste twice: the second must not lie on the first.
	await other.keyboard.press('ControlOrMeta+v');
	await other.waitForTimeout(300);
	await other.keyboard.press('ControlOrMeta+v');
	await other.waitForTimeout(400);
	const twice = await h.save(b, other);
	const places = twice.nodes.map((x: any) => JSON.stringify(x.position));
	h.check('two pastes do not lie on each other', new Set(places).size === places.length, places);
	await h.shot('twice', other);
});

scene('duplicate-cut-paste', async (h) => {
	const a = await h.make(A);
	const p = h.page;
	await h.open(a);
	await h.node('set').click();
	await h.node('set').focus();
	await p.keyboard.press('ControlOrMeta+d');
	await p.waitForTimeout(250);
	h.check('the duplicate is selected', (await h.canvas().locator('.svelte-flow__node.selected').count()) === 1 && !(await h.node('set').getAttribute('class'))!.includes('selected'));
	await h.shot('dup');
	await p.keyboard.press('Delete');
	await p.waitForTimeout(200);
	let d = await h.save(a);
	h.check('Delete after duplicate removes the copy', d.nodes.length === 4 && d.nodes.some((x: any) => x.id === 'set'), d.nodes.map((x: any) => x.name));
	await h.node('set').click();
	await h.node('set').focus();
	await p.keyboard.press('ControlOrMeta+x');
	await p.waitForTimeout(300);
	d = await h.save(a);
	h.log(`after cut: ${d.nodes.map((x: any) => x.name)} wires ${d.connections.map((c: any) => `${c.source.nodeId}>${c.target.nodeId}`)} note ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	await p.keyboard.press('ControlOrMeta+v');
	await p.waitForTimeout(300);
	d = await h.save(a);
	h.log(`after paste: ${d.nodes.map((x: any) => x.name)} wires ${d.connections.map((c: any) => `${c.source.nodeId}>${c.target.nodeId}`)}`);
	await h.shot('cutpaste');
	for (let i = 0; i < 2; i += 1) await p.getByTestId('undo-toolbar').click();
	d = await h.save(a);
	h.check('undo of cut and paste', d.nodes.length === 4 && d.connections.length === 2, [d.nodes.map((x: any) => x.name), d.connections.length]);
	// Copy with text selected in a panel must copy the text, not the node.
	await h.node('use').click();
	const box = p.getByRole('region', { name: 'Use properties' }).getByRole('combobox').first();
	await p.evaluate(() => navigator.clipboard.writeText('before'));
	const title = p.getByRole('region', { name: 'Use properties' }).locator('h2,h3').first();
	await title.click({ clickCount: 3 }).catch(() => undefined);
	await p.keyboard.press('ControlOrMeta+c');
	await p.waitForTimeout(200);
	h.log(`copy with panel text selected: ${(await p.evaluate(() => navigator.clipboard.readText())).slice(0, 80)} (selection "${await p.evaluate(() => String(getSelection()))}") ${await box.count()}`);
});

scene('paste-odd-things', async (h) => {
	const a = await h.make(B);
	const p = h.page;
	await h.open(a);
	const paste = async (what: string, text: string) => {
		await h.clear();
		await p.evaluate((t) => navigator.clipboard.writeText(t), text);
		await p.keyboard.press('ControlOrMeta+v');
		await p.waitForTimeout(600);
		const d = await h.save(a);
		h.log(`${what}: nodes ${d.nodes.length} note "${(await p.getByTestId('canvas-notes').textContent().catch(() => '') ?? '').trim().slice(0, 200)}" alerts "${(await p.getByRole('alert').allTextContents()).join('|').slice(0, 200)}"`);
		await h.shot(what.replace(/\W+/g, '-'));
	};
	await paste('plain text', 'hello');
	await paste('empty object', '{}');
	await paste('empty nodes', '{"nodes":[],"connections":{}}');
	await paste('array', '[1,2,3]');
	await paste('n8n one node', JSON.stringify({ nodes: [{ id: 'x', name: 'Shape', type: 'n8n-nodes-base.noOp', typeVersion: 1, position: [0, 0], parameters: {} }], connections: {} }));
	await paste('n8n two same names', JSON.stringify({ nodes: [{ id: 'x', name: 'Same', type: 'n8n-nodes-base.noOp', typeVersion: 1, position: [0, 0], parameters: {} }, { id: 'y', name: 'Same', type: 'n8n-nodes-base.noOp', typeVersion: 1, position: [200, 0], parameters: {} }], connections: { Same: { main: [[{ node: 'Same', type: 'main', index: 0 }]] } } }));
	await paste('n8n broken nodes', JSON.stringify({ nodes: [{ name: 'NoType' }, null, 5], connections: null }));
	await paste('n8n no positions', JSON.stringify({ nodes: [{ id: 'x', name: 'NP', type: 'n8n-nodes-base.set', typeVersion: 3.4, parameters: {} }], connections: {} }));
	const exported = await (await fetch(`${h.base}/api/v1/workflows/${await h.make(A)}/export?format=n8n`)).json();
	await paste('own n8n export', JSON.stringify(exported.workflow ?? exported));
	const native = await h.stored(await h.make({ ...A, name: 'Source 2' }));
	await paste('own document', JSON.stringify(native));
});

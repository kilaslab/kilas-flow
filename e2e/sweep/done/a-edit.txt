import { flow, n, scene, wire } from './hunt';

const rule = (key: string, left: string) => ({ conditions: { combinator: 'and', conditions: [{ leftValue: left, rightValue: 'x', operator: { type: 'string', operation: 'equals' } }] }, renameOutput: true, outputKey: key });
const DOC = (name: string) =>
	flow(
		name,
		[
			n('start', 'Manual Trigger', 'manual', 0, 0),
			n('http', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url: 'https://example.com/a' }),
			n('route', 'Route', 'switch', 480, 0, { rules: { values: [rule('Gold', 'g'), rule('Silver', 's'), rule('Bronze', 'b')] } }),
			n('a', 'Alpha', 'set', 800, -200, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: { mode: 'expression', value: "{{ $('Call API').item.json.id }} {{ $json.a }}" } }] } }),
			n('b', 'Beta', 'noOp', 800, 0),
			n('c', 'Gamma', 'noOp', 800, 200),
			n('note', 'Sticky Note', 'stickyNote', 0, 260, { content: 'hello', width: 240, height: 160 })
		],
		[wire('start', 'http'), wire('http', 'route'), wire('route', 'a', '0'), wire('route', 'b', '1'), wire('route', 'c', '2')]
	);

scene('undo-every-edit', async (h) => {
	const id = await h.make(DOC('Undo every edit'));
	await h.open(id);
	const p = h.page;
	const panel = (name: string) => p.getByRole('region', { name: `${name} properties` });
	await h.shot('start');
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'typing in a url', async () => {
		await h.node('http').click();
		await panel('Call API').getByRole('textbox', { name: 'URL', exact: true }).click();
		await p.keyboard.press('End');
		await p.keyboard.type('/more', { delay: 40 });
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'moving a node', async () => {
		const at = await h.centre(h.node('b').locator('.kf-node-tile'));
		await h.drag(at, { x: at.x + 40, y: at.y + 70 });
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'moving with arrow keys', async () => {
		await h.node('b').click();
		await h.node('b').focus();
		for (let i = 0; i < 4; i += 1) await p.keyboard.press('Shift+ArrowDown');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'delete a wired node', async () => {
		await h.node('http').click();
		await h.node('http').focus();
		await p.keyboard.press('Delete');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'delete the switch', async () => {
		await h.node('route').click();
		await h.node('route').focus();
		await p.keyboard.press('Backspace');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'rename a node used by an expression', async () => {
		await h.node('http').click();
		await h.node('http').focus();
		await p.keyboard.press('F2');
		await p.locator('#node-rename-input').fill('Fetch it');
		await p.keyboard.press('Enter');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'tidy up', () => p.getByTestId('tidy-up').click());
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'sticky text', async () => {
		await h.node('note').getByTestId('sticky-note').dblclick();
		await p.getByTestId('sticky-note-field').fill('# changed\n\n- one');
		await h.clear();
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'add sticky', async () => {
		await h.clear();
		await p.keyboard.press('Shift+S');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'disable', async () => {
		await h.node('b').click();
		await h.node('b').focus();
		await p.keyboard.press('d');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'remove first switch rule', async () => {
		await h.node('route').click();
		await panel('Route').locator('[data-field="rules"] [data-remove-row]').first().click();
	});
	await h.shot('after-rule');
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'add switch rule', async () => {
		await h.node('route').click();
		await panel('Route').locator('[data-field="rules"]').getByRole('button', { name: /^Add / }).last().click();
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'duplicate', async () => {
		await h.node('b').click();
		await h.node('b').focus();
		await p.keyboard.press('ControlOrMeta+d');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'select all and delete', async () => {
		await h.clear();
		await p.keyboard.press('ControlOrMeta+a');
		await p.waitForTimeout(200);
		await p.keyboard.press('Delete');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'workflow name', async () => {
		await p.getByTestId('workflow-title').click();
		await p.getByTestId('workflow-title-input').fill('Another name');
		await p.keyboard.press('Enter');
	});
	await h.shot('end');
});

scene('box-select-then-arrows-and-drag', async (h) => {
	const id = await h.make(DOC('Box select'));
	await h.open(id);
	const p = h.page;
	const box = async () => {
		const a = (await h.node('b').boundingBox())!;
		const c = (await h.node('c').boundingBox())!;
		await p.keyboard.down('Shift');
		await h.drag({ x: a.x - 25, y: a.y - 12 }, { x: c.x + c.width + 30, y: c.y + c.height + 10 });
		await p.keyboard.up('Shift');
		await p.waitForTimeout(200);
	};
	const before = await h.save(id);
	await box();
	await h.shot('boxed');
	const y0 = (await h.node('b').boundingBox())!.y;
	for (let i = 0; i < 5; i += 1) await p.keyboard.press('Shift+ArrowDown');
	await p.waitForTimeout(200);
	const y1 = (await h.node('b').boundingBox())!.y;
	h.log(`moved on screen by ${y1 - y0}`);
	const enabled = await p.getByTestId('toolbar-save').isEnabled();
	const after = await h.save(id);
	h.check('arrow keys on a box selection are saved', y1 === y0 || after.nodes[4].position.y !== before.nodes[4].position.y, { screen: y1 - y0, enabled, before: before.nodes[4].position, after: after.nodes[4].position });
	await h.shot('arrows');
	await h.clear();
	await box();
	const at = await h.centre(p.locator('.svelte-flow__selection-wrapper'));
	await h.drag(at, { x: at.x - 60, y: at.y + 60 });
	await p.waitForTimeout(200);
	const dragged = await h.save(id);
	h.check('dragging the selection box is saved', dragged.nodes[4].position.x !== after.nodes[4].position.x, [after.nodes[4].position, dragged.nodes[4].position]);
	await p.keyboard.press('Delete');
	await p.waitForTimeout(200);
	const gone = await h.save(id);
	h.check('delete on a box selection', gone.nodes.length === before.nodes.length - 2, gone.nodes.map((x: any) => x.name));
	await p.getByTestId('undo-toolbar').click();
	await p.waitForTimeout(150);
	const back = await h.save(id);
	h.check('undo brings both back', back.nodes.length === before.nodes.length, back.nodes.map((x: any) => x.name));
});

scene('undo-in-fields', async (h) => {
	const id = await h.make(DOC('Undo in fields'));
	await h.open(id);
	const p = h.page;
	await h.node('http').click();
	const url = p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true });
	await url.click();
	await p.keyboard.press('End');
	await p.keyboard.type('/one', { delay: 30 });
	await p.waitForTimeout(900);
	await p.keyboard.type('/two', { delay: 30 });
	await p.keyboard.press('ControlOrMeta+z');
	await p.waitForTimeout(150);
	const shown = await url.inputValue();
	const saved = (await h.save(id)).nodes[1].parameters.url;
	h.check('browser undo in a field and the document agree', shown === saved, { shown, saved });
	await h.clear();
	for (let i = 0; i < 8 && (await p.getByTestId('undo-toolbar').isEnabled()); i += 1) await p.getByTestId('undo-toolbar').click();
	const url0 = (await h.save(id)).nodes[1].parameters.url;
	h.check('toolbar undo to the start', url0 === 'https://example.com/a', url0);
	// Undo with the panel open: the field must follow.
	await h.node('http').click();
	await url.fill('https://example.com/zzz');
	await p.waitForTimeout(100);
	await p.getByTestId('undo-toolbar').click();
	await p.waitForTimeout(200);
	h.check('open field follows undo', (await url.inputValue()) === 'https://example.com/a', await url.inputValue());
	await p.getByTestId('redo-toolbar').click();
	await p.waitForTimeout(200);
	h.check('open field follows redo', (await url.inputValue()) === 'https://example.com/zzz', await url.inputValue());
	// Undo right after typing, then type again at once.
	await url.click();
	await p.keyboard.type('Q');
	await p.getByTestId('undo-toolbar').click();
	await url.click();
	await p.keyboard.press('End');
	await p.keyboard.type('W');
	await p.waitForTimeout(100);
	h.log(`after quick undo and typing: ${await url.inputValue()} saved ${(await h.save(id)).nodes[1].parameters.url}`);
	await h.shot('end');
});

scene('json-code-and-list-undo', async (h) => {
	const id = await h.make(
		flow('Fields undo', [
			n('start', 'Manual Trigger', 'manual', 0, 0),
			n('code', 'Code', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: 'return items' }),
			n('set', 'Shape', 'set', 480, 0, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: 'v' }, { id: '2', name: 'y', type: 'number', value: 3 }] } }),
			n('if', 'Check', 'if', 720, 0, { conditions: { combinator: 'and', conditions: [{ leftValue: 'a', rightValue: 'b', operator: { type: 'string', operation: 'equals' } }] } })
		], [wire('start', 'code'), wire('code', 'set'), wire('set', 'if')])
	);
	await h.open(id);
	const p = h.page;
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'code', async () => {
		await h.node('code').click();
		await p.locator('.cm-content').first().click();
		await p.keyboard.press('ControlOrMeta+End');
		await p.keyboard.type(' // more');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'set value', async () => {
		await h.node('set').click();
		const panel = p.getByRole('region', { name: 'Shape properties' });
		await panel.getByRole('textbox').nth(1).fill('changed');
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'set type', async () => {
		await h.node('set').click();
		const panel = p.getByRole('region', { name: 'Shape properties' });
		await panel.getByRole('combobox', { name: /field type/ }).first().click();
		await p.getByRole('option', { name: 'Boolean', exact: true }).click();
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'remove set row', async () => {
		await h.node('set').click();
		const panel = p.getByRole('region', { name: 'Shape properties' });
		await panel.getByRole('button', { name: /^Remove/ }).first().click();
	});
	await p.keyboard.press('Escape');
	await h.clear();
	await p.keyboard.press('1');
	await p.waitForTimeout(250);
	await h.undoable(id, 'if operator', async () => {
		await h.node('if').click();
		const panel = p.getByRole('region', { name: 'Check properties' });
		await panel.getByRole('combobox', { name: /operator/i }).first().click();
		await p.getByRole('option').nth(3).click();
	});
	await h.shot('end');
});

scene('names', async (h) => {
	const doc = DOC('Names');
	const id = await h.make(doc);
	await h.open(id);
	const p = h.page;
	const rename = async (node: string, name: string) => {
		await h.node(node).click();
		await h.node(node).focus();
		await p.keyboard.press('F2');
		await p.locator('#node-rename-input').fill(name);
		await p.keyboard.press('Enter');
		await p.waitForTimeout(200);
		const d = await h.save(id);
		const now = d.nodes.find((x: any) => x.id === node).name;
		h.log(`rename ${node} to ${JSON.stringify(name.slice(0, 60))} gives ${JSON.stringify(now.slice(0, 80))} (${now.length}); note: ${(await p.getByTestId('canvas-notes').textContent().catch(() => ''))?.trim().slice(0, 120)}; reference: ${JSON.stringify(d.nodes[3].parameters.assignments.assignments[0].value.value).slice(0, 160)}`);
		return now;
	};
	h.check('empty name keeps the old one', (await rename('http', '')) === 'Call API');
	await h.shot('empty');
	h.check('spaces keep the old one', (await rename('http', '   ')) === 'Call API' );
	await rename('http', "It's \"quoted\" \\ back`tick` ${x} }}");
	await h.shot('quotes');
	await rename('http', '🚀 emoji 👩‍👩‍👧');
	await rename('http', 'اسم عربي');
	await rename('http', 'x'.repeat(400));
	await h.shot('long');
	await rename('http', 'Beta');
	await rename('http', 'beta ');
	await rename('http', 'constructor');
	await rename('http', '__proto__');
	await rename('http', 'Call API');
	for (const name of ['', '   ', 'y'.repeat(300), '🚀 «Üñî»', '<b>x</b>']) {
		await p.getByTestId('workflow-title').click();
		await p.getByTestId('workflow-title-input').fill(name);
		await p.keyboard.press('Enter');
		await p.waitForTimeout(150);
		h.log(`title ${JSON.stringify(name.slice(0, 30))}: ${await p.getByTestId('workflow-title').textContent().catch(() => 'still editing')} alert=${(await p.getByRole('alert').allTextContents()).join('|')}`);
		await h.shot('title');
		if (await p.getByTestId('workflow-title-input').count()) await p.keyboard.press('Escape');
		const d = await h.save(id);
		h.log(`   stored ${JSON.stringify(d.name?.slice(0, 40))} ${d.name?.length}`);
	}
});

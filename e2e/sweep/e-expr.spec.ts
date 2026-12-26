import type { Locator } from '@playwright/test';

import { flow, n, scene, test, wire, type Hunt } from './hunt';

test.use({ launchOptions: { ignoreDefaultArgs: ['--hide-scrollbars'], args: ['--disable-lcd-text'] } });

const expression = (value: string) => ({ mode: 'expression', value });
const TEXTS: Record<string, string> = {
	arabic: "مرحبا {{ $json.name }} كيف حالك؟ {{ $json.city }} شكرا",
	hebrew: 'שלום {{ $json.name }}!',
	emoji: '👩‍👩‍👧‍👦 {{ $json.a }} 🇮🇩 é ✔️ {{ $json.b }}',
	cjk: '你好 {{ $json.名前 }} こんにちは',
	tabs: 'a\tb\t{{ $json.a }}\tc',
	spaces: 'a          {{    $json.a    }}          b',
	long: `{{ $json.${'x'.repeat(300)} }} tail`,
	urls: 'https://example.com/a/b/c?d={{ $json.id }}&e=ffffffffffffffffffffffffffffffffffffffffffff-ggggggggggggggg',
	lines: Array.from({ length: 40 }, (_, i) => `${i} {{ $json.items[${i}].name }} 😀`).join('\n'),
	crlf: 'one\r\n{{ $json.a }}\r\ntwo',
	zero: 'zero\u200Bwidth\u00A0nbsp {{ $json.a }} \u00AD soft'
};

async function stray(h: Hunt, box: Locator): Promise<{ ink: number; stray: number }> {
	const shoot = async (css: string) => {
		const style = await h.page.addStyleTag({ content: `*{caret-color:transparent!important;outline:none!important} ${css}` });
		const picture = await box.screenshot({ animations: 'disabled' });
		await style.evaluate((e) => (e as HTMLElement).remove());
		return picture.toString('base64');
	};
	const own = await shoot('[data-template-colours]{visibility:hidden!important} textarea,input{color:#000!important;background:#fff!important}');
	const copy = await shoot('textarea,input{color:transparent!important;background:#fff!important} [data-template-colours],[data-template-colours] *{color:#000!important}');
	return h.page.evaluate(async ([a, b]) => {
		const read = async (d: string) => {
			const bitmap = await createImageBitmap(new Blob([Uint8Array.from(atob(d), (c) => c.charCodeAt(0))], { type: 'image/png' }));
			const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
			const x = canvas.getContext('2d')!;
			x.drawImage(bitmap, 0, 0);
			return x.getImageData(0, 0, bitmap.width, bitmap.height).data;
		};
		const [x, y] = [await read(a), await read(b)];
		let ink = 0;
		let off = 0;
		for (let i = 0; i < x.length; i += 4) {
			if (x[i] < 128) ink += 1;
			if (Math.abs(x[i] - y[i]) > 64) off += 1;
		}
		return { ink, stray: off };
	}, [own, copy] as const);
}

for (const zoom of [1, 0.8, 1.25])
	scene(`expression-copy-zoom-${zoom}`, async (h) => {
		const nodes = Object.entries(TEXTS).map(([key, text], i) => n(key, key, 'emailSend', 240, i * 140, { operation: 'send', emailFormat: 'text', subject: expression(text.replace(/[\r\n]+/g, ' ')), text: expression(text) }));
		const id = await h.make(flow('Expr', [n('m', 'Manual Trigger', 'manual', 0, 0), ...nodes], []));
		await h.open(id);
		await h.page.addStyleTag({ content: '*,*::before,*::after{transition:none!important;animation:none!important}' });
		if (zoom !== 1) await h.page.evaluate((z) => ((document.documentElement.style as any).zoom = String(z)), zoom);
		await h.page.waitForTimeout(300);
		for (const key of Object.keys(TEXTS)) {
			await h.step(key, async () => {
				await h.page.keyboard.press('Escape');
				await h.page.keyboard.press('1');
				await h.page.waitForTimeout(250);
				await h.node(key).click({ position: { x: 20, y: 20 }, timeout: 4000 });
				const panel = h.page.getByRole('region', { name: `${key} properties` });
				for (const field of ['Subject', 'Text']) {
					const box = panel.getByRole('combobox', { name: field, exact: true });
					await box.scrollIntoViewIfNeeded();
					let r = await stray(h, box);
					h.check(`${key} ${field} lies on the text`, r.stray < 12, r);
					if (r.stray >= 12) await h.shot(`${key}-${field}`, box);
					await box.press('ControlOrMeta+End');
					r = await stray(h, box);
					h.check(`${key} ${field} at the end`, r.stray < 12, r);
					if (r.stray >= 12) await h.shot(`${key}-${field}-end`, box);
				}
			});
		}
		await h.shot('last');
	});

scene('expression-typing-and-suggestions', async (h) => {
	const id = await h.make(flow('Expr typing', [
		n('m', 'Manual Trigger', 'manual', 0, 0),
		n('code', 'Make rows', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: "return [{json:{name:'Rina',nested:{a:{b:1}},'with space':2,'dash-ed':3,list:[{x:1}],'اسم':4}}]" }),
		n('mail', 'Mail', 'emailSend', 480, 0, { operation: 'send', emailFormat: 'text', subject: '', text: '' })
	], [wire('m', 'code'), wire('code', 'mail')]));
	const p = h.page;
	await h.open(id);
	await h.node('code').click();
	await p.keyboard.press('Escape');
	await h.node('mail').click();
	const panel = p.getByRole('region', { name: 'Mail properties' });
	const subject = panel.getByRole('textbox', { name: 'Subject', exact: true }).or(panel.getByRole('combobox', { name: 'Subject', exact: true }));
	await subject.click();
	await p.keyboard.type('Hi {{ $json.', { delay: 25 });
	await p.waitForTimeout(200);
	await h.shot('suggest');
	h.log(`value ${await subject.inputValue()}`);
	await p.keyboard.type('name }} and {{ $json.nested.a.b + 1 }}!', { delay: 25 });
	h.check('typed whole expressions read as typed', (await subject.inputValue()).replace(/\s+/g, '') === 'Hi{{$json.name}}and{{$json.nested.a.b+1}}!', await subject.inputValue());
	await p.keyboard.press('ControlOrMeta+a');
	await p.keyboard.press('Backspace');
	h.log(`emptied "${await subject.inputValue()}" ${await subject.getAttribute('role')}`);
	await p.keyboard.type('plain text', { delay: 20 });
	h.log(`after emptying, plain typing: ${JSON.stringify((await h.save(id)).nodes[2].parameters.subject)}`);
	// Paste with line breaks into a one-line box.
	await subject.fill('');
	await p.evaluate(() => {
		const data = new DataTransfer();
		data.setData('text/plain', 'line one\nline {{ $json.name }}\nthree');
		document.activeElement!.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
		document.execCommand('insertText', false, 'line one\nline {{ $json.name }}\nthree');
	});
	h.log(`pasted lines: ${JSON.stringify((await h.save(id)).nodes[2].parameters.subject)}`);
	await h.shot('pasted-lines');
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(2000);
	await h.node('mail').click();
	await subject.fill('{{ $json.');
	await subject.press('End');
	await p.waitForTimeout(300);
	await h.shot('suggest-after-run');
	h.log(`options: ${(await p.getByRole('option').allTextContents()).map((t) => t.trim()).join(' | ')}`);
	await h.node('mail').dblclick();
	await p.waitForTimeout(500);
	await h.shot('node-view');
	const view = p.getByTestId('node-view');
	const target = view.getByRole('combobox', { name: 'Subject', exact: true });
	await target.fill('Dear ');
	const field = view.locator('[data-schema-field="name"], [data-schema-field*="with space"]').first();
	h.log(`schema fields: ${await view.locator('[data-schema-field]').evaluateAll((e) => e.map((x) => (x as HTMLElement).title))}`);
	if (await field.count()) await field.dragTo(target).catch((e) => h.log(String(e).slice(0, 100)));
	await p.waitForTimeout(200);
	h.log(`after dropping a field: ${await target.inputValue()}`);
	await p.keyboard.press('ControlOrMeta+z');
	await p.waitForTimeout(200);
	h.log(`after undo: ${await target.inputValue()}`);
	await h.shot('dropped');
});

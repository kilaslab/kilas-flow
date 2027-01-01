import { generateKeyPairSync } from 'node:crypto';

import { expect } from '@playwright/test';

import { APP, canvas, expr, fields, fit, flow, node, ORDERS, test, tile, wire } from '../docs-pictures/kit';
import { cut, note, outline, picture } from './lab';

const WIDTHS = [1040, 1440];
const start = node('start', 'Manual Trigger', 'manual', 0, 0);
const load = node('load', 'Load orders', 'jsCode', 240, 0, { jsCode: `return ${JSON.stringify(ORDERS.map((json) => ({ json })))};` });
const say = node('say', 'Write message', 'set', 480, 0, { include: 'all', ...fields(['text', 'string', expr('{{ $json.customer }} ordered {{ $json.item }}')]) });

test('1 node view', async ({ app, page }) => {
	for (const width of WIDTHS) {
		await page.setViewportSize({ width, height: 700 });
		const id = await app.open(flow('Orders', [start, load, say], [wire('start', 'load'), wire('load', 'say')]));
		await tile(page, 'say').dblclick();
		const view = page.getByTestId('node-view');
		await view.getByTestId('node-view-run-step-input').click();
		await expect(view.locator('[data-node-view-column="out"]')).toContainText('Warung Sari', { timeout: 20_000 });
		for (const mode of ['Table', 'JSON']) {
			for (const side of ['in', 'out']) await view.locator(`[data-node-view-column="${side}"]`).getByRole('radio', { name: mode }).click();
			await picture(page, `1-node-view-${mode.toLowerCase()}-${width}`);
			const at = await view.evaluate((one) => ({ scrolled: one.scrollLeft, tooWide: one.scrollWidth - one.clientWidth, columns: [...one.querySelectorAll('[data-node-view-column]')].map((column) => `${Math.round(column.getBoundingClientRect().left - one.getBoundingClientRect().left)}+${column.clientWidth} tooWide ${column.scrollWidth - column.clientWidth}`), header: [...one.querySelectorAll('[data-run-pane] > header')].map((header) => header.clientHeight) }));
			await note(`VIEW ${mode} ${width}: ${JSON.stringify(at)}`);
		}
		await note(`node view ${width}: ${JSON.stringify(await view.evaluate((one) => ({ scrolled: one.scrollLeft, wide: one.scrollWidth, box: one.clientWidth })))} ${id}`);
	}
});

test('2 waiting runs', async ({ app, page }) => {
	const kinds: Record<string, Record<string, unknown>> = {
		form: { resume: 'form', formTitle: 'Pick a date', formFields: { values: [{ fieldLabel: 'Date', fieldType: 'date', requiredField: true }] } },
		'form-limit': { resume: 'form', formTitle: 'Pick a date', limitWaitTime: true, limitAmount: 2, formFields: { values: [{ fieldLabel: 'Date', fieldType: 'date' }] } },
		approval: { resume: 'form' },
		webhook: { resume: 'webhook' },
		timer: { resume: 'timeInterval', amount: 2, unit: 'hours' }
	};
	for (const [kind, parameters] of Object.entries(kinds)) {
		const { id } = await app.create(flow('Ask for a date', [start, node('wait', 'Wait', 'wait', 240, 0, parameters)], [wire('start', 'wait')]));
		const run = await app.run(id, ['waiting']);
		for (const width of kind === 'form' ? WIDTHS : [1040]) {
			await page.setViewportSize({ width, height: 760 });
			await page.goto(`${APP}/executions/${run}`);
			await expect(page.getByRole('button', { name: 'Stop waiting run' })).toBeVisible();
			await picture(page, `2-run-${kind}-${width}`);
			const box = page.getByRole('button', { name: 'Stop waiting run' }).locator('xpath=ancestor::div[contains(@class,"rounded-xl")][1]');
			await note(`RUN ${kind} ${width}: ${(await box.innerText()).replace(/\s*\n\s*/g, ' / ')} :: links ${JSON.stringify(await box.getByRole('link').evaluateAll((all) => all.map((one) => (one as HTMLAnchorElement).href)))}`);
		}
	}
	// The same form wait, run from the editor.
	await page.setViewportSize({ width: 1040, height: 760 });
	await app.open(flow('Ask for a date', [start, node('wait', 'Wait', 'wait', 240, 0, kinds.form)], [wire('start', 'wait')]));
	await page.getByTestId('canvas-execute').click();
	await page.waitForTimeout(4000);
	await picture(page, '2-editor-form-1040');
	await note(`EDITOR note: ${(await page.getByTestId('canvas-notes').innerText().catch(() => 'none')).replace(/\s*\n\s*/g, ' / ')}`);
	await note(`EDITOR form wait: ${(await page.getByTestId('run-question').innerText().catch(() => 'nothing says how to answer')).replace(/\n/g, ' / ')}`);
});

test('3 slots', async ({ app, page }) => {
	const hubs = [
		node('openai', 'Write a reply', 'openAi', 260, 0, { resource: 'text', operation: 'message', modelId: 'gpt-4o-mini' }),
		node('store', 'Simple Vector Store', 'vectorStore', 600, 0, { mode: 'insert' }),
		node('agent', 'AI Agent', 'agent', 940, 0),
		node('sum', 'Summarization Chain', 'chainSummarization', 260, 260, {}, { typeVersion: 2 }),
		node('look', 'Look up products', 'vectorStore', 600, 260, { mode: 'retrieve-as-tool' }),
		node('classify', 'Text Classifier', 'textClassifier', 940, 260, { categories: { categories: [{ category: 'Paid' }, { category: 'Open' }] } })
	];
	for (const width of WIDTHS) {
		await page.setViewportSize({ width, height: 760 });
		await app.open(flow('Slots', [start, ...hubs], [wire('start', 'openai')]));
		await fit(page);
		await picture(page, `3-slots-${width}`, canvas(page));
		await note(`SLOTS ${width}: ${JSON.stringify(await page.locator('[data-attachment-label]').evaluateAll((all) => all.map((one) => `${one.textContent} ${one.scrollWidth}/${one.clientWidth}`)))}`);
		await note(`TILES ${width}: ${JSON.stringify(await page.locator('.kf-node-tile').evaluateAll((all) => all.map((one) => `${(one as HTMLElement).innerText.replace(/\n/g, ' / ')} ${(one as HTMLElement).offsetWidth}x${(one as HTMLElement).offsetHeight}`)))}`);
	}
	const id = await app.open(flow('One', [start, node('openai', 'Write a reply', 'openAi', 260, 0, { resource: 'text', operation: 'message' }, { settings: { onError: 'continueRegularOutput' } }), node('store', 'Simple Vector Store', 'vectorStore', 600, 0, { mode: 'insert' })], [wire('start', 'openai')]));
	await fit(page);
	await picture(page, '3-slots-close', canvas(page));
	const run = await app.run(id).catch(() => '');
	if (run) {
		await page.goto(`${APP}/executions/${run}`);
		await page.waitForTimeout(1500);
		await picture(page, '3-slots-replay');
	}
});

test('4 and 5 service account', async ({ app, page }) => {
	const email = 'sheets@kopikilas-sample.iam.gserviceaccount.com';
	const key = generateKeyPairSync('rsa', { modulusLength: 2048, privateKeyEncoding: { type: 'pkcs8', format: 'pem' }, publicKeyEncoding: { type: 'spki', format: 'pem' } }).privateKey;
	const pasted = JSON.stringify({ type: 'service_account', project_id: 'kopikilas-sample', private_key: key, client_email: email }, null, 2);
	for (const width of WIDTHS) {
		await page.setViewportSize({ width, height: 1000 });
		await page.goto(`${APP}/credentials`);
		await page.getByRole('button', { name: 'New credential' }).first().click();
		const dialog = page.getByRole('dialog');
		const pick = async (type: string) => {
			await dialog.getByRole('combobox', { name: 'Type', exact: true }).fill(type);
			await page.getByRole('option', { name: type }).first().click();
		};
		await pick('Google Service Account');
		await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(`Robot ${width}`);
		await picture(page, `4-empty-${width}`);
		await dialog.getByLabel('Private key').fill(pasted);
		await picture(page, `4-pasted-${width}`);
		const box = dialog.getByLabel('Private key');
		await note(`KEY ${width}: drawn as ${await box.evaluate((one) => getComputedStyle(one).getPropertyValue('-webkit-text-security'))}, ${(await box.inputValue()) === pasted ? 'whole' : 'changed'}, box ${(await box.boundingBox())!.height}px, email "${await dialog.getByLabel('Service account email').inputValue()}"`);
		for (const line of await outline(dialog)) await note(`CREDENTIAL ${width}: ${line.replace(/holds \{.*/, 'holds the file')}`);
		for (const line of await cut(dialog)) await note(`CUT dialog ${width}: ${line}`);
		await dialog.getByRole('button', { name: 'Save credential' }).click();
		await page.waitForTimeout(1200);
		await picture(page, `4-saved-${width}`);
		await note(`service account ${width}: ${(await dialog.locator('[data-field-error]').allInnerTexts().catch(() => [])).join(' | ')} ${(await dialog.isVisible()) ? 'not saved' : 'saved'}`);
	}
	await page.goto(`${APP}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).first().click();
	const dialog = page.getByRole('dialog');
	await dialog.getByRole('combobox', { name: 'Type', exact: true }).fill('JWT Auth');
	await page.getByRole('option', { name: 'JWT Auth' }).first().click();
	await dialog.locator('[data-credential-field="keyType"]').getByRole('combobox').click();
	await page.getByRole('option', { name: /PEM/ }).click();
	const secret = dialog.getByLabel('Private key');
	await secret.focus();
	await page.evaluate((text) => {
		const data = new DataTransfer();
		data.setData('text/plain', text);
		const box = document.activeElement as HTMLInputElement;
		box.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
		document.execCommand('insertText', false, text);
	}, key);
	await note(`JWT private key keeps its line breaks: ${(await secret.inputValue()).split('\n').length} lines of ${key.split('\n').length}`);
	await picture(page, '5-jwt-pem', dialog);
});

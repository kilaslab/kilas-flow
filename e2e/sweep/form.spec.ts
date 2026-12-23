import type { Page } from '@playwright/test';

import { doc, FIELDS, form, link, node, publicServer, publish, runs, text, waiting, api } from './hosted';
import { audit, prepare, shot, tabOrder, test, write } from './lib';

const LONG = 'Nama lengkap sesuai KTP atau paspor, termasuk gelar jika ada, supaya kami dapat menyiapkan dokumen perjanjian tanpa revisi';

async function fill(page: Page): Promise<void> {
	await page.getByLabel('Full name').fill('Ayu Lestari');
	await page.getByLabel(/^Email/).first().fill('ayu@example.com');
	await page.getByLabel(/^City/).selectOption('Bandung');
	await page.getByLabel('WhatsApp').check();
}

for (const [scheme, width] of [['light', 1280], ['dark', 1280], ['light', 390], ['dark', 390]] as const) {
	test(`form all fields ${scheme} ${width}`, async ({ page, server }) => {
		const errors = await prepare(page, { width, height: width === 390 ? 844 : 900 });
		await page.emulateMedia({ colorScheme: scheme });
		const { url, id } = await publish(server.baseURL, form('Project request', { formDescription: 'Tell us about the work and we answer within one working day.', formFields: { values: FIELDS } }), 'form');
		await page.goto(url);
		const name = `form/all-${scheme}-${width}`;
		await shot(page, name, { fullPage: true, png: scheme === 'light' });
		const result: Record<string, unknown> = { audit: await audit(page), title: await page.title() };
		if (width === 1280 && scheme === 'light') result.tabs = await tabOrder(page, 22);
		// Required fields the browser checks.
		await page.getByRole('button', { name: 'Submit' }).click();
		await shot(page, `${name}-invalid`);
		// A decimal in a number box, and no day ticked.
		await fill(page);
		await page.getByLabel(/^Budget/).fill('2.5');
		result.decimal = await page.getByLabel(/^Budget/).evaluate((e: HTMLInputElement) => `${e.checkValidity()} ${e.validationMessage}`);
		await page.getByRole('button', { name: 'Submit' }).click();
		await page.waitForTimeout(800);
		await shot(page, `${name}-decimal`, { fullPage: true });
		await page.getByLabel(/^Budget/).fill('2').catch(() => undefined);
		if (await page.getByRole('button', { name: 'Submit' }).count()) await page.getByRole('button', { name: 'Submit' }).click();
		await page.waitForTimeout(800);
		result.afterNoDay = await text(page);
		await shot(page, `${name}-noday`, { fullPage: true, png: scheme === 'light' });
		if (!(await page.getByLabel('Full name').count())) await page.goBack().catch(() => undefined);
		await page.waitForTimeout(400);
		result.backKeepsName = await page.getByLabel('Full name').inputValue().catch(() => 'gone');
		if (await page.getByLabel('Full name').count()) {
			await fill(page);
			await page.getByLabel(/^Budget/).fill('2');
			await page.getByLabel('Monday').check();
			await page.getByLabel(/^Attachment/).setInputFiles({ name: 'brief.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') });
			await shot(page, `${name}-filled`, { fullPage: true });
			await page.getByRole('button', { name: 'Submit' }).click();
			await page.waitForTimeout(1000);
			result.after = await text(page);
			await shot(page, `${name}-done`, { png: scheme === 'light' });
			result.doneAudit = await audit(page);
		}
		result.runs = await runs(server.baseURL, id);
		write(name, { errors, ...result });
	});
}

test('form long Indonesian phone', async ({ page, server }) => {
	await prepare(page, { width: 390, height: 844, locale: 'id' });
	await page.setExtraHTTPHeaders({ 'accept-language': 'id-ID,id;q=0.9' });
	await page.emulateMedia({ colorScheme: 'light' });
	const { url } = await publish(
		server.baseURL,
		form('Formulir Pendaftaran Pelatihan Pengelolaan Keuangan Usaha Kecil', {
			formDescription: 'Baris pertama penjelasan.\n\nBaris kedua setelah jeda.\nhttps://contoh.example/halaman-yang-sangat-panjang-sekali-tanpa-spasi-sama-sekali-untuk-diuji',
			formFields: {
				values: [
					{ fieldLabel: LONG, fieldType: 'text', requiredField: true },
					{ fieldLabel: 'Pilihan', fieldType: 'radio', fieldOptions: { values: [{ option: `Saya setuju. ${LONG}` }, { option: 'Tidak' }] } },
					{ fieldLabel: 'Kota', fieldType: 'dropdown', fieldOptions: { values: [{ option: `Kabupaten ${LONG}` }] } },
					{ fieldLabel: 'Berkas', fieldType: 'file' }
				]
			}
		}),
		'form'
	);
	await page.goto(url);
	await shot(page, 'form/long-id-390', { fullPage: true, png: true });
	write('form/long-id-390', { audit: await audit(page), lang: await page.locator('html').getAttribute('lang') });
});

test('form double and slow submit', async ({ page, server }) => {
	await prepare(page, { width: 900, height: 700 });
	const { url, id } = await publish(server.baseURL, form('Order', { formFields: { values: [{ fieldLabel: 'Item', requiredField: true }] } }), 'form');
	await page.goto(url);
	await page.getByLabel('Item').fill('Kopi');
	await page.route(url, async (route) => {
		if (route.request().method() === 'POST') await new Promise((r) => setTimeout(r, 1500));
		await route.continue().catch(() => undefined);
	});
	const button = page.getByRole('button', { name: 'Submit' });
	await button.click({ noWaitAfter: true });
	await page.waitForTimeout(300);
	await shot(page, 'form/slow-submit-pending', { png: true });
	await button.click({ noWaitAfter: true, timeout: 1000 }).catch(() => undefined);
	await page.waitForTimeout(3500);
	await page.unroute(url);
	const slow = (await runs(server.baseURL, id)).length;
	await page.goto(url);
	await page.getByLabel('Item').fill('Teh');
	await button.dblclick({ noWaitAfter: true }).catch(() => undefined);
	await page.waitForTimeout(2000);
	write('form/double', { afterSlowTwoClicks: slow, afterDoubleClick: (await runs(server.baseURL, id)).length - slow, now: await text(page) });
	await page.reload().catch(() => undefined);
	await page.waitForTimeout(500);
	write('form/double-reload', { runs: (await runs(server.baseURL, id)).length });
});

test('form answers: last node, no attribution, failing run, off', async ({ page, server }) => {
	await prepare(page, { width: 900, height: 700 });
	await page.emulateMedia({ colorScheme: 'light' });
	const fields = { formFields: { values: [{ fieldLabel: 'Item', requiredField: true }] } };
	const out: Record<string, unknown> = {};
	const cases: [string, Record<string, unknown>][] = [
		['lastnode', form('Last node', { ...fields, responseMode: 'lastNode' }, [node('s', 'Set', 'kilasflow.set', 240, { assignments: { note: 'ok' } })], [link('1', 'form', 's')])],
		['noattribution', form('No line', { ...fields, appendAttribution: false })],
		['failing', form('Failing', { ...fields, responseMode: 'lastNode' }, [node('s', 'Stop', 'kilasflow.stopAndError', 240, { errorMessage: 'Stock is empty' })], [link('1', 'form', 's')])],
		['message', form('Message', { ...fields, options: { responseData: 'Terima kasih! Tim kami akan menghubungi Anda.' } })]
	];
	for (const [key, document] of cases) {
		const { url, id } = await publish(server.baseURL, document, 'form');
		await page.goto(url);
		await shot(page, `form/answer-${key}-0`);
		await page.getByLabel('Item').fill('Kopi');
		await page.getByRole('button', { name: 'Submit' }).click();
		await page.waitForTimeout(1200);
		await shot(page, `form/answer-${key}-1`);
		out[key] = await text(page);
		if (key === 'message') {
			await api(server.baseURL, 'POST', `/workflows/${id}/deactivate`, {});
			const response = await page.goto(url);
			out.off = `${response?.status()} ${await text(page)}`;
			await shot(page, 'form/off', { png: true });
		}
	}
	const wrong = await page.goto(`${server.baseURL}/webhook/0123456789abcdef0123456789abcdef`);
	out.wrong = `${wrong?.status()} ${await text(page)}`;
	write('form/answers', out);
});

test('form pages: next page, working, ending, redirect, back, reuse', async ({ page, server }) => {
	await prepare(page, { width: 900, height: 700 });
	await page.emulateMedia({ colorScheme: 'light' });
	const out: Record<string, unknown> = {};
	const { url } = await publish(
		server.baseURL,
		form(
			'Step one',
			{ formFields: { values: [{ fieldLabel: 'Name', requiredField: true }] } },
			[
				node('p', 'Page', 'kilasflow.form', 240, { operation: 'page', formFields: { values: [{ fieldLabel: 'Colour', fieldType: 'dropdown', requiredField: true, fieldOptions: { values: [{ option: 'Red' }, { option: 'Blue' }] } }] }, options: { formTitle: 'Step two', buttonLabel: 'Finish' } }),
				node('w', 'Wait', 'kilasflow.wait', 480, { resume: 'timeInterval', amount: 4, unit: 'seconds' }),
				node('e', 'End', 'kilasflow.form', 720, { operation: 'completion', completionTitle: 'All set', completionMessage: 'We have your answers.\nSee you soon.' })
			],
			[link('1', 'form', 'p'), link('2', 'p', 'w'), link('3', 'w', 'e')]
		),
		'form'
	);
	await page.goto(url);
	await page.getByLabel('Name').fill('Ayu');
	await page.getByRole('button').click();
	await page.waitForTimeout(800);
	await shot(page, 'form/page-2');
	const second = page.url();
	await page.getByLabel(/^Colour/).selectOption('Blue');
	await page.getByRole('button').click();
	await page.waitForTimeout(800);
	out.afterSecond = `${page.url()} ${await text(page)}`;
	await shot(page, 'form/page-after-2');
	await page.waitForTimeout(8000);
	out.later = `${page.url()} ${await text(page)}`;
	await shot(page, 'form/page-later');
	await page.goto(second);
	out.revisit = await text(page);
	await shot(page, 'form/page-revisit');
	const redirect = await publish(
		server.baseURL,
		form('Go on', { formFields: { values: [{ fieldLabel: 'Name' }] } }, [node('e', 'End', 'kilasflow.form', 240, { operation: 'completion', respondWith: 'redirect', redirectUrl: 'https://thanks.example/ok' })], [link('1', 'form', 'e')]),
		'form'
	);
	await page.route('https://thanks.example/**', (route) => route.fulfill({ contentType: 'text/html', body: '<h1>Host thank-you page</h1>' }));
	await page.goto(redirect.url);
	await page.getByRole('button').click();
	await page.waitForTimeout(1500);
	out.redirect = `${page.url()} ${await text(page)}`;
	write('form/pages', out);
});

test('approval pages', async ({ page, stub }) => {
	test.setTimeout(240_000);
	const server = await publicServer({ stubEndpoint: `127.0.0.1:${stub.port}`, allowedOrigin: stub.origin });
	try {
		await prepare(page, { width: 900, height: 700 });
		const out: Record<string, unknown> = {};
		const credential = await api(server.baseURL, 'POST', '/credentials', { name: 'Bot', type: 'telegramApi', fields: { accessToken: '123:abc', baseUrl: stub.origin } });
		// The node reads Telegram's answer; the stub's JSON has ok: true.
		const ask = async (parameters: Record<string, unknown>) => {
			const made = await api(server.baseURL, 'POST', '/workflows', doc('Ship order', [node('m', 'Manual', 'kilasflow.manual', 0), node('w', 'Ask', 'pack.telegram', 240, { resource: 'message', operation: 'sendAndWait', chatId: '-100', ...parameters }, { credentials: { telegramApi: credential.id } })], [link('1', 'm', 'w')]));
			const before = stub.requests.length;
			await waiting(server.baseURL, made.id);
			const sent = stub.requests.slice(before).map((r) => r.body).join('\n');
			return /http:\/\/127\.0\.0\.1:\d+\/form-waiting\/[A-Za-z0-9_-]+/.exec(sent.replaceAll('\\/', '/'))![0];
		};
		const double = { message: 'Ship order 7 to Bandung?\nTotal: Rp 1.250.000\nCustomer: Ayu Lestari', responseType: 'approval', approvalOptions: { values: { approvalType: 'double' } } };
		for (const scheme of ['light', 'dark'] as const) {
			await page.emulateMedia({ colorScheme: scheme });
			const url = await ask(double);
			await page.goto(url);
			await shot(page, `approval/both-${scheme}`, { png: true });
			out[`auditBoth-${scheme}`] = await audit(page);
			await page.goto(`${url}?approved=true`);
			await shot(page, `approval/approve-only-${scheme}`);
			await page.goto(`${url}?approved=false`);
			await shot(page, `approval/decline-only-${scheme}`);
			await page.getByRole('button').first().click();
			await page.waitForTimeout(500);
			await shot(page, `approval/answered-${scheme}`);
			out.after = await text(page);
			await page.goto(url);
			await shot(page, `approval/again-${scheme}`);
			out.again = await text(page);
		}
		await page.setViewportSize({ width: 390, height: 844 });
		await page.emulateMedia({ colorScheme: 'light' });
		await page.goto(await ask(double));
		await shot(page, 'approval/both-390', { png: true });
		await page.goto(await ask({ message: 'What should we tell the customer?', responseType: 'freeText' }));
		await shot(page, 'approval/freetext-390', { png: true });
		await page.goto(`${server.baseURL}/form-waiting/nope`);
		await shot(page, 'approval/wrong-token');
		write('approval/result', out);
	} finally {
		await server.close();
	}
});

test('approve route', async ({ page, server }) => {
	const out: Record<string, unknown> = {};
	const made = await api(server.baseURL, 'POST', '/workflows', doc('Leave request', [node('m', 'Manual', 'kilasflow.manual', 0), node('w', 'Manager approves', 'kilasflow.wait', 240, { resume: 'form' })], [link('1', 'm', 'w')]));
	for (const [locale, theme, width] of [['en', 'dark', 1280], ['id', 'light', 1280], ['en', 'light', 390]] as const) {
		const context = await page.context().browser()!.newContext({ viewport: { width, height: 844 } });
		const tab = await context.newPage();
		const errors = await prepare(tab, { locale, theme, width, height: 844 });
		const key = `${locale}-${theme}-${width}`;
		const { approvalUrl } = await waiting(server.baseURL, made.id);
		await tab.goto(server.baseURL + approvalUrl);
		await tab.waitForTimeout(800);
		await shot(tab, `approve/ask-${key}`, { png: true });
		out[key] = { audit: await audit(tab), title: await tab.title(), errors, tabs: await tabOrder(tab, 5) };
		await tab.route('**/resume/**', async (route) => {
			await new Promise((r) => setTimeout(r, 1200));
			await route.continue();
		});
		await tab.getByRole('button').first().click();
		await tab.waitForTimeout(300);
		await shot(tab, `approve/sending-${key}`);
		await tab.waitForTimeout(1800);
		await shot(tab, `approve/done-${key}`, { png: true });
		await tab.unroute('**/resume/**');
		await tab.goto(server.baseURL + approvalUrl);
		await tab.waitForTimeout(600);
		await shot(tab, `approve/answered-${key}`, { png: true });
		out[`${key}-answered`] = await text(tab);
		await tab.goto(`${server.baseURL}/approve/wrong-token`);
		await tab.waitForTimeout(600);
		await shot(tab, `approve/wrong-${key}`);
		out[`${key}-wrong`] = await text(tab);
		await tab.route('**/resume/**', (route) => route.abort());
		await tab.reload();
		await tab.waitForTimeout(600);
		await shot(tab, `approve/offline-${key}`);
		await tab.route('**/resume/**', (route) => route.fulfill({ status: 503, json: { code: 'wait.unavailable', message: 'approval resume is not configured on this instance' } }));
		await tab.reload();
		await tab.waitForTimeout(600);
		await shot(tab, `approve/503-${key}`);
		await context.close();
	}
	const hook = await api(server.baseURL, 'POST', '/workflows', doc('Hook', [node('m', 'Manual', 'kilasflow.manual', 0), node('w', 'W', 'kilasflow.wait', 240, { resume: 'webhook' })], [link('1', 'm', 'w')]));
	const e = await waiting(server.baseURL, hook.id);
	await prepare(page, { width: 900, height: 600 });
	await page.goto(server.baseURL + e.resumeUrl.replace('/resume/', '/approve/'));
	await page.waitForTimeout(600);
	await shot(page, 'approve/not-an-approval');
	const r = await page.goto(server.baseURL + e.resumeUrl);
	out.resumeInBrowser = `${r?.status()} ${await text(page)}`;
	await shot(page, 'approve/resume-in-browser');
	write('approve/result', out);
});

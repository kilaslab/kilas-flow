import { test, expect } from '../fixtures';
import { createWorkflow, manualWorkflowDocument } from '../helpers/seed';

// FEAT-pqnxx4 criterion 5: the UI's fonts come from the binary, and nothing
// asks another origin for one. Criterion 4's half that only a browser can
// show: tabular digits are one width at every weight the UI uses.

const FAMILIES = { sans: 'Atkinson Hyperlegible Next Variable', mono: 'Atkinson Hyperlegible Mono Variable' };

test('the fonts and their licences are served by the binary, and no request leaves it', async ({ page, server }) => {
	const requests: string[] = [];
	const fonts: Array<{ url: string; status: number; type: string; bytes: number }> = [];
	page.on('request', (request) => requests.push(request.url()));
	const reads: Promise<void>[] = [];
	page.on('response', (response) => {
		if (response.request().resourceType() !== 'font') return;
		reads.push(
			response.body().then((body) => {
				fonts.push({ url: response.url(), status: response.status(), type: response.headers()['content-type'] ?? '', bytes: body.length });
			})
		);
	});

	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Fonts Workflow'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`, { waitUntil: 'networkidle' });
	// The mono face is fetched only once something is drawn in it.
	await page.evaluate((family) => document.fonts.load(`12px "${family}"`), FAMILIES.mono);
	await page.evaluate(() => document.fonts.ready);
	await Promise.all(reads);

	expect(await page.evaluate(() => getComputedStyle(document.body).fontFamily)).toContain(FAMILIES.sans);
	for (const family of Object.values(FAMILIES)) {
		expect(await page.evaluate((name) => document.fonts.check(`13px "${name}"`), family), family).toBe(true);
	}

	const outside = requests.filter((url) => /^https?:/.test(url) && new URL(url).origin !== new URL(server.baseURL).origin);
	expect(outside).toEqual([]);
	expect(fonts.length).toBeGreaterThanOrEqual(2);
	for (const font of fonts) {
		expect(font.status, font.url).toBe(200);
		expect(font.type, font.url).toBe('font/woff2');
	}
	expect(fonts.reduce((sum, font) => sum + font.bytes, 0)).toBeLessThanOrEqual(120 * 1024);

	for (const name of ['next', 'mono']) {
		const licence = await page.request.get(`${server.baseURL}/vendor/fonts/atkinson-hyperlegible-${name}-LICENSE.txt`);
		expect(licence.status()).toBe(200);
		expect(await licence.text()).toContain('SIL OPEN FONT LICENSE Version 1.1');
	}
});

test('tabular digits are one width at every weight', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`, { waitUntil: 'networkidle' });
	const widths = await page.evaluate(async (family) => {
		await document.fonts.load(`13px "${family}"`);
		const measure = (weight: number, numeric: string) =>
			[...'0123456789'].map((digit) => {
				const span = document.createElement('span');
				span.style.cssText = `position:absolute;visibility:hidden;white-space:nowrap;font:${weight} 13px "${family}";font-variant-numeric:${numeric}`;
				span.textContent = digit.repeat(100);
				document.body.append(span);
				const width = span.getBoundingClientRect().width;
				span.remove();
				return width;
			});
		return {
			proportional: measure(400, 'normal'),
			tabular: [400, 500, 600].map((weight) => measure(weight, 'tabular-nums'))
		};
	}, FAMILIES.sans);

	const spread = (values: number[]) => Math.max(...values) - Math.min(...values);
	// The control: without the feature the digits differ, so the check below
	// is not satisfied by any font at all.
	expect(spread(widths.proportional)).toBeGreaterThan(50);
	for (const row of widths.tabular) expect(spread(row), JSON.stringify(row)).toBeLessThan(1);
});

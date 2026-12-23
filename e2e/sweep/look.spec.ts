import { audit, perf, prepare, settle, shot, write, type Look } from './lib';
import { test, type World } from './world';

const PAGES: [string, (w: World) => string, string][] = [
	['overview', () => '/overview', '[data-overview-figures]'],
	['workflows', () => '/app/workflows', '[data-testid="workflow-revision"], main ul li a'],
	['executions', () => '/executions', '[data-testid="open-execution"]'],
	['exec-ok', (w) => `/executions/${w.runs.ok}`, '[data-testid="retry-execution"]'],
	['exec-failed', (w) => `/executions/${w.runs.failed}`, '[data-testid="retry-execution"]'],
	['exec-waiting', (w) => `/executions/${w.runs.waiting}`, '[data-testid="execution-detail"] h1'],
	['exec-running', (w) => `/executions/${w.runs.running}`, '[data-testid="execution-detail"] h1'],
	['exec-cancelled', (w) => `/executions/${w.runs.cancelled}`, '[data-testid="retry-execution"]'],
	['exec-big', (w) => `/executions/${w.runs.big}`, '[data-testid="retry-execution"]'],
	['exec-custom', (w) => `/executions/${w.runs.custom}`, '[data-testid="retry-execution"]'],
	['schedules', () => '/schedules', 'main ul li'],
	['credentials', () => '/credentials', 'main ul li'],
	['datastores', () => '/datastores', 'main ul li a'],
	['grid-orders', (w) => `/datastores/${w.tables.orders}`, 'main td'],
	['grid-wide', (w) => `/datastores/${w.tables.wide}`, 'main td'],
	['grid-types', (w) => `/datastores/${w.tables.types}`, 'main td'],
	['grid-empty', (w) => `/datastores/${w.tables.empty}`, 'main h1'],
	['apis', () => '/apis', '[data-testid="api-requests"]'],
	['settings', () => '/settings', 'main ul li']
];
const LOOKS: [string, Look][] = [
	['1440', { width: 1440, height: 900 }],
	['1280-id-light', { width: 1280, height: 800, theme: 'light', locale: 'id' }],
	['390', { width: 390, height: 844 }]
];
for (const [look, options] of LOOKS) {
	test.describe(look, () => {
		for (const [name, path, ready] of PAGES) {
			test(name, async ({ page, big }) => {
				const errors = await prepare(page, options);
				await page.goto(big.base + path(big), { waitUntil: 'commit' });
				const start = await page.evaluate(() => performance.timeOrigin);
				await page.locator(ready).first().waitFor({ state: 'visible' });
				const useful = await page.evaluate(() => Math.round(performance.now()));
				await settle(page);
				await shot(page, `look/${name}-${look}`, { png: look === '1440' });
				const height = await page.evaluate(() => document.documentElement.scrollHeight);
				if (height > (options.height ?? 900) + 40) await shot(page, `look/${name}-${look}-full`, { fullPage: true });
				write(`look/${name}-${look}`, { useful, start: undefined && start, height, errors, audit: await audit(page), perf: await perf(page) });
			});
		}
	});
}

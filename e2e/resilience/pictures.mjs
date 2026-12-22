// The same pages of one installation, before and after the upgrade. Needs
// `pnpm install` in e2e and Playwright's Chromium.
import { chromium } from '@playwright/test';

const { BASE_URL, COOKIE, WORKFLOW, EXECUTION, DATASTORE, OUT } = process.env;
const [name, value] = COOKIE.split(/=(.*)/s);
const browser = await chromium.launch();
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
await context.addCookies([{ name, value, url: BASE_URL }]);
const page = await context.newPage();
for (const [picture, path] of [
	['workflows', '/app/workflows'],
	['editor', `/app/workflows/${WORKFLOW}`],
	['executions', '/executions'],
	['execution', `/executions/${EXECUTION}`],
	['table', `/datastores/${DATASTORE}`],
]) {
	await page.goto(BASE_URL + path);
	// The pages load their data after the document; the live feed keeps a
	// connection open, so the network never goes idle.
	await page.waitForTimeout(3000);
	await page.screenshot({ path: `${OUT}-${picture}.png` });
}
await browser.close();

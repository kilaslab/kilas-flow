import { audit, perf, prepare, settle, shot, test, write } from './lib';

const PAGES = ['/overview', '/app/workflows', '/executions', '/schedules', '/credentials', '/datastores', '/apis', '/settings', '/login'];
for (const path of PAGES) {
	for (const width of [1440, 390]) {
		test(`empty ${path} ${width}`, async ({ page, server }) => {
			const errors = await prepare(page, { width, height: width === 390 ? 844 : 900 });
			await page.goto(server.baseURL + path);
			await settle(page);
			const name = `empty${path.replaceAll('/', '-')}-${width}`;
			await shot(page, name);
			write(name, { errors, audit: await audit(page), perf: await perf(page) });
		});
	}
}

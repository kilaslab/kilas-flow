import { defineConfig } from '@playwright/test';

// The product showcase: one screenshot per surface a SaaS evaluator looks at
// first (dashboard, editor, a run, the node detail view, executions,
// credentials, and the editor embedded in a host page). It asserts only that
// each surface rendered; it is not a regression gate. The pictures land in
// showcase/output/ and CI uploads them as the `showcase-screenshots` artifact,
// so a pull request that changes the UI carries before/after pictures for its
// reviewer and the README can be refreshed from a real build.
//
// Kept apart from the e2e and visual configs on purpose: its own output, its
// own report, and every test independent, so one surface that fails to render
// does not cost the others their picture.
export default defineConfig({
	testDir: './showcase',
	globalSetup: './showcase/global-setup.ts',
	outputDir: './showcase/test-results',
	reporter: [['line']],
	timeout: 90_000,
	retries: 1,
	fullyParallel: true,
	workers: process.env.CI ? 2 : undefined,
	expect: { timeout: 20_000 },
	use: {
		viewport: { width: 1440, height: 900 },
		deviceScaleFactor: 1,
		locale: 'en-US',
		timezoneId: 'UTC',
		colorScheme: 'dark',
		trace: 'retain-on-failure'
	}
});

import { defineConfig } from '@playwright/test';
// Lab only: scenes that report and never gate.
export default defineConfig({
	testDir: '.',
	testMatch: ['sweep/*.spec.ts', 'tests/embed-session-renewal.spec.ts', 'tests/embed-chat.spec.ts', 'tests/credential-form.spec.ts', 'tests/datastore-grid.spec.ts', 'tests/canvas-hands-on.spec.ts', 'tests/owner-setup.spec.ts'],
	globalSetup: './global-setup.ts',
	outputDir: './sweep/test-results',
	reporter: [['line']],
	timeout: 240_000,
	retries: 0,
	fullyParallel: true,
	workers: 3,
	expect: { timeout: 10_000 },
	use: { viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1, locale: 'en-US', actionTimeout: 8_000, screenshot: 'only-on-failure' },
	projects: [{ name: 'chromium', use: { browserName: 'chromium' } }]
});

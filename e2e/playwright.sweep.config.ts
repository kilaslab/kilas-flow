import { defineConfig } from '@playwright/test';

// Lab only: see .github/workflows/ui-sweep.yml. Reports, never gates.
export default defineConfig({
	testDir: './sweep',
	globalSetup: './global-setup.ts',
	outputDir: './sweep/test-results',
	reporter: [['line']],
	timeout: 240_000,
	retries: 0,
	fullyParallel: true,
	workers: process.env.CI ? 3 : undefined,
	expect: { timeout: 10_000 },
	use: { viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1, locale: 'en-US', timezoneId: 'Asia/Jakarta', actionTimeout: 10_000 }
,
	projects: [
		{ name: 'chromium', use: { browserName: 'chromium' }, testIgnore: '**/z-*.spec.ts' },
		{ name: 'firefox', use: { browserName: 'firefox' }, testMatch: '**/z-*.spec.ts' },
		{ name: 'webkit', use: { browserName: 'webkit' }, testMatch: '**/z-*.spec.ts' }
	]
});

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
});

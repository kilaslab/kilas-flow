import { defineConfig } from '@playwright/test';

// Source footage for the product film: high-density stills and slowed-down
// recordings of the real UI on demo data. Not a test gate; lives on the
// film/captures branch only.
export default defineConfig({
	testDir: './film',
	globalSetup: './global-setup.ts',
	outputDir: './film/test-results',
	reporter: [['line']],
	timeout: 420_000,
	retries: 0,
	workers: 1,
	expect: { timeout: 60_000 },
	use: {
		screenshot: 'only-on-failure',
		viewport: { width: 1440, height: 900 },
		deviceScaleFactor: 2,
		locale: 'en-US',
		timezoneId: 'Asia/Jakarta',
		colorScheme: 'dark'
	}
});

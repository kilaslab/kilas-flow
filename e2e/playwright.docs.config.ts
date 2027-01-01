import { defineConfig } from '@playwright/test';

// The pictures in the documentation: `make docs-pictures`, or the "Docs
// pictures" workflow. Each test sets up sample data, opens the real editor and
// writes docs/src/assets/guides/<name>-<theme>.webp. Nothing here is a
// regression gate: a picture that cannot be taken fails its own test and
// leaves the committed file as it is.
//
// One worker, because every test starts its server on port 8080, the address
// the guides use.
const theme = (name: 'light' | 'dark') => ({ name, use: { colorScheme: name } });

export default defineConfig({
	testDir: './docs-pictures',
	globalSetup: './global-setup.ts',
	outputDir: './docs-pictures/test-results',
	reporter: [['line']],
	timeout: 60_000,
	retries: process.env.CI ? 1 : 0,
	workers: 1,
	fullyParallel: true,
	expect: { timeout: 10_000 },
	use: {
		viewport: { width: 1200, height: 760 },
		deviceScaleFactor: 2,
		locale: 'en-US',
		timezoneId: 'Asia/Jakarta',
		actionTimeout: 10_000,
		screenshot: 'only-on-failure'
	},
	projects: [theme('light'), theme('dark')]
});

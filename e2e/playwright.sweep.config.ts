import { defineConfig } from '@playwright/test';

// Lab only: see .github/workflows/bug-hunt-ui.yml. Reports, never gates.
const tests = 'typing-in-fields canvas-hands-on datastore-grid overlays editor-save-and-line dashboard-lists'.split(' ');
export default defineConfig({
	testDir: '.',
	testMatch: ['sweep/*.spec.ts', ...tests.map((name) => `tests/${name}.spec.ts`)],
	globalSetup: './global-setup.ts',
	outputDir: './sweep/test-results',
	reporter: [['line']],
	timeout: 180_000,
	retries: 0,
	fullyParallel: true,
	workers: process.env.CI ? 3 : undefined,
	expect: { timeout: 10_000 },
	use: { viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1, locale: 'en-US', timezoneId: 'Asia/Jakarta', actionTimeout: 10_000 },
	projects: [
		{ name: 'chromium', use: { browserName: 'chromium' }, testIgnore: '**/z-*.spec.ts' },
		{ name: 'firefox', use: { browserName: 'firefox' }, testMatch: '**/z-*.spec.ts' },
		{ name: 'webkit', use: { browserName: 'webkit' }, testMatch: '**/z-*.spec.ts' }
	]
});

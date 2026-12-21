import { defineConfig } from '@playwright/test';

// The example host apps (examples/nextjs, examples/sveltekit) against a real
// binary: each example gets its own KilasFlow with authentication on, its two
// tenants provisioned with the operator key, and its production build started
// with the tenant keys. `make test-examples` builds the apps first.
//
// Kept apart from the main suite: it needs the examples' own dependencies and
// builds, which the main e2e job does not install, and its screenshots
// (examples/output/) feed the showcase.
export default defineConfig({
	testDir: './examples',
	globalSetup: './global-setup.ts',
	outputDir: './examples/test-results',
	reporter: [['line']],
	timeout: 180_000,
	expect: { timeout: 15_000 },
	// One worker per example: each describe block is serial and owns its server.
	fullyParallel: true,
	workers: 2,
	retries: process.env.CI ? 1 : 0,
	use: {
		locale: 'en-US',
		timezoneId: 'UTC',
		trace: 'retain-on-failure',
		screenshot: 'only-on-failure'
	},
	projects: [{ name: 'chromium' }]
});

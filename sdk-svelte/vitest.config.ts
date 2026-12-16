import { svelte } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vitest/config';

export default defineConfig({
	plugins: [svelte()],
	// Svelte's server build has no `mount`; the tests run the browser one in jsdom.
	resolve: { conditions: ['browser'] },
	test: {
		globals: true,
		environment: 'jsdom'
	}
});

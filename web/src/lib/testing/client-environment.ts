import type { Environment } from 'vitest/runtime';

/** Has the modules of a test compiled as for a browser. There is no DOM. */
export default {
	name: 'client',
	viteEnvironment: 'client',
	setup: () => ({ teardown: () => {} })
} satisfies Environment;

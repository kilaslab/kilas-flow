import { defineConfig } from 'vitest/config';

export default defineConfig({
	test: {
		globals: true,
		// The protocol helpers run in Node, which has fetch, streams and
		// TextDecoder of its own. The tests that render the widget opt into jsdom
		// with a per-file `@vitest-environment` pragma, as sdk/ does.
		environment: 'node'
	}
});

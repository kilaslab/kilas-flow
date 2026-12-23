// See https://svelte.dev/docs/kit/types#app
declare global {
	/** True only in builds made with KILASFLOW_DESIGN_HARNESS=1 (see vite.config.ts). */
	const __KF_DESIGN_HARNESS__: boolean;
	/** The newest release of the repository's CHANGELOG.md, read when the app is built (see vite.config.ts). */
	const __KF_CHANGELOG__: import('#lib/dashboard/changelog.js').ChangelogRelease | null;

	namespace App {
		interface Error {
			/** Part of the app could not be fetched: the server is away or restarting. */
			unreachable?: boolean;
		}
		// interface Locals {}
		// interface PageData {}
		// interface Platform {}
	}
}

export {};

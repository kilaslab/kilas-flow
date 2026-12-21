import { defineEnvVars } from '@sveltejs/kit/env';

/** Unset and empty both mean "not given". */
const optional = (value: string | undefined) => value || undefined;

/**
 * Orderly's configuration. All private: none of them is ever bundled into the
 * browser. examples/setup.mjs writes them to .env.
 *
 * Every one is optional here so that `vite build` needs no secrets; the
 * server checks the ones it needs the first time it handles a request
 * (src/lib/server/orderly.ts).
 */
export const variables = defineEnvVars({
	KILASFLOW_URL: { schema: optional, description: 'Where this backend reaches KilasFlow, e.g. http://127.0.0.1:8080. Required.' },
	KILASFLOW_PUBLIC_URL: { schema: optional, description: 'Where the browser reaches KilasFlow, when that differs from KILASFLOW_URL.' },
	APP_ORIGIN: { schema: optional, description: "This app's exact origin, e.g. http://localhost:3001. Every embed session is bound to it. Required." },
	SESSION_SECRET: { schema: optional, description: 'Signs the sign-in cookie. At least 32 characters. Required.' },
	ACME_API_KEY: { schema: optional, description: "Acme Coffee's KilasFlow API key." },
	BIRCH_API_KEY: { schema: optional, description: "Birch Books' KilasFlow API key." }
});

import { defineEnvVars } from '@sveltejs/kit/env';

/** Unset and empty both mean "not given". */
const optional = (value: string | undefined) => value || undefined;

/**
 * Orderly's configuration, read when the server starts. All private: none of
 * them is ever bundled into the browser. examples/setup.mjs writes them to .env.
 */
export const variables = defineEnvVars({
	KILASFLOW_URL: { description: 'Where this backend reaches KilasFlow, e.g. http://127.0.0.1:8080.' },
	KILASFLOW_PUBLIC_URL: { schema: optional, description: 'Where the browser reaches KilasFlow, when that differs from KILASFLOW_URL.' },
	APP_ORIGIN: { description: "This app's exact origin, e.g. http://localhost:3001. Every embed session is bound to it." },
	SESSION_SECRET: { description: 'Signs the sign-in cookie. At least 32 characters.' },
	ACME_API_KEY: { schema: optional, description: "Acme Coffee's KilasFlow API key." },
	BIRCH_API_KEY: { schema: optional, description: "Birch Books' KilasFlow API key." }
});

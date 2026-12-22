// Links written in Astro components are outside the Markdown pipeline, so
// neither plugins/base-links.mjs nor the link validator sees them. Every
// internal one goes through `to()`, and scripts/check-links.mjs reads the built
// pages to prove each resolves.
const base = import.meta.env.BASE_URL.replace(/\/$/, '');

/** An address on this site, wherever it is served from. */
export const to = (path) => `${base}${path}`;

export const REPO = 'https://github.com/kilaslab/kilas-flow';

import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { afterEach, describe, expect, it, vi } from 'vitest';

import { EMBED_THEME_STORAGE_KEY } from '../embed/brand-root';

// Standalone: the closest existing test is theme-color.ts's, which reads the
// attribute this module writes but has no storage, media query or hold to
// stub, and brand-root.test.ts tests against a fake root passed in, where this
// module owns the real one.

type Listener = () => void;

/** The browser globals the module touches; web/ has no jsdom. */
function browser(options: { stored?: string | null; prefersLight?: boolean; blocked?: boolean } = {}) {
	const store = new Map<string, string>();
	if (options.stored) store.set('kilasflow.theme', options.stored);
	const attributes = new Map<string, string>();
	const listeners = new Set<Listener>();
	const media = { matches: options.prefersLight ?? false };
	const localStorage = {
		getItem: (key: string) => {
			if (options.blocked) throw new Error('blocked');
			return store.get(key) ?? null;
		},
		setItem: (key: string, value: string) => {
			if (options.blocked) throw new Error('blocked');
			store.set(key, value);
		}
	};
	const matchMedia = () => ({
		get matches() {
			return media.matches;
		},
		addEventListener: (_: string, listener: Listener) => void listeners.add(listener),
		removeEventListener: (_: string, listener: Listener) => void listeners.delete(listener)
	});
	vi.stubGlobal('window', { localStorage, matchMedia });
	vi.stubGlobal('localStorage', localStorage);
	vi.stubGlobal('document', {
		documentElement: {
			setAttribute: (name: string, value: string) => void attributes.set(name, value),
			removeAttribute: (name: string) => void attributes.delete(name)
		}
	});
	return {
		store,
		theme: () => attributes.get('data-theme'),
		setTheme: (value: string) => void attributes.set('data-theme', value),
		osPrefersLight(value: boolean) {
			media.matches = value;
			for (const listener of listeners) listener();
		},
		listening: () => listeners.size
	};
}

/** The module reads storage when it is first imported, so each case imports it fresh. */
async function load() {
	vi.resetModules();
	return import('./theme.svelte');
}

describe('the theme preference', () => {
	afterEach(() => vi.unstubAllGlobals());

	it('leaves a browser that never chose on the dark default, with no attribute', async () => {
		const page = browser({ prefersLight: true });
		const theme = await load();
		const stop = theme.followSystemTheme();
		expect(theme.themePreference()).toBe('dark');
		expect(page.theme()).toBeUndefined();
		// Light is opt-in: the OS preference alone never switches the palette.
		page.osPrefersLight(false);
		page.osPrefersLight(true);
		expect(page.theme()).toBeUndefined();
		stop();
	});

	it('applies a choice at once and remembers it for the browser', async () => {
		const page = browser();
		const theme = await load();
		theme.setThemePreference('light');
		expect(page.theme()).toBe('light');
		expect(page.store.get(theme.THEME_STORAGE_KEY)).toBe('light');
		expect(theme.themePreference()).toBe('light');

		const reloaded = await load();
		expect(reloaded.themePreference()).toBe('light');
	});

	it('follows the OS only for a reader who chose system, and stops when asked', async () => {
		const page = browser({ stored: 'system', prefersLight: true });
		const theme = await load();
		const stop = theme.followSystemTheme();
		expect(page.theme()).toBe('light');
		page.osPrefersLight(false);
		expect(page.theme()).toBe('dark');

		theme.setThemePreference('light');
		page.osPrefersLight(false);
		expect(page.theme()).toBe('light');

		stop();
		expect(page.listening()).toBe(0);
	});

	it('ignores a stored value it does not know, and survives blocked storage', async () => {
		browser({ stored: 'sepia' });
		expect((await load()).themePreference()).toBe('dark');

		const page = browser({ blocked: true });
		const theme = await load();
		expect(theme.themePreference()).toBe('dark');
		theme.setThemePreference('light');
		expect(page.theme()).toBe('light');
	});

	// The embedded editor: a host that names a theme decides it, and the
	// reader's own stored choice comes back when the host's hold ends.
	it('does not repaint a theme another surface holds, and restores the choice on release', async () => {
		const page = browser({ stored: 'system', prefersLight: true });
		const theme = await load();
		const stop = theme.followSystemTheme();
		expect(page.theme()).toBe('light');

		const release = theme.holdTheme();
		page.setTheme('dark'); // what the embed writes for its host
		page.osPrefersLight(false);
		page.osPrefersLight(true);
		theme.setThemePreference('light');
		expect(page.theme()).toBe('dark');

		release();
		release(); // idempotent: a second call must not unbalance the count
		expect(page.theme()).toBe('light');
		stop();
	});

	it('resolves system by the viewer and passes an explicit choice through', async () => {
		browser();
		const { resolveThemePreference, isThemePreference } = await load();
		expect(resolveThemePreference('system', true)).toBe('light');
		expect(resolveThemePreference('system', false)).toBe('dark');
		expect(resolveThemePreference('light', false)).toBe('light');
		expect(resolveThemePreference('dark', true)).toBe('dark');
		expect(isThemePreference('sepia')).toBe(false);
	});
});

// The first paint is app.html's inline script, which cannot import this
// module. It has to agree with it: the same key, the same three values, the
// same attribute, and the same rule that an unset browser is left alone.
describe('the first-paint script in app.html', () => {
	const html = readFileSync(fileURLToPath(new URL('../../app.html', import.meta.url)), 'utf8');
	const script = /<script>([\s\S]*?)<\/script>/.exec(html)?.[1] ?? '';

	function firstPaint(stored: string | null, prefersLight: boolean, blocked = false, pathname = '/overview', embedTheme: string | null = null): string | undefined {
		let applied: string | undefined;
		const run = new Function('localStorage', 'matchMedia', 'document', 'location', script);
		run(
			{
				getItem: (key: string) => {
					if (blocked) throw new Error('blocked');
					if (key === EMBED_THEME_STORAGE_KEY) return embedTheme;
					return key === 'kilasflow.theme' ? stored : null;
				}
			},
			(query: string) => ({ matches: query === '(prefers-color-scheme: light)' && prefersLight }),
			{ documentElement: { setAttribute: (name: string, value: string) => (applied = `${name}=${value}`) } },
			{ pathname }
		);
		return applied;
	}

	it('runs before the stylesheet, in the head', () => {
		expect(script).not.toBe('');
		expect(html.indexOf('<script>')).toBeLessThan(html.indexOf('%sveltekit.head%'));
	});

	it('sets what the module would set for every stored value', async () => {
		browser();
		const { resolveThemePreference, THEME_PREFERENCES, THEME_STORAGE_KEY } = await load();
		expect(script).toContain(`'${THEME_STORAGE_KEY}'`);
		for (const preference of THEME_PREFERENCES) {
			for (const prefersLight of [true, false]) {
				expect(firstPaint(preference, prefersLight), `${preference} / ${prefersLight}`).toBe(
					`data-theme=${resolveThemePreference(preference, prefersLight)}`
				);
			}
		}
		vi.unstubAllGlobals();
	});

	it('opens an embedded frame in the theme its host named last, and only a frame', () => {
		expect(firstPaint('dark', false, false, '/embed/wf_1', 'light')).toBe('data-theme=light');
		expect(firstPaint(null, false, false, '/embed/datastores/ds_1', 'light')).toBe('data-theme=light');
		expect(firstPaint('dark', false, false, '/embed/wf_1', null)).toBe('data-theme=dark');
		expect(firstPaint('dark', false, false, '/overview', 'light')).toBe('data-theme=dark');
	});

	it('leaves the page alone for an unset, unknown or unreadable choice', () => {
		expect(firstPaint(null, true)).toBeUndefined();
		expect(firstPaint('sepia', true)).toBeUndefined();
		expect(firstPaint('light', true, true)).toBeUndefined();
	});
});

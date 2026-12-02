/**
 * The one owner of the reader's theme choice (FEAT-a3dwj2): system, light or
 * dark, remembered per browser and written to `<html data-theme>`, which is
 * the hook every token block in app.css selects on.
 *
 * Dark-first stays the default (EPIC-3en6xr): a browser that has never chosen
 * gets no attribute at all, and bare `:root` is the dark palette. The OS
 * preference is followed only by a reader who picked "system".
 *
 * The first paint is not this module's: app.html carries a few lines of inline
 * script that read the same key and set the same attribute before any
 * stylesheet applies, so a light reader never sees a dark frame. This module
 * takes over once the app has loaded, and theme.test.ts holds the two to the
 * same key and the same values.
 */
export const THEME_STORAGE_KEY = 'kilasflow.theme';

export type ThemePreference = 'system' | 'light' | 'dark';
export type ResolvedTheme = 'light' | 'dark';

export const THEME_PREFERENCES: readonly ThemePreference[] = ['system', 'light', 'dark'];

/** What a browser that never chose is shown, and what the toggle then reports. */
export const DEFAULT_THEME_PREFERENCE: ThemePreference = 'dark';

const PREFERS_LIGHT = '(prefers-color-scheme: light)';

export function isThemePreference(value: unknown): value is ThemePreference {
	return value === 'system' || value === 'light' || value === 'dark';
}

/** The palette a preference resolves to, given whether the viewer's OS prefers light. */
export function resolveThemePreference(preference: ThemePreference, prefersLight: boolean): ResolvedTheme {
	if (preference === 'system') return prefersLight ? 'light' : 'dark';
	return preference;
}

/** Guarded like the locale: no `window` in a Node prerender, and private mode throws on storage. */
export function readStoredTheme(): ThemePreference | null {
	if (typeof window === 'undefined') return null;
	try {
		const stored = localStorage.getItem(THEME_STORAGE_KEY);
		return isThemePreference(stored) ? stored : null;
	} catch {
		return null;
	}
}

let chosen = $state<ThemePreference | null>(readStoredTheme());
// How many surfaces currently own `data-theme` instead of this module: an
// embed whose host named a theme (see holdTheme).
let holds = 0;

/** The preference the toggle shows as selected. */
export function themePreference(): ThemePreference {
	return chosen ?? DEFAULT_THEME_PREFERENCE;
}

function prefersLight(): boolean {
	return typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia(PREFERS_LIGHT).matches;
}

/**
 * Writes the chosen theme to the document root. Nothing is written for a
 * reader who never chose, nor while another surface holds the attribute.
 */
export function applyTheme(): void {
	if (typeof document === 'undefined' || chosen === null || holds > 0) return;
	document.documentElement.setAttribute('data-theme', resolveThemePreference(chosen, prefersLight()));
}

/** Chooses a theme: applies it now and remembers it for this browser. */
export function setThemePreference(next: ThemePreference): void {
	chosen = next;
	applyTheme();
	try {
		localStorage.setItem(THEME_STORAGE_KEY, next);
	} catch {
		// Blocked storage: the choice still holds for this session.
	}
}

/**
 * Keeps a "system" choice in step with the OS while the app is open, and
 * returns the function that stops. Mounted once, by the root layout.
 */
export function followSystemTheme(): () => void {
	applyTheme();
	if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return () => {};
	const query = window.matchMedia(PREFERS_LIGHT);
	const onChange = () => {
		if (chosen === 'system') applyTheme();
	};
	query.addEventListener('change', onChange);
	return () => query.removeEventListener('change', onChange);
}

/**
 * Hands `data-theme` to a surface with a better source than the reader's own
 * choice, and returns the function that hands it back.
 *
 * The embedded editor uses it when its host names a theme: the host's page
 * decides how the editor inside it looks, and neither a stored preference nor
 * an OS change may repaint it. An embed whose host names none takes no hold,
 * so it follows the reader's choice like any other page. Releasing the last
 * hold writes the reader's own theme back.
 */
export function holdTheme(): () => void {
	holds += 1;
	let released = false;
	return () => {
		if (released) return;
		released = true;
		holds -= 1;
		applyTheme();
	};
}

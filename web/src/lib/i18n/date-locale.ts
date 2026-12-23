import { currentLocale } from './locale.svelte.js';

/**
 * The locale dates and numbers are written in: the app's language, in the
 * regional form the browser asks for when it speaks that language too, so an
 * English app on a British machine writes "23 Dec, 08:46" and an Indonesian
 * app never writes an English month.
 */
export function dateLocale(app: string = currentLocale(), preferred: readonly string[] = browserLanguages()): string {
	return preferred.find((language) => language.toLowerCase().split('-')[0] === app) ?? app;
}

function browserLanguages(): readonly string[] {
	return typeof navigator === 'undefined' ? [] : (navigator.languages ?? []);
}

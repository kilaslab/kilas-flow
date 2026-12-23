import type { HandleClientError } from '@sveltejs/kit/hooks';

import { isModuleLoadFailure } from '#lib/page-error.js';

/**
 * A navigation that failed. The error page says what a person can do about
 * it, so it needs to know one thing the status does not tell: whether part of
 * the app could not be fetched. The error itself goes to the console, for a
 * bug report; an address that leads nowhere is not an error of the app's.
 */
export const handleError: HandleClientError = (caught) => {
	if (caught.kind !== 'unknown') return;
	console.error(caught.error);
	return { unreachable: isModuleLoadFailure(caught.error) };
};

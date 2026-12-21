import { redirect } from '@sveltejs/kit';
import type { Handle } from '@sveltejs/kit/hooks';
import { orderly, SESSION_COOKIE } from '#lib/server/orderly.ts';

/**
 * Every request carries the signed-in user, or null. Pages in the (app)
 * group are refused here, before any of their loads run: a layout's check
 * does not run ahead of its pages' loads, so it cannot be the only guard.
 */
export const handle: Handle = async ({ event, resolve }) => {
	event.locals.user = orderly().currentUser(event.cookies.get(SESSION_COOKIE));
	if (!event.locals.user && event.route.id?.startsWith('/(app)')) redirect(303, '/login');
	return resolve(event);
};

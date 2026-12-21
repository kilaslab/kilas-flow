import type { Handle } from '@sveltejs/kit/hooks';
import { orderly, SESSION_COOKIE } from '#lib/server/orderly.ts';

/** Every request carries the signed-in user, or null. */
export const handle: Handle = async ({ event, resolve }) => {
	event.locals.user = orderly().currentUser(event.cookies.get(SESSION_COOKIE));
	return resolve(event);
};

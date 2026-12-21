import type { User } from '#lib/orderly/host.ts';

declare global {
	namespace App {
		interface Locals {
			/** The signed-in Orderly user, read from the cookie in hooks.server.ts. */
			user: User | null;
		}
	}
}

export {};

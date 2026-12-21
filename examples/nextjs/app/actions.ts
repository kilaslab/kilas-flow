'use server';

import { cookies } from 'next/headers';
import { redirect } from 'next/navigation';
import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';
import { HostError, SESSION_TTL_SECONDS } from '@/lib/orderly/host';
import { getOrderly, requireUser, SESSION_COOKIE } from '@/lib/server';

/**
 * Server Functions are public endpoints: every one of these reads the
 * signed-in user again and lets host.ts make the authorization decision.
 */

export async function signIn(form: FormData): Promise<void> {
	const value = getOrderly().signIn(String(form.get('user') ?? ''));
	const jar = await cookies();
	jar.set(SESSION_COOKIE, value, {
		httpOnly: true,
		sameSite: 'lax',
		secure: process.env.APP_ORIGIN?.startsWith('https:') ?? false,
		path: '/',
		maxAge: SESSION_TTL_SECONDS
	});
	redirect('/automations');
}

export async function signOut(): Promise<void> {
	(await cookies()).delete(SESSION_COOKIE);
	redirect('/login');
}

/** A fresh workspace session, for the automation list when its token expires. */
export async function refreshWorkspaceSession(): Promise<EmbedSessionHandle> {
	return getOrderly().workspaceSession(await requireUser());
}

/** A fresh editor session; the frame calls it before the old token expires. */
export async function refreshEditorSession(workflowId: string): Promise<EmbedSessionHandle> {
	return getOrderly().editorSession(await requireUser(), workflowId);
}

/** A fresh session for the orders table. */
export async function refreshOrdersSession(): Promise<EmbedSessionHandle> {
	return getOrderly().ordersSession(await requireUser());
}

export type OrderState = { message: string; error?: boolean } | null;

/** Publishes `order.created` for a test order and says what it started. */
export async function placeTestOrder(_previous: OrderState, _form: FormData): Promise<OrderState> {
	const user = await requireUser();
	try {
		const { orderId, started } = await getOrderly().simulateOrder(user);
		const count = started.length === 1 ? '1 automation' : `${started.length} automations`;
		return { message: `Order ${orderId} placed. It started ${count}.` };
	} catch (error) {
		if (error instanceof HostError) return { message: error.message, error: true };
		throw error;
	}
}

'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useActionState, useEffect, useState } from 'react';
import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';
import { createAutomation, listAutomations, type Automation } from '@/lib/orderly/workspace';
import { placeTestOrder, refreshWorkspaceSession } from '@/app/actions';

/**
 * The customer's folder of automations, read and added to straight from the
 * browser with the workspace session the page was rendered with.
 */
export function Automations({ baseUrl, initialSession, canEdit }: { baseUrl: string; initialSession: EmbedSessionHandle; canEdit: boolean }) {
	const router = useRouter();
	const [session, setSession] = useState(initialSession);
	const [automations, setAutomations] = useState<Automation[] | null>(null);
	const [error, setError] = useState<string | null>(null);
	const [creating, setCreating] = useState(false);
	const [order, placeOrder, placing] = useActionState(placeTestOrder, null);

	useEffect(() => {
		let live = true;
		listAutomations(baseUrl, initialSession, refreshWorkspaceSession).then(
			(result) => {
				if (!live) return;
				setAutomations(result.automations);
				setSession(result.session);
			},
			(failure: Error) => live && setError(failure.message)
		);
		return () => {
			live = false;
		};
	}, [baseUrl, initialSession]);

	async function create() {
		setCreating(true);
		setError(null);
		try {
			const name = `Automation ${new Date().toLocaleString('en-GB', { dateStyle: 'short', timeStyle: 'short' })}`;
			const created = await createAutomation(baseUrl, session, refreshWorkspaceSession, name);
			setSession(created.session);
			router.push(`/automations/${encodeURIComponent(created.id)}`);
		} catch (failure) {
			setError((failure as Error).message);
			setCreating(false);
		}
	}

	return (
		<>
			<header className="page-head">
				<div>
					<h1>Automations</h1>
					<p>Workflows that run when something happens in your shop. Each one opens in the KilasFlow editor.</p>
				</div>
				{canEdit && (
					<div className="actions">
						<form action={placeOrder}>
							<button className="btn" type="submit" disabled={placing} data-testid="simulate-order">
								Place a test order
							</button>
						</form>
						<button className="btn btn-primary" type="button" onClick={create} disabled={creating} data-testid="new-automation">
							New automation
						</button>
					</div>
				)}
			</header>
			{order && (
				<p className={order.error ? 'notice notice-error' : 'notice'} role="status" data-testid="order-status">
					{order.message}
				</p>
			)}
			{error && (
				<p className="notice notice-error" role="alert">
					{error}
				</p>
			)}
			<section className="card">
				{automations === null ? (
					<p className="empty">Loading automations…</p>
				) : automations.length === 0 ? (
					<p className="empty">No automations yet.</p>
				) : (
					<ul className="list" data-testid="automation-list">
						{automations.map((automation) => (
							<li key={automation.id} data-testid="automation-row" data-workflow-id={automation.id}>
								<Link href={`/automations/${encodeURIComponent(automation.id)}`}>
									<span>{automation.name}</span>
									<span className={automation.active ? 'pill pill-on' : 'pill'}>{automation.active ? 'Active' : 'Draft'}</span>
								</Link>
							</li>
						))}
					</ul>
				)}
			</section>
		</>
	);
}

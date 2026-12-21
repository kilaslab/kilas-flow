import Link from 'next/link';
import { KilasFlowEditor } from '@kilaslab/flow-react';
import { AutomationTabs } from '@/components/tabs';
import { forPage, getOrderly, requireUser } from '@/lib/server';
import { refreshEditorSession } from '@/app/actions';

export default async function AutomationPage({ params }: { params: Promise<{ id: string }> }) {
	const { id } = await params;
	const user = await requireUser();
	const orderly = getOrderly();
	const tenant = orderly.tenantOf(user);
	// A 404 for an automation outside this user's folder or tenant: the
	// session is minted only after the host's own check.
	const [name, session] = await forPage(() => Promise.all([orderly.automationName(user, id), orderly.editorSession(user, id)]));
	return (
		<>
			<header className="page-head">
				<div>
					<p>
						<Link href="/automations">Automations</Link>
					</p>
					<h1 data-testid="automation-name">{name}</h1>
				</div>
			</header>
			<AutomationTabs id={id} current="editor" />
			{/* A client component rendered from the server: the session is
			    plain data, and the refresher is a Server Function. */}
			<KilasFlowEditor
				className="frame"
				baseUrl={orderly.baseUrl}
				session={session}
				locale={tenant.locale}
				title={`${name} editor`}
				refreshSession={refreshEditorSession.bind(null, id)}
			/>
		</>
	);
}

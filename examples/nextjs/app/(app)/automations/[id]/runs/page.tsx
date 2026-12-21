import Link from 'next/link';
import { KilasFlowExecutions } from '@kilaslab/flow-react';
import { AutomationTabs } from '@/components/tabs';
import { forPage, getOrderly, requireUser } from '@/lib/server';
import { refreshEditorSession } from '@/app/actions';

export default async function RunsPage({ params }: { params: Promise<{ id: string }> }) {
	const { id } = await params;
	const user = await requireUser();
	const orderly = getOrderly();
	const tenant = orderly.tenantOf(user);
	// One workflow session opens both the editor and its run history.
	const [name, session] = await forPage(() => Promise.all([orderly.automationName(user, id), orderly.editorSession(user, id)]));
	return (
		<>
			<header className="page-head">
				<div>
					<p>
						<Link href="/automations">Automations</Link>
					</p>
					<h1>{name}</h1>
				</div>
			</header>
			<AutomationTabs id={id} current="runs" />
			<KilasFlowExecutions
				className="frame"
				baseUrl={orderly.baseUrl}
				session={session}
				locale={tenant.locale}
				title={`${name} runs`}
				refreshSession={refreshEditorSession.bind(null, id)}
			/>
		</>
	);
}

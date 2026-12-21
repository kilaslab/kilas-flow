import { KilasFlowDatastore } from '@kilaslab/flow-react';
import { getOrderly, requireUser } from '@/lib/server';
import { refreshOrdersSession } from '@/app/actions';

export default async function OrdersPage() {
	const user = await requireUser();
	const orderly = getOrderly();
	const tenant = orderly.tenantOf(user);
	// A datastore session: this one table, read-only for a viewer.
	const session = await orderly.ordersSession(user);
	return (
		<>
			<header className="page-head">
				<div>
					<h1>Orders</h1>
					<p>The orders table your automations write to, in KilasFlow&apos;s data table grid.</p>
				</div>
			</header>
			<KilasFlowDatastore
				className="frame"
				baseUrl={orderly.baseUrl}
				session={session}
				locale={tenant.locale}
				title="Orders table"
				refreshSession={refreshOrdersSession}
			/>
		</>
	);
}

import { Automations } from '@/components/automations';
import { getOrderly, requireUser } from '@/lib/server';

export default async function AutomationsPage() {
	const user = await requireUser();
	const orderly = getOrderly();
	// Minted on the server for this user's folder; the page only ever holds this token.
	const session = await orderly.workspaceSession(user);
	return <Automations baseUrl={orderly.baseUrl} initialSession={session} canEdit={user.role === 'admin'} />;
}

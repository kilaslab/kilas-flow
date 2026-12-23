import { redirect } from '@sveltejs/kit';

import { readSetup } from '#lib/dashboard/auth-mode.js';

// The root has no page of its own: a first visit lands on the workflow list,
// the product's home (FEAT-p01rcw). The instance's status and version live
// under Settings → About this instance. A new server has nothing to list yet,
// so its first visit goes straight to the owner account instead of showing an
// empty app on the way. With authentication on, the dashboard layout sends a
// signed-out visitor on to /login from there.
export async function load() {
	redirect(307, (await readSetup())?.state === 'new' ? '/setup' : '/app/workflows');
}

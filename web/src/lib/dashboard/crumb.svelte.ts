/**
 * What the breadcrumb calls the thing a detail page shows. The page knows the
 * name (a table's, a run's workflow) and the shell draws the trail, so the page
 * leaves it here; the id is what the shell falls back to until it does.
 */
let held = $state<{ id: string; name: string } | null>(null);

export function nameCrumb(id: string, name: string): void {
	held = { id, name };
}

export function crumbName(id: string): string | null {
	return held?.id === id ? held.name : null;
}

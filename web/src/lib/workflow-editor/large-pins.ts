/** The most a request to the API may hold, and what of it the rest of the request gets. */
const LARGEST_REQUEST = 1024 * 1024;
const REST = 16 * 1024;

/**
 * An n8n export as it can be sent: one that is too large for a request loses its pinned
 * data, which is a convenience for trying the workflow out and nearly always what made
 * it large. The names stay, without the data, and the server's report says for each
 * that it was left out. Anything else, and an export that is small enough, is itself.
 */
export function withoutLargePins(workflow: unknown, largest: number = LARGEST_REQUEST - REST): unknown {
	if (typeof workflow !== 'object' || workflow === null || Array.isArray(workflow)) return workflow;
	const { pinData } = workflow as { pinData?: unknown };
	if (typeof pinData !== 'object' || pinData === null || Array.isArray(pinData)) return workflow;
	if (new TextEncoder().encode(JSON.stringify(workflow)).length <= largest) return workflow;
	return { ...workflow, pinData: Object.fromEntries(Object.keys(pinData).map((name) => [name, null])) };
}

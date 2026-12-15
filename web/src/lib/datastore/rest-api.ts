// The REST API a data table can be served as (GET
// /datastores/{id}/endpoint-workflow). The server writes the workflow; this
// module holds the two rules the dialog says before asking it.

/** Where the API is served, as the server derives it from the table's name. */
export function suggestedResource(tableName: string): string {
	let out = '';
	let hyphen = false;
	for (const raw of tableName) {
		if (out.length >= 40) break;
		// Only A-Z are lowered, as the server does: a full lowering can turn
		// one letter into two (İ), and the two rules would then disagree.
		const char = raw >= 'A' && raw <= 'Z' ? raw.toLowerCase() : raw;
		if ((char >= 'a' && char <= 'z') || (char >= '0' && char <= '9')) {
			if (hyphen && out.length > 0) out += '-';
			hyphen = false;
			out += char;
		} else {
			hyphen = true;
		}
	}
	out = out.replace(/^[^a-z]+/, '').slice(0, 40).replace(/-+$/, '');
	return out === '' ? 'rows' : out;
}

const RESOURCE = /^[a-z][a-z0-9-]{0,39}$/;

/** Whether a typed path segment is one the server takes; empty means "derive it". */
export function resourceIsValid(value: string): boolean {
	return value === '' || RESOURCE.test(value);
}

/** The query for the draft: only what differs from the server's defaults. */
export function draftParams(resource: string, requireKey: boolean): { resource?: string; authentication?: 'none' } {
	return {
		...(resource.trim() !== '' ? { resource: resource.trim() } : {}),
		...(requireKey ? {} : { authentication: 'none' as const })
	};
}

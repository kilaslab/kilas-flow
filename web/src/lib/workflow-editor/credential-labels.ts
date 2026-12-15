import type { CredentialResource } from '#lib/api/generated/models/index.js';

/** What a picker needs of a credential to name it. */
export type CredentialNaming = Pick<CredentialResource, 'id' | 'name' | 'allowedDomains' | 'connectedAs' | 'createdAt'>;

/**
 * A name as a native `<option>` shows it: ends trimmed and inner runs of
 * whitespace collapsed to one space. Two names that are equal in this form
 * read the same in the picker.
 */
function shown(name: string): string {
	return name.normalize('NFC').trim().replace(/\s+/g, ' ');
}

/** Oldest first, then by id, so ties come out the same way every load. */
function byCreation(a: CredentialNaming, b: CredentialNaming): number {
	// The server's timestamps drop trailing zeros from the fraction, so their
	// strings do not sort as times do. Parse them instead.
	const at = (candidate: CredentialNaming) => {
		const time = Date.parse(candidate.createdAt ?? '');
		return Number.isNaN(time) ? Number.POSITIVE_INFINITY : time;
	};
	const delta = at(a) - at(b);
	if (delta !== 0 && !Number.isNaN(delta)) return delta;
	return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
}

/**
 * The label each credential gets in a node's picker.
 *
 * Names are not unique (the API accepts two "Header auth" credentials of the
 * same type), and two identical options leave the user to guess. A name that
 * appears once is shown as it is. Each credential in a group that shares a name
 * gets one suffix, the first of these that tells every member of the group
 * apart: the hosts it may be sent to, the account it is connected as, then when
 * it was added. When none does (two made in the same minute, nothing else set),
 * they are numbered oldest first.
 *
 * A suffixed label can still read like another credential's own name (one
 * literally called "Key · #1"). Any labels that end up the same are numbered
 * again, so every credential in the result reads differently.
 *
 * `added` words the creation suffix, so the caller supplies its locale's date
 * format and phrasing. An empty string means it could not word that one.
 */
export function credentialOptionLabels(candidates: readonly CredentialNaming[], added: (createdAt: string) => string): Map<string, string> {
	const labels = new Map<string, string>();
	const groups = new Map<string, CredentialNaming[]>();
	for (const candidate of candidates) {
		const key = shown(candidate.name);
		groups.set(key, [...(groups.get(key) ?? []), candidate]);
	}
	for (const [name, group] of groups) {
		if (group.length === 1) {
			labels.set(group[0].id, group[0].name);
			continue;
		}
		const suffixes: ((candidate: CredentialNaming) => string)[] = [
			// The same hosts in another order are the same scope.
			(candidate) => [...(candidate.allowedDomains ?? [])].sort().join(', '),
			(candidate) => candidate.connectedAs ?? '',
			(candidate) => (candidate.createdAt ? added(candidate.createdAt) : '')
		];
		const telling = suffixes.find((suffix) => {
			const values = group.map((candidate) => shown(suffix(candidate)));
			return values.every((value) => value !== '') && new Set(values).size === values.length;
		});
		if (telling) {
			for (const candidate of group) labels.set(candidate.id, `${name} · ${telling(candidate)}`);
			continue;
		}
		[...group].sort(byCreation).forEach((candidate, position) => labels.set(candidate.id, `${name} · #${position + 1}`));
	}
	return withoutCollisions(candidates, labels);
}

/**
 * Numbers any labels that read the same, oldest first, until none do. Each
 * round lengthens every colliding label, so this ends within as many rounds
 * as there are labels.
 */
function withoutCollisions(candidates: readonly CredentialNaming[], labels: Map<string, string>): Map<string, string> {
	const byID = new Map(candidates.map((candidate) => [candidate.id, candidate]));
	for (let round = 0; round <= candidates.length; round++) {
		const readings = new Map<string, string[]>();
		for (const [id, label] of labels) {
			const key = shown(label);
			readings.set(key, [...(readings.get(key) ?? []), id]);
		}
		const clashes = [...readings.values()].filter((ids) => ids.length > 1);
		if (clashes.length === 0) break;
		for (const ids of clashes) {
			const ordered = ids.map((id) => byID.get(id)!).sort(byCreation);
			ordered.forEach((candidate, position) => labels.set(candidate.id, `${shown(labels.get(candidate.id)!)} (${position + 1})`));
		}
	}
	return labels;
}

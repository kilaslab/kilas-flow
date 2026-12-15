import type { CredentialResource } from '#lib/api/generated/models/index.js';

/** What a picker needs of a credential to name it. */
export type CredentialNaming = Pick<CredentialResource, 'id' | 'name' | 'allowedDomains' | 'connectedAs' | 'createdAt'>;

/**
 * The label each credential gets in a node's picker.
 *
 * Names are not unique (the API accepts two "Header auth" credentials of the
 * same type), and two identical options leave the user to guess. A name that
 * appears once is shown as it is. Each credential in a group that shares a name
 * gets one suffix, the first of these that tells every member of the group
 * apart: the hosts it may be sent to, the account it is connected as, then when
 * it was added. When none does (two made in the same minute, nothing else set),
 * they are numbered in the order they were made, which is stable across loads.
 *
 * `added` words the creation suffix, so the caller supplies its locale's date
 * format and phrasing.
 */
export function credentialOptionLabels(candidates: readonly CredentialNaming[], added: (createdAt: string) => string): Map<string, string> {
	const labels = new Map<string, string>();
	const groups = new Map<string, CredentialNaming[]>();
	for (const candidate of candidates) {
		const key = candidate.name.trim();
		groups.set(key, [...(groups.get(key) ?? []), candidate]);
	}
	for (const [name, group] of groups) {
		if (group.length === 1) {
			labels.set(group[0].id, group[0].name);
			continue;
		}
		const suffixes: ((candidate: CredentialNaming) => string)[] = [
			(candidate) => (candidate.allowedDomains ?? []).join(', '),
			(candidate) => candidate.connectedAs ?? '',
			(candidate) => (candidate.createdAt ? added(candidate.createdAt) : '')
		];
		const telling = suffixes.find((suffix) => {
			const values = group.map(suffix);
			return values.every((value) => value !== '') && new Set(values).size === values.length;
		});
		if (telling) {
			for (const candidate of group) labels.set(candidate.id, `${name} · ${telling(candidate)}`);
			continue;
		}
		const ordered = [...group].sort((a, b) => (a.createdAt ?? '').localeCompare(b.createdAt ?? '') || a.id.localeCompare(b.id));
		ordered.forEach((candidate, position) => labels.set(candidate.id, `${name} · #${position + 1}`));
	}
	return labels;
}

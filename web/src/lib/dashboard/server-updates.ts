import type { SecurityFaultResource, UpdatesOutputBody } from '#lib/api/generated/models/index.js';

/** What a person has to know about the version of their server, the most pressing first. */
export type UpdateState = 'unchecked' | 'faults' | 'newer' | 'not-a-release' | 'newest';

export function updateState(updates: UpdatesOutputBody): UpdateState {
	if (!updates.checkedAt) return 'unchecked';
	if (faultsOf(updates).length > 0) return 'faults';
	if (updates.newer) return 'newer';
	return updates.release ? 'newest' : 'not-a-release';
}

export const faultsOf = (updates: UpdatesOutputBody): SecurityFaultResource[] => updates.faults ?? [];

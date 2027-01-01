/**
 * What a tab keeps of a workflow's test chat across a reload: the session's id
 * and the ids of its runs. Never a message: those are read back from the runs,
 * so what the browser holds says nothing to anybody the server would refuse.
 */
export type KeptChat = { sessionId: string; runs: string[] };

export type ChatKeeper = {
	read: () => KeptChat | null;
	/** Null forgets the conversation. */
	write: (chat: KeptChat | null) => void;
};

/** Read defensively: storage is shared with every build that ran on this origin. */
export function parseKeptChat(raw: string | null): KeptChat | null {
	try {
		const value = JSON.parse(raw ?? 'null') as Partial<KeptChat> | null;
		if (typeof value?.sessionId !== 'string' || value.sessionId === '' || !Array.isArray(value.runs)) return null;
		return { sessionId: value.sessionId, runs: value.runs.filter((id) => typeof id === 'string') };
	} catch {
		return null;
	}
}

/**
 * The keeper of one workflow's chat, in this tab's sessionStorage. Without a
 * workflow id (the embedded editor gives none) nothing is kept, and a storage
 * that refuses only costs the reload its conversation.
 */
export function chatKeeper(workflowId: string, storage: () => Storage = () => sessionStorage): ChatKeeper | undefined {
	if (!workflowId) return undefined;
	const key = `kilasflow.chat-session.${workflowId}`;
	return {
		read: () => {
			try {
				return parseKeptChat(storage().getItem(key));
			} catch {
				return null;
			}
		},
		write: (chat) => {
			try {
				if (chat) storage().setItem(key, JSON.stringify(chat));
				else storage().removeItem(key);
			} catch {
				// See above.
			}
		}
	};
}

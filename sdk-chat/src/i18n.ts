import type { ChatI18n } from './types.js';

/** The English strings every `i18n` override is merged over. */
export const defaultI18n: Readonly<ChatI18n> = Object.freeze({
	title: 'Chat',
	subtitle: 'Ask a question and we will answer here.',
	inputPlaceholder: 'Write a message…',
	getStarted: 'Start a conversation',
	send: 'Send message',
	openChat: 'Open chat',
	closeChat: 'Close chat',
	newConversation: 'New conversation',
	copy: 'Copy',
	copyReply: 'Copy reply',
	copied: 'Copied',
	copyFailed: 'Could not copy',
	retry: 'Retry',
	attachFiles: 'Attach files',
	removeFile: 'Remove {name}',
	fileTypeNotAllowed: '{name} is not a file type this chat accepts.',
	fileTooLarge: '{name} is larger than {size}.',
	attachedFiles: 'Attached files',
	typing: 'Writing a reply…',
	replyReceived: 'Reply received',
	noReply: 'The chat sent no reply.',
	loadingConversation: 'Loading the conversation…',
	messagesLabel: 'Conversation',
	youSaid: 'You:',
	botSaid: 'Reply:',
	poweredBy: 'Powered by KilasFlow',
	errorNetwork: 'The chat could not be reached. Check your connection and try again.',
	errorUnauthorized: 'This chat needs you to sign in before it can answer.',
	errorForbidden: 'You do not have access to this chat.',
	errorNotFound: 'This chat is not available right now.',
	errorTooLarge: 'The message or its files are too large to send.',
	errorUnsupportedMedia: 'This chat does not accept one of the files you attached.',
	errorRateLimited: 'Too many messages in a short time. Wait a moment, then try again.',
	errorServer: 'Something went wrong on our side. Try again in a moment.',
	errorInvalidResponse: 'The reply could not be read.',
	errorReply: 'The reply stopped because of an error.',
	errorGeneric: 'Something went wrong. Try again.'
});

/**
 * The strings in effect: the defaults with every string-valued override on
 * top. A non-string override (a number, `null` from a hand-written JSON
 * config) is ignored rather than shown as "null".
 */
export function resolveI18n(overrides: Partial<ChatI18n> | undefined): ChatI18n {
	const resolved: ChatI18n = { ...defaultI18n };
	if (!overrides || typeof overrides !== 'object') return resolved;
	for (const key of Object.keys(defaultI18n) as (keyof ChatI18n)[]) {
		const value: unknown = overrides[key];
		if (typeof value === 'string') resolved[key] = value;
	}
	return resolved;
}

/** Replaces `{name}`-style placeholders; an unknown placeholder is left as written. */
export function format(template: string, values: Record<string, string>): string {
	return template.replace(/\{(\w+)\}/g, (match, key: string) =>
		Object.prototype.hasOwnProperty.call(values, key) ? (values[key] ?? match) : match
	);
}

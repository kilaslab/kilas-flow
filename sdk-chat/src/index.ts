/**
 * `@kilaslab/flow-chat`: the browser chat widget for KilasFlow's Chat Trigger.
 *
 * - {@link createChat} mounts the widget from script and returns its controls.
 * - {@link defineChatElement} registers `<kilasflow-chat>` (the `./element`
 *   entry does so on import).
 * - {@link sendMessage}, {@link loadPreviousSession} and
 *   {@link readNdjsonStream} speak the trigger's protocol without any UI.
 *
 * Importing this entry has no side effects and touches no DOM until a
 * function is called, so it is safe to import during server rendering.
 */
export { createChat } from './widget.js';
export { CHAT_ELEMENT_ATTRIBUTES, defineChatElement, type KilasFlowChatElement } from './custom-element.js';
export {
	ChatRequestError,
	loadPreviousSession,
	readNdjsonStream,
	sendMessage,
	type ChatHistoryMessage,
	type ChatReply,
	type ChatReplyMessage,
	type ChatRequestOptions,
	type SendMessageInput,
	type SendMessageOptions
} from './protocol.js';
export { defaultI18n, indonesianI18n } from './i18n.js';
export type {
	ChatConnectionOptions,
	ChatErrorInfo,
	ChatEvent,
	ChatHandle,
	ChatI18n,
	ChatMode,
	ChatOptions,
	ChatStorage,
	ChatTheme
} from './types.js';

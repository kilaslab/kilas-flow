/**
 * The public types of `@kilaslab/flow-chat`.
 *
 * Every option is optional except `webhookUrl`, and every default is the one
 * documented on the field, so a host page can start from
 * `createChat({ webhookUrl })` and add only what it needs.
 */

/** How the widget is laid out. */
export type ChatMode = 'window' | 'fullscreen';

/** The colour scheme. `auto` follows the visitor's `prefers-color-scheme`. */
export type ChatTheme = 'light' | 'dark' | 'auto';

/**
 * Where the conversation's session id is kept between page loads, when
 * `loadPreviousSession` is on (otherwise it is kept nowhere). The key is
 * derived from the webhook URL, so two chats on one page keep separate
 * sessions. When the browser refuses the storage (a sandboxed frame, blocked
 * site data), the widget falls back to `memory` without failing.
 */
export type ChatStorage = 'local' | 'session' | 'memory';

/**
 * Every string the widget shows or announces. Pass a partial object as
 * `i18n` to translate or reword any of them; the rest keep their English
 * defaults. `{name}` and `{size}` are replaced where a string names them.
 */
export interface ChatI18n {
	/** Heading of the panel and of the welcome screen. */
	title: string;
	/** Line under the title. An empty string hides it. */
	subtitle: string;
	/** Placeholder of the message box. */
	inputPlaceholder: string;
	/** Label of the welcome screen's button. */
	getStarted: string;
	/** Accessible name of the send button. */
	send: string;
	/** Accessible name of the round button that opens the window. */
	openChat: string;
	/** Accessible name of the buttons that close the window. */
	closeChat: string;
	/** Accessible name of the header's "new conversation" button. */
	newConversation: string;
	/** Label of a reply's copy button. */
	copy: string;
	/** Accessible name of a reply's copy button. */
	copyReply: string;
	/** What the copy button reads for a moment after copying. */
	copied: string;
	/** What the copy button reads when the browser refused the clipboard. */
	copyFailed: string;
	/** Label of an error's retry button. */
	retry: string;
	/** Accessible name of the attach button. */
	attachFiles: string;
	/** Accessible name of a file chip's remove button; `{name}` is the file. */
	removeFile: string;
	/** Notice when a picked file's type is not allowed; `{name}` is the file. */
	fileTypeNotAllowed: string;
	/** Notice when a picked file is over the limit; `{name}`, `{size}` the limit. */
	fileTooLarge: string;
	/** Heading of the files listed in a sent message, for screen readers. */
	attachedFiles: string;
	/** Announced while a reply is on its way. */
	typing: string;
	/**
	 * Announced when a streamed reply has finished arriving. A reply that
	 * arrives whole is read out by the message log instead.
	 */
	replyReceived: string;
	/** Shown (and so read out by the message log) when the workflow answered with no text at all. */
	noReply: string;
	/** Announced while a previous conversation is being loaded. */
	loadingConversation: string;
	/** Accessible label of the message list. */
	messagesLabel: string;
	/** Prefix read before the visitor's own messages, for screen readers. */
	youSaid: string;
	/** Prefix read before replies, for screen readers. */
	botSaid: string;
	/** Text of the optional footer link (`showPoweredBy`). */
	poweredBy: string;
	/** The request could not be sent or the connection dropped. */
	errorNetwork: string;
	/** The server answered 401. */
	errorUnauthorized: string;
	/** The server answered 403. */
	errorForbidden: string;
	/** The server answered 404. */
	errorNotFound: string;
	/** The server answered 413. */
	errorTooLarge: string;
	/** The server answered 415. */
	errorUnsupportedMedia: string;
	/** The server answered 429. */
	errorRateLimited: string;
	/** The chat takes no messages, because its workspace has no runs left this month. */
	errorUnavailable: string;
	/** The server answered 5xx. */
	errorServer: string;
	/** A reply that is neither JSON, text nor a stream the widget understands. */
	errorInvalidResponse: string;
	/** A streamed reply that ended with an error chunk. */
	errorReply: string;
	/** Any other failure. */
	errorGeneric: string;
}

/**
 * How a request reaches the Chat Trigger. Shared by the widget and by the
 * headless helpers (`sendMessage`, `loadPreviousSession`).
 */
export interface ChatConnectionOptions {
	/**
	 * The Chat Trigger's URL: an absolute `http(s)` URL, or a root-relative
	 * path (`/webhook/…`) on the page's own origin. Required.
	 */
	webhookUrl: string;
	/** Extra request headers, sent with every request. */
	headers?: Record<string, string>;
	/**
	 * A bearer token sent as `Authorization: Bearer <token>`, or a function
	 * that returns one. A function is called (and awaited) before every
	 * request, so it can hand out a fresh short-lived token each time. It wins
	 * over an `Authorization` entry in `headers`.
	 */
	authToken?: string | (() => string | Promise<string>);
	/**
	 * Passed to `fetch`. Default `'omit'`: an embed on another site sends no
	 * cookies. The hosted page uses `'same-origin'`, so a KilasFlow session
	 * cookie or the browser's basic-auth credentials reach the trigger.
	 */
	credentials?: RequestCredentials;
	/** Body key that carries the session id. Default `sessionId`. */
	chatSessionKey?: string;
	/** Body key that carries the message text. Default `chatInput`. */
	chatInputKey?: string;
}

/** Options of `createChat` and of the `<kilasflow-chat>` element. */
export interface ChatOptions extends ChatConnectionOptions {
	/**
	 * Where the widget is mounted: an element, or a selector for one. Default
	 * `document.body`. In `fullscreen` mode the widget fills this element.
	 */
	target?: Element | string;
	/**
	 * `window` (default) is a round button in the bottom-right corner that
	 * opens a floating panel; below 480 px of viewport width the open panel
	 * fills the screen. `fullscreen` fills `target`.
	 */
	mode?: ChatMode;
	/** Show a start screen with the title, subtitle and `getStarted`. Default false. */
	showWelcomeScreen?: boolean;
	/** Messages shown as replies at the start. They are never sent to the server. */
	initialMessages?: string[];
	/**
	 * Keep the session id in `storage`, and when one is stored, fetch its
	 * history from the trigger on start and show it, so a returning visitor
	 * continues their conversation. Default false: the session id lives only
	 * as long as this mount, so a reload, a remount or the next person on a
	 * shared device starts a fresh conversation the agent cannot continue.
	 */
	loadPreviousSession?: boolean;
	/** Strings to override; see {@link ChatI18n}. */
	i18n?: Partial<ChatI18n>;
	/** Read replies as a newline-delimited JSON stream. Default false. */
	streaming?: boolean;
	/** Show the attach button. Default false. */
	allowFileUploads?: boolean;
	/**
	 * Allowed file types, comma-separated in the syntax of an `<input
	 * accept>`: MIME types (`image/png`), wildcards (`image/*`) and extensions
	 * (`.pdf`). Empty allows every type. The server checks again.
	 */
	allowedFilesMimeTypes?: string;
	/** Refuse a picked file larger than this many bytes. The server checks again. */
	maxFileSizeBytes?: number;
	/** Sent as `metadata` with every message. */
	metadata?: Record<string, unknown>;
	/** Colour scheme. Default `auto`. */
	theme?: ChatTheme;
	/**
	 * CSS added inside the widget's shadow root after its own, so it can
	 * restyle the internals. Prefer the `--kf-chat-*` properties and `::part()`
	 * from the host page where they suffice.
	 */
	customCss?: string;
	/**
	 * Where the session id persists when `loadPreviousSession` is on. Default
	 * `local`. Ignored otherwise: the id is then never written anywhere.
	 */
	storage?: ChatStorage;
	/** Show a small "Powered by KilasFlow" footer link. Default false. */
	showPoweredBy?: boolean;
	/**
	 * Show the server's own explanation under an error message: the `detail`
	 * (or `message`) of a 4xx JSON answer, and the content of a streamed
	 * `error` chunk. Default false, because that text is written for the
	 * workflow's author, not for visitors, and can name internals; the visitor
	 * sees only the plain message for the failure. A 5xx explanation is never
	 * shown. Either way the text reaches `onEvent` as `error.detail`.
	 */
	showErrorDetails?: boolean;
	/**
	 * Called for analytics hooks. An exception thrown here is logged and does
	 * not affect the chat.
	 */
	onEvent?: (event: ChatEvent) => void;
}

/** What `onEvent` receives. */
export type ChatEvent =
	| { type: 'open' }
	| { type: 'close' }
	| { type: 'send'; sessionId: string; text: string; files: number }
	| { type: 'reply'; sessionId: string; text: string }
	| { type: 'error'; sessionId: string; error: ChatErrorInfo };

/** The failure an `error` event describes. */
export interface ChatErrorInfo {
	/**
	 * What failed. `http`: the trigger answered with an error status.
	 * `network`: no answer arrived. `auth`: the `authToken` function threw.
	 * `invalid-response`: a reply in a format the chat does not read. `reply`:
	 * a streamed reply ended with an error chunk. `history`: the previous
	 * conversation could not be loaded. `unknown`: anything else, usually a
	 * configuration mistake such as an invalid header name (also logged).
	 */
	kind: 'http' | 'network' | 'auth' | 'invalid-response' | 'reply' | 'history' | 'unknown';
	/** The HTTP status, for `http` failures. */
	status?: number;
	/** The server's own explanation, when it sent one. */
	detail?: string;
	/**
	 * The server's name for the failure, when it sent one: `rate_limited`, or
	 * `monthly_execution_limit_reached` once the workspace has used its runs for
	 * the month.
	 */
	code?: string;
}

/** Controls a mounted chat. Returned by `createChat`. */
export interface ChatHandle {
	/** Opens the window. Does nothing in `fullscreen` mode. */
	open(): void;
	/** Closes the window. Does nothing in `fullscreen` mode. */
	close(): void;
	/** Opens the window if it is closed, otherwise closes it. */
	toggle(): void;
	/** Aborts any reply in progress and removes the widget. */
	destroy(): void;
	/**
	 * Starts a new conversation: aborts any reply in progress, clears the
	 * messages (the initial ones stay) and rotates the session id.
	 */
	newSession(): void;
	/**
	 * Sends `text` as if the visitor had typed it. Ignored while a reply is in
	 * progress or after `destroy`. Resolves when the reply has finished,
	 * successfully or not; it never rejects.
	 */
	send(text: string): Promise<void>;
	/** The element that carries the widget's shadow root. */
	readonly element: HTMLElement;
}

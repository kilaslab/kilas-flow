/**
 * `<kilasflow-chat>`: the widget as a custom element, for pages that would
 * rather write HTML than JavaScript.
 *
 * ```html
 * <script type="module" src="https://kf.example.com/chat-widget/v1/element.js"></script>
 * <kilasflow-chat webhook-url="https://kf.example.com/webhook/support" title="Support"></kilasflow-chat>
 * ```
 */
import { oneOf } from './options.js';
import type { ChatHandle, ChatI18n, ChatOptions } from './types.js';
import { ChatWidget } from './widget.js';

/** The attributes the element reads; everything else goes through `.options`. */
export const CHAT_ELEMENT_ATTRIBUTES = [
	'webhook-url',
	'mode',
	'title',
	'subtitle',
	'placeholder',
	'streaming',
	'load-previous-session',
	'show-welcome-screen',
	'theme'
] as const;

/** The element's own surface, on top of HTMLElement's. */
export interface KilasFlowChatElement extends HTMLElement {
	/**
	 * Options the attributes do not cover (`headers`, `authToken`,
	 * `initialMessages`, `onEvent`, …). An attribute that is present wins over
	 * the same option here. Setting this remounts the chat.
	 */
	options: Partial<ChatOptions>;
	/** The mounted chat's controls, or null while no webhook URL is set. */
	readonly chat: ChatHandle | null;
}

/**
 * Registers the element under `tagName` (default `kilasflow-chat`) and returns
 * its constructor. Calling it again for a name that is already defined returns
 * the existing definition instead of throwing, so two scripts that both load
 * the widget do not break each other.
 */
export function defineChatElement(tagName = 'kilasflow-chat'): CustomElementConstructor {
	const existing = customElements.get(tagName);
	if (existing) return existing;
	// Built here rather than at module level: `class … extends HTMLElement`
	// would throw on import wherever there is no DOM (server rendering), and a
	// constructor can only be registered under one name.
	class Element extends HTMLElement implements KilasFlowChatElement {
		static readonly observedAttributes = CHAT_ELEMENT_ATTRIBUTES;

		#options: Partial<ChatOptions> = {};
		#widget: ChatWidget | null = null;
		#scheduled = false;
		/** Attributes or options changed since the chat was mounted. */
		#dirty = true;

		constructor() {
			super();
			// A framework can set `.options` on the element before this script
			// has defined it. That value sits on the instance and would hide the
			// accessor below, so it is taken over and passed through the setter.
			if (Object.prototype.hasOwnProperty.call(this, 'options')) {
				const early = (this as { options?: Partial<ChatOptions> }).options;
				delete (this as { options?: Partial<ChatOptions> }).options;
				this.options = early ?? {};
			}
		}

		get options(): Partial<ChatOptions> {
			return this.#options;
		}

		set options(value: Partial<ChatOptions>) {
			this.#options = value && typeof value === 'object' ? value : {};
			this.#dirty = true;
			this.#schedule();
		}

		get chat(): ChatHandle | null {
			return this.#widget?.handle ?? null;
		}

		connectedCallback(): void {
			this.#schedule();
		}

		disconnectedCallback(): void {
			// Deferred like a mount: moving the element elsewhere in the page
			// disconnects and reconnects it in one go, and that should not cost
			// the visitor their conversation. Only an element still detached when
			// the microtask runs is torn down.
			this.#schedule();
		}

		attributeChangedCallback(name: string, previous: string | null, next: string | null): void {
			if (previous === next) return;
			// The colour scheme can follow the host page's own dark-mode toggle
			// without a remount; every other attribute rebuilds the chat.
			if (name === 'theme' && this.#widget) {
				this.#widget.setTheme(oneOf(next, ['light', 'dark', 'auto'], 'auto'));
				return;
			}
			this.#dirty = true;
			this.#schedule();
		}

		/** Coalesces a burst of attribute writes (a framework setting several) into one mount. */
		#schedule(): void {
			if (this.#scheduled) return;
			this.#scheduled = true;
			queueMicrotask(() => {
				this.#scheduled = false;
				this.#mount();
			});
		}

		#mount(): void {
			if (!this.isConnected) {
				this.#widget?.destroy();
				this.#widget = null;
				this.#dirty = true;
				return;
			}
			if (this.#widget && !this.#dirty) return;
			this.#dirty = false;
			this.#widget?.destroy();
			this.#widget = null;
			const options = this.#resolvedOptions();
			// Without a URL there is nothing to talk to yet; the attribute or the
			// options may still arrive.
			if (!options.webhookUrl) return;
			try {
				this.#widget = new ChatWidget(options as ChatOptions, this);
			} catch (error) {
				// A lifecycle callback has no caller to throw to.
				console.error('[kilasflow-chat] the chat could not be mounted:', error);
			}
		}

		#resolvedOptions(): Partial<ChatOptions> {
			const options: Partial<ChatOptions> = { ...this.#options };
			const i18n: Partial<ChatI18n> = { ...this.#options.i18n };
			const text = (name: string) => this.getAttribute(name);
			const flag = (name: string) => (this.hasAttribute(name) ? this.getAttribute(name) !== 'false' : undefined);

			const webhookUrl = text('webhook-url');
			if (webhookUrl !== null) options.webhookUrl = webhookUrl;
			const mode = text('mode');
			if (mode !== null) options.mode = oneOf(mode, ['window', 'fullscreen'], 'window');
			const theme = text('theme');
			if (theme !== null) options.theme = oneOf(theme, ['light', 'dark', 'auto'], 'auto');
			const title = text('title');
			if (title !== null) i18n.title = title;
			const subtitle = text('subtitle');
			if (subtitle !== null) i18n.subtitle = subtitle;
			const placeholder = text('placeholder');
			if (placeholder !== null) i18n.inputPlaceholder = placeholder;
			const streaming = flag('streaming');
			if (streaming !== undefined) options.streaming = streaming;
			const loadPrevious = flag('load-previous-session');
			if (loadPrevious !== undefined) options.loadPreviousSession = loadPrevious;
			const welcome = flag('show-welcome-screen');
			if (welcome !== undefined) options.showWelcomeScreen = welcome;

			options.i18n = i18n;
			// The element is the host: a target in `.options` would mount a
			// second chat somewhere else.
			delete options.target;
			return options;
		}
	}
	customElements.define(tagName, Element);
	return Element;
}

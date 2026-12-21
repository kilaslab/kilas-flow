/**
 * `<kilasflow-chat>`: the widget as a custom element, for pages that would
 * rather write HTML than JavaScript.
 *
 * ```html
 * <script type="module" src="https://kf.example.com/chat-widget/v1/element.js"></script>
 * <kilasflow-chat webhook-url="https://kf.example.com/webhook/support" title="Support"></kilasflow-chat>
 * ```
 */
import { isElement, oneOf } from './options.js';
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
];
/**
 * Registers the element under `tagName` (default `kilasflow-chat`) and returns
 * its constructor. Calling it again for a name that is already defined returns
 * the existing definition instead of throwing, so two scripts that both load
 * the widget do not break each other.
 */
export function defineChatElement(tagName = 'kilasflow-chat') {
    const existing = customElements.get(tagName);
    if (existing)
        return existing;
    // Built here rather than at module level: `class … extends HTMLElement`
    // would throw on import wherever there is no DOM (server rendering), and a
    // constructor can only be registered under one name.
    class Element extends HTMLElement {
        static observedAttributes = CHAT_ELEMENT_ATTRIBUTES;
        #options = {};
        /**
         * The plain data of `#options` as it was when assigned. The caller's
         * objects are theirs to change in place, which would change
         * `#options` too; the next assignment is compared with this copy.
         */
        #assigned = {};
        #widget = null;
        #scheduled = false;
        /** Attributes or options changed since the chat was mounted. */
        #dirty = true;
        constructor() {
            super();
            // A framework can set `.options` on the element before this script
            // has defined it. That value sits on the instance and would hide the
            // accessor below, so it is taken over and passed through the setter.
            if (Object.prototype.hasOwnProperty.call(this, 'options')) {
                const early = this.options;
                delete this.options;
                this.options = early ?? {};
            }
        }
        get options() {
            return this.#options;
        }
        set options(value) {
            const next = value && typeof value === 'object' ? value : {};
            // The same object again can only mean it was changed in place, and
            // comparing it with itself would never see the change.
            const changed = next === this.#options || !sameOptions(this.#assigned, next);
            // Kept even when equal: the mounted chat reads onEvent and authToken
            // from here, so the newest functions are the ones called.
            this.#options = next;
            this.#assigned = copyData(next);
            if (!changed)
                return;
            this.#dirty = true;
            this.#schedule();
        }
        get chat() {
            return this.#widget?.handle ?? null;
        }
        connectedCallback() {
            this.#schedule();
        }
        disconnectedCallback() {
            // Deferred like a mount: moving the element elsewhere in the page
            // disconnects and reconnects it in one go, and that should not cost
            // the visitor their conversation. Only an element still detached when
            // the microtask runs is torn down.
            this.#schedule();
        }
        attributeChangedCallback(name, previous, next) {
            if (previous === next)
                return;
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
        #schedule() {
            if (this.#scheduled)
                return;
            this.#scheduled = true;
            queueMicrotask(() => {
                this.#scheduled = false;
                this.#mount();
            });
        }
        #mount() {
            if (!this.isConnected) {
                this.#widget?.destroy();
                this.#widget = null;
                this.#dirty = true;
                return;
            }
            if (this.#widget && !this.#dirty)
                return;
            this.#dirty = false;
            this.#widget?.destroy();
            this.#widget = null;
            const options = this.#resolvedOptions();
            // Without a URL there is nothing to talk to yet; the attribute or the
            // options may still arrive.
            if (!options.webhookUrl)
                return;
            try {
                this.#widget = new ChatWidget(options, this);
            }
            catch (error) {
                // A lifecycle callback has no caller to throw to.
                console.error('[kilasflow-chat] the chat could not be mounted:', error);
            }
        }
        #resolvedOptions() {
            const options = { ...this.#options };
            const i18n = { ...this.#options.i18n };
            const text = (name) => this.getAttribute(name);
            const flag = (name) => (this.hasAttribute(name) ? this.getAttribute(name) !== 'false' : undefined);
            const webhookUrl = text('webhook-url');
            if (webhookUrl !== null)
                options.webhookUrl = webhookUrl;
            const mode = text('mode');
            if (mode !== null)
                options.mode = oneOf(mode, ['window', 'fullscreen'], 'window');
            const theme = text('theme');
            if (theme !== null)
                options.theme = oneOf(theme, ['light', 'dark', 'auto'], 'auto');
            const title = text('title');
            if (title !== null)
                i18n.title = title;
            const subtitle = text('subtitle');
            if (subtitle !== null)
                i18n.subtitle = subtitle;
            const placeholder = text('placeholder');
            if (placeholder !== null)
                i18n.inputPlaceholder = placeholder;
            const streaming = flag('streaming');
            if (streaming !== undefined)
                options.streaming = streaming;
            const loadPrevious = flag('load-previous-session');
            if (loadPrevious !== undefined)
                options.loadPreviousSession = loadPrevious;
            const welcome = flag('show-welcome-screen');
            if (welcome !== undefined)
                options.showWelcomeScreen = welcome;
            options.i18n = i18n;
            // The element is the host: a target in `.options` would mount a
            // second chat somewhere else.
            delete options.target;
            // Read through on every call, so a new handler or token source set
            // with `.options` takes effect without a remount.
            options.onEvent = (event) => {
                const handler = this.#options.onEvent;
                if (typeof handler === 'function')
                    handler(event);
            };
            options.authToken = (() => {
                const token = this.#options.authToken;
                return typeof token === 'function' ? token() : token;
            });
            return options;
        }
    }
    customElements.define(tagName, Element);
    return Element;
}
/** Options read live by the mounted chat, so a change to them needs no remount. */
const LIVE_OPTIONS = new Set(['onEvent', 'authToken']);
/**
 * Whether two `.options` values would mount the same chat: every option but
 * the live ones equal, plain data (headers, metadata, i18n, initialMessages)
 * compared by content and anything else (an element target) by identity.
 */
export function sameOptions(previous, next) {
    const keys = new Set([...Object.keys(previous), ...Object.keys(next)]);
    for (const key of keys) {
        if (LIVE_OPTIONS.has(key))
            continue;
        if (!sameData(previous[key], next[key]))
            return false;
    }
    return true;
}
/** How deep options are compared and copied; no option is nested deeper. */
const MAX_DEPTH = 8;
function sameData(a, b, depth = 0) {
    if (Object.is(a, b))
        return true;
    // Deeper than any option is nested: a cycle, or nothing an option holds.
    if (depth > MAX_DEPTH || isElement(a) || isElement(b))
        return false;
    const aTime = dateValue(a);
    const bTime = dateValue(b);
    if (aTime !== undefined || bTime !== undefined)
        return aTime !== undefined && bTime !== undefined && Object.is(aTime, bTime);
    if (Array.isArray(a) || Array.isArray(b)) {
        if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length)
            return false;
        return a.every((entry, index) => sameData(entry, b[index], depth + 1));
    }
    if (!isPlainData(a) || !isPlainData(b))
        return false;
    const aKeys = Object.keys(a);
    if (aKeys.length !== Object.keys(b).length)
        return false;
    return aKeys.every((key) => Object.prototype.hasOwnProperty.call(b, key) && sameData(a[key], b[key], depth + 1));
}
/**
 * A copy of the plain data in `value` (arrays, plain objects, dates), to the
 * depth {@link sameData} compares; anything else is kept as it is.
 */
function copyData(value, depth = 0) {
    if (depth > MAX_DEPTH || isElement(value))
        return value;
    const time = dateValue(value);
    if (time !== undefined)
        return new Date(time);
    if (Array.isArray(value))
        return value.map((entry) => copyData(entry, depth + 1));
    if (!isPlainData(value))
        return value;
    const copy = {};
    for (const key of Object.keys(value))
        copy[key] = copyData(value[key], depth + 1);
    return copy;
}
/**
 * The time of a `Date`, from this realm or another (an iframe's), or
 * undefined for anything else. `getTime` checks for a real date itself, so a
 * look-alike with a forged `Symbol.toStringTag` is not one.
 */
function dateValue(value) {
    if (typeof value !== 'object' || value === null)
        return undefined;
    // Most values are not dates: tell them apart without throwing, which costs
    // far more than the check when an option holds thousands of objects.
    if (Object.prototype.toString.call(value) !== '[object Date]')
        return undefined;
    try {
        return Date.prototype.getTime.call(value);
    }
    catch {
        return undefined;
    }
}
/**
 * An object literal (or a JSON-parsed one), not a class instance, map or
 * element. One built in another realm (an iframe) counts: its prototype is
 * that realm's `Object.prototype`, which is not this one's but is likewise
 * the root of its chain.
 */
function isPlainData(value) {
    if (typeof value !== 'object' || value === null)
        return false;
    if (Object.prototype.toString.call(value) !== '[object Object]')
        return false;
    const proto = Object.getPrototypeOf(value);
    return proto === null || Object.getPrototypeOf(proto) === null;
}

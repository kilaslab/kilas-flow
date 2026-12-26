/**
 * The chat widget: its markup, its state and the conversation's lifecycle.
 *
 * Everything renders into an open shadow root, so the host page's CSS cannot
 * reach in and break it, and the host page restyles it only through the
 * documented `--kf-chat-*` properties and `::part()` names. Message content is
 * only ever written as text or as DOM nodes built from parsed markdown.
 *
 * One reply runs at a time. Each request takes a token; aborting (a new
 * conversation, destroy) advances the token, so anything a superseded reply
 * still delivers — a late stream chunk, a late error — is recognised as stale
 * and dropped instead of painting into a conversation that has moved on.
 */
import { el } from './dom.js';
import { fileAllowed, formatBytes } from './files.js';
import { format } from './i18n.js';
import { icon } from './icons.js';
import { renderMarkdown } from './markdown-dom.js';
import { isElement, oneOf, resolveOptions } from './options.js';
import { ChatRequestError, loadPreviousSession, sendMessage } from './protocol.js';
import { SessionStore } from './session.js';
import { STYLES } from './styles.js';
/** Mounts a chat and returns its controls. Throws a TypeError for an unusable `webhookUrl` or `target`. */
export function createChat(options) {
    return new ChatWidget(options).handle;
}
/** How close to the bottom (px) still counts as "reading the newest message". */
const STICK_THRESHOLD = 48;
/** How long a copy button says "Copied" before it reads "Copy" again (ms). */
const COPY_FEEDBACK_MS = 2000;
/**
 * How long the status region stays empty before a new announcement, so that
 * the same words twice in a row ("Copied", "Copied") are announced twice (ms).
 */
const ANNOUNCE_DELAY_MS = 100;
/** The longest server explanation shown under an error; the rest is cut. */
const MAX_DETAIL_LENGTH = 300;
export class ChatWidget {
    ownsPage;
    handle;
    options;
    doc;
    host;
    /** The host was created here (createChat) rather than handed in (the element). */
    ownsHost;
    shadow;
    session;
    ui;
    timers = new Set();
    messages = [];
    isOpen = false;
    activated = false;
    /** The visitor is past the welcome screen (or there never was one). */
    started = false;
    historyLoading = false;
    historyLoad = null;
    busy = false;
    destroyed = false;
    controller = null;
    replyToken = 0;
    pendingFiles = [];
    /** What the visitor sent, oldest first, for Up/Down recall. */
    sent = [];
    /** The index into `sent` the input currently shows, while recalling. */
    recall = null;
    /** `ownsPage`: the chat is the page, as on the hosted one, so its title is the page's heading. */
    constructor(options, host, ownsPage = false) {
        this.ownsPage = ownsPage;
        this.options = resolveOptions(options);
        if (host) {
            this.host = host;
            this.ownsHost = false;
        }
        else {
            const container = resolveTarget(this.options.target);
            this.host = container.ownerDocument.createElement('div');
            this.host.dataset.kilasflowChat = '';
            container.append(this.host);
            this.ownsHost = true;
        }
        this.doc = this.host.ownerDocument;
        this.shadow = this.host.shadowRoot ?? this.host.attachShadow({ mode: 'open' });
        this.shadow.replaceChildren();
        // Only a chat that shows a returning visitor their history keeps the
        // session id beyond this mount; see SessionStore.
        this.session = new SessionStore(this.options.webhookUrl, this.options.storage, this.options.loadPreviousSession);
        this.ui = this.build();
        for (const text of this.options.initialMessages)
            this.addMessage({ role: 'bot', text, initial: true });
        this.updateView();
        this.updateComposer();
        const handle = {
            open: () => this.open(),
            close: () => this.close(),
            toggle: () => (this.isOpen ? this.close() : this.open()),
            destroy: () => this.destroy(),
            newSession: () => this.newSession(),
            send: (text) => this.send(text),
            element: this.host
        };
        this.handle = Object.freeze(handle);
        // A full page is open from the start; a window starts when first opened,
        // so a page that never opens it never calls the trigger.
        if (this.options.mode === 'fullscreen')
            this.activate();
    }
    /** Applies a new colour scheme without rebuilding (the element's `theme` attribute). */
    setTheme(theme) {
        this.ui.root.dataset.theme = oneOf(theme, ['light', 'dark', 'auto'], 'auto');
    }
    open() {
        if (this.destroyed || this.options.mode !== 'window' || this.isOpen)
            return;
        const { root, panel } = this.ui;
        this.isOpen = true;
        root.toggleAttribute('data-open', true);
        panel.hidden = false;
        this.syncToggle();
        this.activate();
        this.focusEntry();
        this.scrollToBottom();
        this.emit({ type: 'open' });
    }
    close() {
        if (this.destroyed || !this.isOpen)
            return;
        const { root, panel, toggle } = this.ui;
        // Only a close that takes focus away from the visitor hands it back: a
        // close called by the page while they type elsewhere must not steal it.
        const hadFocus = this.shadow.activeElement !== null;
        this.isOpen = false;
        root.removeAttribute('data-open');
        panel.hidden = true;
        this.syncToggle();
        if (hadFocus)
            toggle?.focus();
        this.emit({ type: 'close' });
    }
    newSession() {
        if (this.destroyed)
            return;
        this.abortInFlight();
        for (const message of this.messages.filter((entry) => !entry.initial))
            this.removeMessage(message);
        this.session.rotate();
        this.recall = null;
        this.setTyping('off');
        this.updateView();
        this.updateComposer();
    }
    async send(text) {
        if (this.destroyed || typeof text !== 'string' || text.trim() === '')
            return;
        // A previous conversation goes above the new message, so it is loaded
        // (and waited for) before anything is sent.
        this.activate();
        if (this.historyLoad)
            await this.historyLoad;
        if (this.destroyed || this.busy)
            return;
        this.started = true;
        this.updateView();
        await this.dispatch({ text: text.trim(), files: [] });
    }
    destroy() {
        if (this.destroyed)
            return;
        this.destroyed = true;
        this.abortInFlight();
        for (const timer of this.timers)
            clearTimeout(timer);
        this.timers.clear();
        if (this.ownsHost)
            this.host.remove();
        else
            this.shadow.replaceChildren();
    }
    // ---------- Markup ----------
    build() {
        const { doc, options } = this;
        const t = options.i18n;
        const windowed = options.mode === 'window';
        // `title=""` stops the host element's own title attribute — the
        // element's `title` option is spelled that way — from showing as a
        // tooltip over the whole chat.
        const root = el(doc, 'div', { class: 'kf-root', attrs: { 'data-mode': options.mode, 'data-theme': options.theme, title: '' } });
        const title = this.ownsPage ? 'h1' : 'h2';
        const subtitle = t.subtitle ? el(doc, 'p', { class: 'kf-subtitle', text: t.subtitle }) : null;
        const newButton = iconButton(doc, 'compose', t.newConversation, 'kf-new');
        newButton.addEventListener('click', () => {
            this.newSession();
            this.focusEntry();
        });
        const closeButton = windowed ? iconButton(doc, 'close', t.closeChat, 'kf-close') : null;
        closeButton?.addEventListener('click', () => this.close());
        const header = el(doc, 'header', { class: 'kf-header', attrs: { part: 'header' } }, [
            avatar(doc),
            el(doc, 'div', { class: 'kf-heading' }, [el(doc, title, { class: 'kf-title', text: t.title, attrs: { id: 'kf-title' } }), subtitle]),
            el(doc, 'div', { class: 'kf-header-actions' }, [newButton, closeButton])
        ]);
        let welcome = null;
        let startButton = null;
        if (options.showWelcomeScreen) {
            startButton = el(doc, 'button', { class: 'kf-primary', text: t.getStarted, attrs: { type: 'button' } });
            startButton.addEventListener('click', () => this.start());
            // A heading, not a paragraph: the header's heading is hidden while
            // the welcome view shows, and the view still needs one.
            welcome = el(doc, 'div', { class: 'kf-welcome', attrs: { part: 'welcome' } }, [
                avatar(doc),
                el(doc, title, { class: 'kf-welcome-title', text: t.title }),
                t.subtitle ? el(doc, 'p', { class: 'kf-welcome-subtitle', text: t.subtitle }) : null,
                startButton
            ]);
        }
        const typingLabel = el(doc, 'span', { class: 'kf-sr-only', text: t.typing });
        const typing = el(doc, 'div', { class: 'kf-message kf-typing', attrs: { 'data-role': 'bot', hidden: '' } }, [
            el(doc, 'div', { class: 'kf-bubble' }, [dot(doc), dot(doc), dot(doc), typingLabel])
        ]);
        // Focusable so a keyboard user can scroll it; a log so new messages are
        // announced politely without moving focus.
        const messages = el(doc, 'div', { class: 'kf-messages', attrs: { part: 'messages', role: 'log', 'aria-live': 'polite', 'aria-label': t.messagesLabel, tabindex: '0' } }, [typing]);
        const input = el(doc, 'textarea', {
            class: 'kf-input',
            attrs: { part: 'input', rows: '1', placeholder: t.inputPlaceholder, 'aria-label': t.inputPlaceholder, enterkeyhint: 'send' }
        });
        input.addEventListener('input', () => {
            this.autogrow();
            this.updateComposer();
        });
        input.addEventListener('keydown', (event) => this.onInputKeydown(event));
        const send = el(doc, 'button', { class: 'kf-send', attrs: { type: 'submit', part: 'send', 'aria-label': t.send, title: t.send } }, [
            icon(doc, 'send')
        ]);
        let attach = null;
        let fileInput = null;
        if (options.allowFileUploads) {
            fileInput = el(doc, 'input', { attrs: { type: 'file', multiple: '', hidden: '', tabindex: '-1' } });
            if (options.allowedFilesMimeTypes.trim() !== '')
                fileInput.accept = options.allowedFilesMimeTypes;
            fileInput.addEventListener('change', () => {
                this.addFiles(fileInput.files);
                // Cleared so picking the same file again (after removing it) fires
                // another change.
                fileInput.value = '';
            });
            attach = iconButton(doc, 'attach', t.attachFiles, 'kf-attach');
            attach.addEventListener('click', () => fileInput.click());
        }
        const fileList = el(doc, 'ul', { class: 'kf-files', attrs: { 'aria-label': t.attachedFiles, hidden: '' } });
        const notice = el(doc, 'p', { class: 'kf-notice', attrs: { role: 'status' } });
        const row = el(doc, 'div', { class: attach ? 'kf-input-row kf-with-attach' : 'kf-input-row' }, [attach, input, send]);
        const footer = options.showPoweredBy
            ? el(doc, 'p', { class: 'kf-footer', attrs: { part: 'footer' } }, [
                el(doc, 'a', {
                    text: t.poweredBy,
                    attrs: { href: 'https://github.com/kilaslab/kilas-flow', target: '_blank', rel: 'noopener noreferrer' }
                })
            ])
            : null;
        const form = el(doc, 'form', { class: 'kf-composer', attrs: { part: 'composer' } }, [fileList, notice, row, fileInput, footer]);
        form.addEventListener('submit', (event) => {
            event.preventDefault();
            this.submitFromComposer();
        });
        const chat = el(doc, 'div', { class: 'kf-chat' }, [messages, form]);
        const panel = el(doc, 'section', { class: 'kf-panel', attrs: { part: 'panel', 'aria-labelledby': 'kf-title' } }, [header, welcome, chat]);
        let toggle = null;
        if (windowed) {
            panel.id = 'kf-panel';
            panel.setAttribute('role', 'dialog');
            panel.setAttribute('aria-modal', 'false');
            panel.hidden = true;
            toggle = el(doc, 'button', {
                class: 'kf-toggle',
                attrs: { type: 'button', part: 'toggle', 'aria-controls': 'kf-panel', 'aria-expanded': 'false', 'aria-label': t.openChat }
            }, [icon(doc, 'chat')]);
            toggle.addEventListener('click', () => this.handle.toggle());
            root.addEventListener('keydown', (event) => {
                // Escape that cancels an IME composition is the composition's.
                if (event.key === 'Escape' && this.isOpen && !event.isComposing && event.keyCode !== 229) {
                    event.preventDefault();
                    this.close();
                }
            });
        }
        // Outside the panel, which is hidden while the window is closed and
        // would silence it. A log announces added messages, but a streamed
        // reply changes a message in place and a finished one only drops
        // aria-busy, which screen readers announce inconsistently; this region
        // says once that a streamed reply is complete. A reply that arrives
        // whole is a message added to the log, read out there, so it is not
        // announced here a second time.
        const status = el(doc, 'p', { class: 'kf-sr-only', attrs: { role: 'status' } });
        root.append(panel, status);
        if (toggle)
            root.append(toggle);
        this.shadow.append(el(doc, 'style', { text: STYLES }));
        if (options.customCss)
            this.shadow.append(el(doc, 'style', { text: options.customCss }));
        this.shadow.append(root);
        return { root, panel, toggle, welcome, startButton, chat, messages, typing, typingLabel, input, send, fileList, notice, status };
    }
    syncToggle() {
        const toggle = this.ui.toggle;
        if (!toggle)
            return;
        const t = this.options.i18n;
        toggle.setAttribute('aria-expanded', String(this.isOpen));
        toggle.setAttribute('aria-label', this.isOpen ? t.closeChat : t.openChat);
        toggle.replaceChildren(icon(this.doc, this.isOpen ? 'chevronDown' : 'chat'));
    }
    /** Shows the welcome screen or the conversation. */
    updateView() {
        const { root, welcome, chat } = this.ui;
        const showWelcome = welcome !== null && !this.started && !this.historyLoading;
        const active = this.shadow.activeElement;
        root.dataset.view = showWelcome ? 'welcome' : 'chat';
        if (welcome)
            welcome.hidden = !showWelcome;
        chat.hidden = showWelcome;
        // Focus inside the view just hidden would drop back to the page; it goes
        // to the view now shown (an empty history revealing the welcome screen).
        const hidden = showWelcome ? chat : welcome;
        if (active && hidden?.contains(active))
            this.focusEntry();
    }
    updateComposer() {
        const empty = this.ui.input.value.trim() === '' && this.pendingFiles.length === 0;
        this.ui.send.disabled = this.busy || empty;
        for (const button of this.ui.messages.querySelectorAll('.kf-retry'))
            button.disabled = this.busy;
    }
    focusEntry() {
        if (this.ui.welcome && !this.ui.welcome.hidden)
            this.ui.startButton?.focus();
        else
            this.ui.input.focus();
    }
    /** Grows the textarea with its content; CSS caps it with max-height. */
    autogrow() {
        const input = this.ui.input;
        input.style.height = 'auto';
        // Before layout (a closed window, a detached document) scrollHeight is 0,
        // and the CSS height is the right one until the next input measures.
        if (input.scrollHeight > 0)
            input.style.height = `${input.scrollHeight}px`;
        else
            input.style.removeProperty('height');
    }
    setTyping(state) {
        const t = this.options.i18n;
        this.ui.typingLabel.textContent = state === 'loading' ? t.loadingConversation : t.typing;
        this.mutate(() => {
            this.ui.typing.hidden = state === 'off';
        });
    }
    // ---------- Messages ----------
    addMessage(init, before) {
        const { doc } = this;
        const t = this.options.i18n;
        const parts = init.role === 'user' ? 'message message-user' : 'message message-bot';
        const element = el(doc, 'div', { class: 'kf-message', attrs: { 'data-role': init.role, part: parts } });
        const bubble = el(doc, 'div', { class: 'kf-bubble' });
        const actions = init.role === 'bot' ? el(doc, 'div', { class: 'kf-actions' }) : null;
        element.append(el(doc, 'span', { class: 'kf-sr-only', text: init.role === 'user' ? t.youSaid : t.botSaid }), bubble);
        const files = init.files ?? [];
        if (files.length > 0) {
            element.append(el(doc, 'ul', { class: 'kf-sent-files', attrs: { 'aria-label': t.attachedFiles } }, files.map((file) => el(doc, 'li', { class: 'kf-sent-file' }, [icon(doc, 'file'), el(doc, 'span', { text: file.name })]))));
        }
        if (actions)
            element.append(actions);
        const message = {
            role: init.role,
            text: init.text,
            status: init.status ?? 'done',
            initial: init.initial ?? false,
            files,
            element,
            bubble,
            actions
        };
        if (init.retry)
            message.retry = init.retry;
        if (init.detail)
            message.detail = init.detail;
        this.renderMessage(message);
        this.mutate(() => this.ui.messages.insertBefore(element, before?.element ?? this.ui.typing));
        this.messages.push(message);
        return message;
    }
    removeMessage(message) {
        message.element.remove();
        this.messages = this.messages.filter((entry) => entry !== message);
    }
    renderMessage(message) {
        const { doc } = this;
        const t = this.options.i18n;
        message.element.dataset.status = message.status;
        if (message.role === 'user') {
            message.bubble.textContent = message.text;
            if (message.text === '')
                message.bubble.hidden = true;
            return;
        }
        const actions = message.actions;
        if (message.status === 'error') {
            message.element.setAttribute('part', 'message message-bot message-error');
            message.bubble.replaceChildren(icon(doc, 'alert'), el(doc, 'div', {}, [
                doc.createTextNode(message.text),
                message.detail ? el(doc, 'span', { class: 'kf-error-detail', text: message.detail }) : null
            ]));
            const retry = actionButton(doc, 'retry', t.retry);
            retry.button.classList.add('kf-retry');
            retry.button.disabled = this.busy;
            retry.button.addEventListener('click', () => this.retry(message));
            actions.replaceChildren(retry.button);
            return;
        }
        if (message.status === 'empty') {
            message.bubble.textContent = message.text;
            actions.replaceChildren();
            return;
        }
        message.bubble.replaceChildren(renderMarkdown(doc, message.text));
        if (message.status === 'done' && message.text.trim() !== '') {
            const copy = actionButton(doc, 'copy', t.copy);
            copy.button.setAttribute('aria-label', t.copyReply);
            copy.button.addEventListener('click', () => void this.copy(message, copy.button, copy.label));
            actions.replaceChildren(copy.button);
        }
        else {
            actions.replaceChildren();
        }
    }
    /**
     * Paints a reply (or the reply so far) into its bubbles. A part that is new
     * is inserted before the next part that already has a bubble, so a node
     * that began first stays first even when another node's text arrived
     * sooner; a part the reply no longer has (after a `reset`) is removed.
     */
    applyReply(reply, bubbles) {
        const ids = new Set(reply.messages.map((part) => part.id));
        for (const [id, message] of bubbles) {
            if (ids.has(id))
                continue;
            this.removeMessage(message);
            bubbles.delete(id);
        }
        reply.messages.forEach((part, index) => {
            const status = part.done ? 'done' : 'streaming';
            const existing = bubbles.get(part.id);
            if (!existing) {
                const before = reply.messages
                    .slice(index + 1)
                    .map((next) => bubbles.get(next.id))
                    .find((message) => message !== undefined);
                bubbles.set(part.id, this.addMessage({ role: 'bot', text: part.text, status }, before));
                return;
            }
            if (existing.text === part.text && existing.status === status)
                return;
            existing.text = part.text;
            existing.status = status;
            this.mutate(() => this.renderMessage(existing));
        });
        const streaming = reply.messages.some((part) => !part.done);
        // A streaming bubble changes on every chunk; marking the log busy asks
        // screen readers to announce the reply once it settles, not per token.
        if (streaming)
            this.ui.messages.setAttribute('aria-busy', 'true');
        else
            this.ui.messages.removeAttribute('aria-busy');
        this.setTyping(this.busy && reply.messages.length === 0 ? 'typing' : 'off');
    }
    /** Runs a DOM change, keeping the newest message in view if it was in view. */
    mutate(change) {
        const messages = this.ui.messages;
        const stick = messages.scrollHeight - messages.scrollTop - messages.clientHeight <= STICK_THRESHOLD;
        change();
        if (stick)
            this.scrollToBottom();
    }
    scrollToBottom() {
        this.ui.messages.scrollTop = this.ui.messages.scrollHeight;
    }
    // ---------- Conversation ----------
    /** Starts the conversation: loads a stored session's history, when asked to. */
    activate() {
        if (this.activated || this.destroyed)
            return;
        this.activated = true;
        const stored = this.options.loadPreviousSession ? this.session.stored() : null;
        if (stored)
            this.historyLoad = this.loadHistory(stored);
    }
    start() {
        this.started = true;
        this.updateView();
        this.ui.input.focus();
    }
    /** Never rejects: a history that cannot be loaded leaves an empty conversation. */
    async loadHistory(sessionId) {
        const token = ++this.replyToken;
        const controller = new AbortController();
        this.controller = controller;
        this.busy = true;
        this.historyLoading = true;
        this.updateView();
        this.updateComposer();
        this.setTyping('loading');
        try {
            const history = await loadPreviousSession(sessionId, { ...this.connection(), signal: controller.signal });
            if (token !== this.replyToken)
                return;
            if (history.length > 0) {
                this.started = true;
                for (const entry of history) {
                    this.addMessage({ role: entry.role, text: entry.text });
                    if (entry.role === 'user')
                        this.remember(entry.text);
                }
            }
        }
        catch (error) {
            if (token !== this.replyToken || controller.signal.aborted)
                return;
            this.emit({ type: 'error', sessionId, error: { ...errorInfo(error), kind: 'history' } });
        }
        finally {
            if (token === this.replyToken) {
                this.busy = false;
                this.controller = null;
                this.historyLoading = false;
                this.historyLoad = null;
                this.setTyping('off');
                this.updateView();
                this.updateComposer();
                this.scrollToBottom();
            }
        }
    }
    submitFromComposer() {
        if (this.destroyed || this.busy)
            return;
        const text = this.ui.input.value.trim();
        const files = [...this.pendingFiles];
        if (text === '' && files.length === 0)
            return;
        this.ui.input.value = '';
        this.pendingFiles = [];
        this.ui.notice.textContent = '';
        this.renderFiles();
        this.autogrow();
        // A click on Send moved focus to a button that is now disabled; the
        // visitor's next message starts in the box.
        this.ui.input.focus();
        void this.dispatch({ text, files });
    }
    async dispatch(pending) {
        this.remember(pending.text);
        this.recall = null;
        this.addMessage({ role: 'user', text: pending.text, files: pending.files.map((file) => ({ name: file.name, size: file.size })) });
        // The visitor's own message always comes into view, even if they had
        // scrolled up to read something older.
        this.scrollToBottom();
        await this.request(pending);
    }
    /** Sends and renders one reply. Never rejects. */
    async request(pending) {
        const token = ++this.replyToken;
        const controller = new AbortController();
        this.controller = controller;
        this.busy = true;
        this.updateComposer();
        this.setTyping('typing');
        const sessionId = this.session.current();
        this.emit({ type: 'send', sessionId, text: pending.text, files: pending.files.length });
        const bubbles = new Map();
        const paint = (reply) => {
            if (token === this.replyToken)
                this.applyReply(reply, bubbles);
        };
        // A fast stream delivers many chunks between two frames; only the
        // latest state is painted, once per frame, and the final one at once.
        const frames = framePainter(paint);
        try {
            const reply = await sendMessage({ sessionId, chatInput: pending.text, metadata: this.options.metadata, files: pending.files }, { ...this.connection(), streaming: this.options.streaming, signal: controller.signal, onUpdate: frames.schedule });
            frames.cancel();
            if (token !== this.replyToken)
                return;
            // Bubbles painted before the end changed in place as the reply
            // streamed, which the log does not reliably read out; bubbles added
            // by this last paint are read out as they are added.
            const streamed = bubbles.size > 0;
            paint(reply);
            const t = this.options.i18n;
            if (reply.error) {
                const detail = reply.error.message.trim();
                const info = detail ? { kind: 'reply', detail } : { kind: 'reply' };
                this.fail(pending, sessionId, info, [...bubbles.values()]);
            }
            else if (reply.messages.length === 0) {
                // The workflow answered without a word: say so, rather than leave
                // the visitor waiting for a reply that is not coming.
                // The log reads the notice out as it is added.
                this.addMessage({ role: 'bot', text: t.noReply, status: 'empty' });
                this.emit({ type: 'reply', sessionId, text: '' });
            }
            else {
                if (streamed)
                    this.announce(t.replyReceived);
                this.emit({ type: 'reply', sessionId, text: reply.messages.map((part) => part.text).join('\n\n') });
            }
        }
        catch (error) {
            if (token !== this.replyToken || controller.signal.aborted) {
                frames.cancel();
                return;
            }
            // What streamed before the connection broke is all there will be of
            // it: shown in full, and copyable, above the error.
            frames.flush();
            for (const message of bubbles.values()) {
                if (message.status !== 'streaming')
                    continue;
                message.status = 'done';
                this.mutate(() => this.renderMessage(message));
            }
            this.fail(pending, sessionId, errorInfo(error), [...bubbles.values()]);
        }
        finally {
            if (token === this.replyToken) {
                this.busy = false;
                this.controller = null;
                this.ui.messages.removeAttribute('aria-busy');
                this.setTyping('off');
                this.updateComposer();
            }
        }
    }
    /** Shows a failed reply as an error bubble with Retry, and reports it. */
    fail(pending, sessionId, info, partial) {
        const detail = this.options.showErrorDetails ? shownDetail(info) : undefined;
        this.addMessage({ role: 'bot', text: this.errorText(info), status: 'error', retry: { pending, partial }, ...(detail ? { detail } : {}) });
        this.emit({ type: 'error', sessionId, error: info });
    }
    retry(message) {
        if (this.destroyed || this.busy || !message.retry)
            return;
        for (const part of message.retry.partial)
            this.removeMessage(part);
        this.removeMessage(message);
        // The button that had focus is gone with its bubble.
        this.ui.input.focus();
        void this.request(message.retry.pending);
    }
    errorText(info) {
        const t = this.options.i18n;
        switch (info.kind) {
            case 'network':
                return t.errorNetwork;
            case 'auth':
                return t.errorUnauthorized;
            case 'invalid-response':
                return t.errorInvalidResponse;
            case 'reply':
                return t.errorReply;
            case 'http': {
                const status = info.status ?? 0;
                if (status === 401)
                    return t.errorUnauthorized;
                if (status === 403)
                    return t.errorForbidden;
                if (status === 404)
                    return t.errorNotFound;
                if (status === 413)
                    return t.errorTooLarge;
                if (status === 415)
                    return t.errorUnsupportedMedia;
                if (status === 429)
                    return info.code === 'monthly_execution_limit_reached' ? t.errorUnavailable : t.errorRateLimited;
                if (status >= 500)
                    return t.errorServer;
                return t.errorGeneric;
            }
            default:
                return t.errorGeneric;
        }
    }
    /** Cancels the reply or history load in progress, if any. */
    abortInFlight() {
        this.replyToken += 1;
        this.controller?.abort();
        this.controller = null;
        this.busy = false;
        this.historyLoading = false;
        this.historyLoad = null;
        this.ui.messages.removeAttribute('aria-busy');
    }
    connection() {
        const { webhookUrl, headers, authToken, credentials, chatSessionKey, chatInputKey } = this.options;
        return { webhookUrl, headers, authToken, credentials, chatSessionKey, chatInputKey };
    }
    /** Says `text` once through the status region. */
    announce(text) {
        const status = this.ui.status;
        status.textContent = '';
        const timer = setTimeout(() => {
            this.timers.delete(timer);
            status.textContent = text;
        }, ANNOUNCE_DELAY_MS);
        this.timers.add(timer);
    }
    emit(event) {
        const handler = this.options.onEvent;
        if (!handler)
            return;
        try {
            handler(event);
        }
        catch (error) {
            console.error('[kilasflow-chat] onEvent threw:', error);
        }
    }
    // ---------- Composer ----------
    onInputKeydown(event) {
        // Enter that confirms an IME composition (Japanese, Chinese, Korean
        // input) must not send. Safari reports such a keydown with keyCode 229
        // and isComposing already false, hence both checks.
        if (event.isComposing || event.keyCode === 229)
            return;
        if (event.key === 'Enter' && !event.shiftKey) {
            event.preventDefault();
            this.submitFromComposer();
        }
        else if (event.key === 'ArrowUp') {
            this.recallStep(-1, event);
        }
        else if (event.key === 'ArrowDown') {
            this.recallStep(1, event);
        }
    }
    remember(text) {
        if (text !== '' && this.sent[this.sent.length - 1] !== text)
            this.sent.push(text);
    }
    /**
     * Up in an empty box brings back the last message sent, and further Ups
     * older ones; Down walks forward and, past the newest, empties the box. A
     * recalled message that has been edited is a draft like any other, and a
     * multi-line one moves the caret between its lines first.
     */
    recallStep(direction, event) {
        const input = this.ui.input;
        const value = input.value;
        const recalling = this.recall !== null && value === this.sent[this.recall];
        if (direction === -1) {
            if (this.sent.length === 0 || (value !== '' && !recalling))
                return;
            if (recalling && value.slice(0, input.selectionStart).includes('\n'))
                return;
            event.preventDefault();
            const next = recalling ? this.recall - 1 : this.sent.length - 1;
            if (next < 0)
                return;
            this.recall = next;
            this.setInput(this.sent[next]);
            return;
        }
        if (!recalling || value.slice(input.selectionEnd).includes('\n'))
            return;
        event.preventDefault();
        const next = this.recall + 1;
        this.recall = next < this.sent.length ? next : null;
        this.setInput(this.recall === null ? '' : this.sent[next]);
    }
    setInput(value) {
        const input = this.ui.input;
        input.value = value;
        input.setSelectionRange(value.length, value.length);
        this.autogrow();
        this.updateComposer();
    }
    addFiles(list) {
        const t = this.options.i18n;
        const max = this.options.maxFileSizeBytes;
        const problems = [];
        for (const file of Array.from(list ?? [])) {
            if (!fileAllowed(file, this.options.allowedFilesMimeTypes)) {
                problems.push(format(t.fileTypeNotAllowed, { name: file.name }));
            }
            else if (max !== undefined && file.size > max) {
                problems.push(format(t.fileTooLarge, { name: file.name, size: formatBytes(max) }));
            }
            else if (!this.pendingFiles.some((pending) => sameFile(pending, file))) {
                this.pendingFiles.push(file);
            }
        }
        this.ui.notice.textContent = problems.join(' ');
        this.renderFiles();
        this.updateComposer();
    }
    renderFiles() {
        const { doc } = this;
        const t = this.options.i18n;
        const list = this.ui.fileList;
        list.replaceChildren(...this.pendingFiles.map((file) => {
            const remove = iconButton(doc, 'close', format(t.removeFile, { name: file.name }), 'kf-remove');
            remove.addEventListener('click', () => {
                this.pendingFiles = this.pendingFiles.filter((pending) => pending !== file);
                this.renderFiles();
                this.updateComposer();
                this.ui.input.focus();
            });
            return el(doc, 'li', { class: 'kf-chip' }, [
                el(doc, 'span', { class: 'kf-chip-name', text: file.name }),
                el(doc, 'span', { class: 'kf-chip-size', text: formatBytes(file.size) }),
                remove
            ]);
        }));
        list.hidden = this.pendingFiles.length === 0;
    }
    async copy(message, button, label) {
        const t = this.options.i18n;
        let copied = false;
        try {
            // Undefined outside a secure context, and a rejected promise when the
            // page lacks permission: both land in the catch.
            await navigator.clipboard.writeText(message.text);
            copied = true;
        }
        catch {
            copied = false;
        }
        if (this.destroyed)
            return;
        label.textContent = copied ? t.copied : t.copyFailed;
        this.announce(copied ? t.copied : t.copyFailed);
        button.firstElementChild?.replaceWith(icon(this.doc, copied ? 'check' : 'copy'));
        const timer = setTimeout(() => {
            this.timers.delete(timer);
            label.textContent = t.copy;
            button.firstElementChild?.replaceWith(icon(this.doc, 'copy'));
        }, COPY_FEEDBACK_MS);
        this.timers.add(timer);
    }
}
/** The element a chat mounts into. */
function resolveTarget(target) {
    if (isElement(target))
        return target;
    if (typeof target === 'string') {
        const found = document.querySelector(target);
        if (!found)
            throw new TypeError(`No element matches the chat target "${target}".`);
        return found;
    }
    if (!document.body)
        throw new TypeError('document.body does not exist yet: create the chat after the page has loaded, or pass a target.');
    return document.body;
}
/** What an `error` event reports about a thrown error. */
function errorInfo(error) {
    if (error instanceof ChatRequestError) {
        const info = { kind: error.kind };
        if (error.status !== undefined)
            info.status = error.status;
        if (error.detail !== undefined)
            info.detail = error.detail;
        if (error.code !== undefined)
            info.code = error.code;
        return info;
    }
    // Not a failure of the request itself, so a mistake in the configuration
    // (an invalid header name, say): worth a line in the console.
    console.error('[kilasflow-chat] the message could not be sent:', error);
    return { kind: 'unknown' };
}
/**
 * The server's own words to show under an error, when the host opted in with
 * `showErrorDetails`: a 4xx explanation (a refused file type) or a streamed
 * error. A 5xx detail is the server's business, never the visitor's.
 */
function shownDetail(info) {
    if (!info.detail)
        return undefined;
    if (info.kind === 'http' && (info.status ?? 500) >= 500)
        return undefined;
    if (info.kind !== 'http' && info.kind !== 'reply')
        return undefined;
    const detail = info.detail.trim();
    return detail.length > MAX_DETAIL_LENGTH ? `${detail.slice(0, MAX_DETAIL_LENGTH - 1)}…` : detail;
}
/**
 * Calls `paint` with the latest value at most once per animation frame.
 * `flush` paints a pending value now; `cancel` drops it. Where there is no
 * requestAnimationFrame (a non-browser runtime) a 16 ms timer stands in.
 * Browsers pause animation frames in a background tab (Chrome does), so a
 * reply streaming there is not painted until the tab is shown again. That
 * costs only the in-between states: the finished reply is painted
 * synchronously, without waiting for a frame, so it is complete either way.
 */
function framePainter(paint) {
    let latest = null;
    let cancelFrame = null;
    const run = () => {
        cancelFrame = null;
        const pending = latest;
        latest = null;
        if (pending)
            paint(pending.value);
    };
    return {
        schedule(value) {
            latest = { value };
            if (cancelFrame)
                return;
            const raf = globalThis.requestAnimationFrame;
            if (typeof raf === 'function') {
                const id = raf(run);
                cancelFrame = () => globalThis.cancelAnimationFrame?.(id);
            }
            else {
                const id = setTimeout(run, 16);
                cancelFrame = () => clearTimeout(id);
            }
        },
        flush() {
            cancelFrame?.();
            run();
        },
        cancel() {
            cancelFrame?.();
            cancelFrame = null;
            latest = null;
        }
    };
}
function sameFile(a, b) {
    return a.name === b.name && a.size === b.size && a.lastModified === b.lastModified;
}
function iconButton(doc, name, label, className) {
    return el(doc, 'button', { class: `kf-icon-button ${className}`, attrs: { type: 'button', 'aria-label': label, title: label } }, [icon(doc, name)]);
}
function actionButton(doc, name, text) {
    const label = el(doc, 'span', { text });
    const button = el(doc, 'button', { class: 'kf-action', attrs: { type: 'button' } }, [icon(doc, name), label]);
    return { button, label };
}
function avatar(doc) {
    return el(doc, 'span', { class: 'kf-avatar', attrs: { 'aria-hidden': 'true' } }, [icon(doc, 'chat')]);
}
function dot(doc) {
    return el(doc, 'span', { class: 'kf-dot', attrs: { 'aria-hidden': 'true' } });
}

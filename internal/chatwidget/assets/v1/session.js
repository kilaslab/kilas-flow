/**
 * Session ids kept for this page's lifetime when no browser storage is
 * available. Module-wide rather than per widget, so two mounts of the same
 * persisting chat on one page (a remount after a framework re-render, say)
 * still share one conversation.
 */
const memory = new Map();
const KEY_PREFIX = 'kilasflow-chat:session:';
/**
 * The storage key of a chat's session id. The webhook URL is resolved against
 * the page first, so `/webhook/a` and `https://host/webhook/a` on that host
 * are the same conversation.
 */
export function sessionKey(webhookUrl) {
    try {
        return KEY_PREFIX + new URL(webhookUrl, globalThis.location?.href).href;
    }
    catch {
        return KEY_PREFIX + webhookUrl;
    }
}
/**
 * A new random session id. `crypto.randomUUID` exists only in secure contexts,
 * so a page served over plain http falls back to `getRandomValues`, which
 * exists everywhere `crypto` does. The id is what lets a visitor reload their
 * history, so it is never derived from `Math.random` while a CSPRNG exists.
 */
export function createSessionId() {
    const cryptoApi = globalThis.crypto;
    if (typeof cryptoApi?.randomUUID === 'function')
        return cryptoApi.randomUUID();
    const bytes = new Uint8Array(16);
    if (typeof cryptoApi?.getRandomValues === 'function') {
        cryptoApi.getRandomValues(bytes);
    }
    else {
        // No Web Crypto at all is a browser older than any that runs module
        // scripts; this branch exists so such a page still gets an id.
        for (let index = 0; index < bytes.length; index += 1)
            bytes[index] = Math.floor(Math.random() * 256);
    }
    // RFC 9562 version 4 and variant bits, so the result is a well-formed UUID.
    bytes[6] = (bytes[6] & 0x0f) | 0x40;
    bytes[8] = (bytes[8] & 0x3f) | 0x80;
    const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
    return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}
/**
 * Where one chat's session id lives.
 *
 * A persisting store (`loadPreviousSession` on) keeps the id where `kind`
 * says, so a visitor who comes back continues the conversation. Every storage
 * access can throw — a sandboxed frame, blocked site data, a full quota — and
 * each one that does moves this store to memory for good, so the visitor
 * keeps one session for the life of the page instead of a new one per
 * message.
 *
 * A store that does not persist keeps the id on itself alone, for one mount:
 * nothing is written to the browser and nothing written there is read. With
 * no history shown, a stored id would only let the next person on a shared
 * device talk to an agent that remembers the last one's conversation.
 */
export class SessionStore {
    key;
    persist;
    storage;
    /** The id of a store that does not persist. */
    own = null;
    /**
     * `persist` defaults to off, the safe side: a store only keeps its id in
     * the browser when its caller asks for that (`loadPreviousSession`).
     */
    constructor(webhookUrl, kind, persist = false) {
        this.key = sessionKey(webhookUrl);
        this.persist = persist;
        this.storage = !persist || kind === 'memory' ? null : openStorage(kind);
    }
    /** The stored id, or null when this chat has none yet. */
    stored() {
        if (!this.persist)
            return this.own;
        if (this.storage) {
            try {
                const value = this.storage.getItem(this.key);
                if (value)
                    return value;
            }
            catch {
                this.storage = null;
            }
        }
        return memory.get(this.key) ?? null;
    }
    /** The stored id, creating and storing one when there is none. */
    current() {
        return this.stored() ?? this.rotate();
    }
    /** Replaces the id with a new one and returns it. */
    rotate() {
        const id = createSessionId();
        if (!this.persist) {
            this.own = id;
            return id;
        }
        memory.set(this.key, id);
        if (this.storage) {
            try {
                this.storage.setItem(this.key, id);
            }
            catch {
                this.storage = null;
            }
        }
        return id;
    }
}
/** The browser storage of that kind, or null when reading it throws. */
function openStorage(kind) {
    try {
        const storage = kind === 'local' ? globalThis.localStorage : globalThis.sessionStorage;
        if (!storage)
            return null;
        // Some browsers hand out the object and throw on first use instead.
        storage.getItem(KEY_PREFIX);
        return storage;
    }
    catch {
        return null;
    }
}

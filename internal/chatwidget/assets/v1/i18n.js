/** The English strings every `i18n` override is merged over. */
export const defaultI18n = Object.freeze({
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
    errorUnavailable: 'This chat is not taking messages at the moment. Please try again later.',
    errorServer: 'Something went wrong on our side. Try again in a moment.',
    errorInvalidResponse: 'The reply could not be read.',
    errorReply: 'The reply stopped because of an error.',
    errorGeneric: 'Something went wrong. Try again.'
});
/**
 * The same strings in Indonesian: pass them as `i18n`, with your own title and
 * subtitle over them. The hosted page uses them for a visitor whose browser
 * asks for Indonesian.
 */
export const indonesianI18n = Object.freeze({
    title: 'Chat',
    subtitle: 'Tulis pertanyaan Anda, jawabannya muncul di sini.',
    inputPlaceholder: 'Tulis pesan…',
    getStarted: 'Mulai chat',
    send: 'Kirim pesan',
    openChat: 'Buka chat',
    closeChat: 'Tutup chat',
    newConversation: 'Percakapan baru',
    copy: 'Salin',
    copyReply: 'Salin jawaban',
    copied: 'Tersalin',
    copyFailed: 'Gagal menyalin',
    retry: 'Coba lagi',
    attachFiles: 'Lampirkan file',
    removeFile: 'Hapus {name}',
    fileTypeNotAllowed: '{name} bukan jenis file yang diterima di sini.',
    fileTooLarge: '{name} lebih besar dari {size}.',
    attachedFiles: 'File terlampir',
    typing: 'Sedang menulis jawaban…',
    replyReceived: 'Jawaban sudah masuk',
    noReply: 'Tidak ada jawaban.',
    loadingConversation: 'Memuat percakapan…',
    messagesLabel: 'Percakapan',
    youSaid: 'Anda:',
    botSaid: 'Jawaban:',
    poweredBy: 'Dibuat dengan KilasFlow',
    errorNetwork: 'Chat tidak bisa dihubungi. Periksa koneksi Anda, lalu coba lagi.',
    errorUnauthorized: 'Anda perlu masuk dulu sebelum memakai chat ini.',
    errorForbidden: 'Anda tidak punya akses ke chat ini.',
    errorNotFound: 'Chat ini sedang tidak tersedia.',
    errorTooLarge: 'Pesan atau filenya terlalu besar untuk dikirim.',
    errorUnsupportedMedia: 'Salah satu file Anda tidak diterima di chat ini.',
    errorRateLimited: 'Terlalu banyak pesan dalam waktu singkat. Tunggu sebentar, lalu coba lagi.',
    errorUnavailable: 'Chat ini sedang tidak menerima pesan. Coba lagi nanti.',
    errorServer: 'Ada masalah di sisi kami. Coba lagi sebentar lagi.',
    errorInvalidResponse: 'Jawabannya tidak bisa dibaca.',
    errorReply: 'Jawabannya berhenti karena ada kesalahan.',
    errorGeneric: 'Ada yang salah. Coba lagi.'
});
/** The strings for the first language of `languages` there is a set for, else English. */
export function stringsFor(languages) {
    for (const tag of languages) {
        const primary = tag.toLowerCase().split('-')[0];
        if (primary === 'id' || primary === 'in')
            return { language: 'id', strings: indonesianI18n };
        if (primary === 'en')
            break;
    }
    return { language: 'en', strings: defaultI18n };
}
/**
 * The strings in effect: the defaults with every string-valued override on
 * top. A non-string override (a number, `null` from a hand-written JSON
 * config) is ignored rather than shown as "null".
 */
export function resolveI18n(overrides) {
    const resolved = { ...defaultI18n };
    if (!overrides || typeof overrides !== 'object')
        return resolved;
    for (const key of Object.keys(defaultI18n)) {
        const value = overrides[key];
        if (typeof value === 'string')
            resolved[key] = value;
    }
    return resolved;
}
/** Replaces `{name}`-style placeholders; an unknown placeholder is left as written. */
export function format(template, values) {
    return template.replace(/\{(\w+)\}/g, (match, key) => Object.prototype.hasOwnProperty.call(values, key) ? (values[key] ?? match) : match);
}

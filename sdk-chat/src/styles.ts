/**
 * The widget's stylesheet, injected into its shadow root as a `<style>`
 * element (the hosted page's CSP allows inline styles and nothing else).
 *
 * Theming goes through public custom properties, `--kf-chat-*`, set on the
 * widget's host element or any ancestor; custom properties inherit into a
 * shadow root, so a host page can restyle the widget without reaching inside
 * it. Each one is read once, on `.kf-root`, into a private `--_*` property
 * whose fallback is the theme's default, and the rules below read only the
 * private ones. The text colours of both palettes are at least 4.5:1 against
 * the surface they sit on (WCAG AA), and the focus ring at least 3:1.
 */

/** A theme's default colours, by the public property's name. */
type Palette = Record<(typeof COLOR_PROPERTIES)[number], string>;

const COLOR_PROPERTIES = [
	'background',
	'surface',
	'text',
	'text-muted',
	'border',
	'input-border',
	'accent',
	'accent-text',
	'bot-background',
	'bot-text',
	'error-background',
	'error-text',
	'link',
	'code-background',
	'focus'
] as const;

const LIGHT: Palette = {
	background: '#ffffff',
	surface: '#ffffff',
	text: '#16201e',
	'text-muted': '#56625f',
	border: '#dde4e2',
	// The message box's outline is how a visitor finds it, so unlike the
	// decorative lines it is at least 3:1 against what is around it (WCAG
	// 1.4.11): #869290 is 3.22:1 on the light surface and background (#ffffff).
	'input-border': '#869290',
	accent: '#0f766e',
	'accent-text': '#ffffff',
	'bot-background': '#f0f4f3',
	'bot-text': '#16201e',
	'error-background': '#fdeeec',
	'error-text': '#9f1f14',
	link: '#0b5f58',
	'code-background': '#e3eae8',
	focus: '#0f766e'
};

const DARK: Palette = {
	background: '#0f1514',
	surface: '#151d1b',
	text: '#e6eeec',
	'text-muted': '#9fb0ab',
	border: '#2a3532',
	// 3.69:1 on the dark surface (#151d1b) around the row, 3.97:1 on the
	// background (#0f1514) inside it.
	'input-border': '#677874',
	accent: '#2dd4bf',
	'accent-text': '#04211e',
	'bot-background': '#1d2725',
	'bot-text': '#e6eeec',
	'error-background': '#3b1613',
	'error-text': '#ffb4a9',
	link: '#5eead4',
	'code-background': '#0f1514',
	focus: '#5eead4'
};

/** Both default palettes, for the contrast checks in the tests. */
export const PALETTES: Readonly<Record<'light' | 'dark', Readonly<Palette>>> = { light: LIGHT, dark: DARK };

function colorDeclarations(palette: Palette, scheme: 'light' | 'dark'): string {
	const lines = COLOR_PROPERTIES.map((name) => `--_${name}: var(--kf-chat-${name}, ${palette[name]});`);
	return `color-scheme: ${scheme}; ${lines.join(' ')}`;
}

export const STYLES = `
:host {
	all: initial;
	/* The host only anchors the shadow root. In fullscreen mode .kf-root sizes
	   itself against the host's parent; in window mode it is fixed to the
	   viewport and the host takes no room in the page. */
	display: contents;
}

.kf-root[data-theme='light'],
.kf-root[data-theme='auto'] { ${colorDeclarations(LIGHT, 'light')} }
.kf-root[data-theme='dark'] { ${colorDeclarations(DARK, 'dark')} }
@media (prefers-color-scheme: dark) {
	.kf-root[data-theme='auto'] { ${colorDeclarations(DARK, 'dark')} }
}

.kf-root {
	--_font-family: var(--kf-chat-font-family, system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif);
	--_font-size: var(--kf-chat-font-size, 15px);
	--_radius: var(--kf-chat-radius, 16px);
	--_bubble-radius: var(--kf-chat-bubble-radius, 18px);
	--_space: var(--kf-chat-spacing, 16px);
	--_width: var(--kf-chat-width, 380px);
	--_height: var(--kf-chat-height, 600px);
	--_max-width: var(--kf-chat-max-width, 760px);
	--_offset: var(--kf-chat-offset, 20px);
	--_toggle-size: var(--kf-chat-toggle-size, 56px);
	--_z-index: var(--kf-chat-z-index, 2147483000);
	--_user-background: var(--kf-chat-user-background, var(--_accent));
	--_user-text: var(--kf-chat-user-text, var(--_accent-text));
	--_hover: color-mix(in srgb, var(--_text) 8%, transparent);

	box-sizing: border-box;
	font-family: var(--_font-family);
	font-size: var(--_font-size);
	line-height: 1.5;
	color: var(--_text);
	text-align: start;
	-webkit-font-smoothing: antialiased;
	-webkit-text-size-adjust: 100%;
}
.kf-root *, .kf-root *::before, .kf-root *::after { box-sizing: inherit; }
.kf-root [hidden] { display: none !important; }

.kf-sr-only {
	position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0;
	overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0;
}

.kf-root :focus-visible { outline: 2px solid var(--_focus); outline-offset: 2px; }

button {
	font: inherit; color: inherit; background: none; border: 0; margin: 0; padding: 0;
	cursor: pointer; -webkit-tap-highlight-color: transparent;
}
button:disabled { cursor: not-allowed; }
.kf-icon { display: block; flex: none; }

/* ---------- Layout: fullscreen ---------- */

.kf-root[data-mode='fullscreen'] {
	display: flex; flex-direction: column;
	width: 100%; height: 100%; min-height: 0;
	background: var(--_background);
}
.kf-root[data-mode='fullscreen'] .kf-panel { flex: 1; min-height: 0; }
.kf-root[data-mode='fullscreen'] .kf-messages,
.kf-root[data-mode='fullscreen'] .kf-composer,
.kf-root[data-mode='fullscreen'] .kf-header {
	/* Full-width scrolling, centred reading column. */
	padding-inline: max(var(--_space), calc((100% - var(--_max-width)) / 2));
}

/* ---------- Layout: window ---------- */

.kf-root[data-mode='window'] {
	position: fixed;
	right: var(--_offset);
	bottom: var(--_offset);
	z-index: var(--_z-index);
	display: flex; flex-direction: column; align-items: flex-end; gap: 12px;
	pointer-events: none;
}
.kf-root[data-mode='window'] > * { pointer-events: auto; }
.kf-root[data-mode='window'] .kf-panel {
	width: min(var(--_width), calc(100vw - 2 * var(--_offset)));
	height: min(var(--_height), calc(100vh - var(--_toggle-size) - 2 * var(--_offset) - 12px));
	height: min(var(--_height), calc(100dvh - var(--_toggle-size) - 2 * var(--_offset) - 12px));
	border: 1px solid var(--_border);
	border-radius: var(--_radius);
	box-shadow: 0 12px 40px rgb(0 0 0 / 0.16), 0 2px 8px rgb(0 0 0 / 0.08);
	transform-origin: bottom right;
	animation: kf-open 180ms cubic-bezier(0.2, 0.9, 0.3, 1);
}

.kf-toggle {
	display: grid; place-items: center;
	width: var(--_toggle-size); height: var(--_toggle-size);
	border-radius: 50%;
	background: var(--_accent); color: var(--_accent-text);
	box-shadow: 0 6px 20px rgb(0 0 0 / 0.2);
	transition: transform 160ms ease, box-shadow 160ms ease;
}
.kf-toggle:hover { transform: translateY(-1px) scale(1.04); box-shadow: 0 8px 24px rgb(0 0 0 / 0.24); }
.kf-toggle:active { transform: scale(0.96); }
.kf-toggle .kf-icon { width: 26px; height: 26px; }
.kf-toggle:focus-visible { outline-offset: 3px; }

@media (max-width: 479.98px) {
	.kf-root[data-mode='window'][data-open] { inset: 0; gap: 0; }
	.kf-root[data-mode='window'][data-open] .kf-panel {
		width: 100%; height: 100%; flex: 1;
		border: 0; border-radius: 0; box-shadow: none; animation: none;
	}
	/* The header's close button takes over: the toggle would cover the composer. */
	.kf-root[data-mode='window'][data-open] .kf-toggle { display: none; }
}

@keyframes kf-open {
	from { opacity: 0; transform: translateY(8px) scale(0.98); }
	to { opacity: 1; transform: none; }
}

/* ---------- Panel ---------- */

.kf-panel {
	display: flex; flex-direction: column;
	overflow: hidden;
	background: var(--_background);
	color: var(--_text);
}

.kf-header {
	display: flex; align-items: center; gap: 12px;
	padding: 12px 12px 12px var(--_space);
	background: var(--_surface);
	border-bottom: 1px solid var(--_border);
	flex: none;
}
.kf-avatar {
	display: grid; place-items: center; flex: none;
	width: 36px; height: 36px; border-radius: 50%;
	background: var(--_accent); color: var(--_accent-text);
}
.kf-heading { flex: 1; min-width: 0; }
.kf-title {
	margin: 0; font-size: 1.0625em; font-weight: 650; line-height: 1.3;
	overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.kf-subtitle {
	margin: 2px 0 0; font-size: 0.8125em; line-height: 1.35; color: var(--_text-muted);
	overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.kf-header-actions { display: flex; gap: 4px; flex: none; }
.kf-root[data-view='welcome'] .kf-heading,
.kf-root[data-view='welcome'] .kf-avatar,
.kf-root[data-view='welcome'] .kf-new { visibility: hidden; }
.kf-root[data-view='welcome'] .kf-header { border-bottom-color: transparent; }
/* A full page has nothing to close, so its welcome view needs no header. */
.kf-root[data-mode='fullscreen'][data-view='welcome'] .kf-header { display: none; }

.kf-icon-button {
	display: grid; place-items: center;
	width: 36px; height: 36px; border-radius: 10px;
	color: var(--_text-muted);
	transition: background-color 120ms ease, color 120ms ease;
}
.kf-icon-button:hover:not(:disabled) { background: var(--_hover); color: var(--_text); }

/* ---------- Welcome ---------- */

.kf-welcome {
	flex: 1; min-height: 0; overflow-y: auto;
	display: flex; flex-direction: column; align-items: center; justify-content: center;
	gap: 12px; padding: calc(var(--_space) * 2) calc(var(--_space) * 1.5);
	text-align: center;
}
.kf-welcome .kf-avatar { width: 56px; height: 56px; }
.kf-welcome .kf-avatar .kf-icon { width: 28px; height: 28px; }
.kf-welcome-title { margin: 8px 0 0; font-size: 1.5em; font-weight: 700; line-height: 1.25; letter-spacing: -0.01em; }
.kf-welcome-subtitle { margin: 0; max-width: 32em; color: var(--_text-muted); }
.kf-primary {
	margin-top: 12px;
	display: inline-flex; align-items: center; gap: 8px;
	padding: 10px 20px; border-radius: 999px;
	background: var(--_accent); color: var(--_accent-text);
	font-weight: 600;
	transition: filter 120ms ease, transform 120ms ease;
}
.kf-primary:hover { filter: brightness(1.08); }
.kf-primary:active { transform: scale(0.98); }

/* ---------- Conversation ---------- */

.kf-chat { flex: 1; min-height: 0; display: flex; flex-direction: column; }

.kf-messages {
	flex: 1; min-height: 0; overflow-y: auto;
	overscroll-behavior: contain;
	display: flex; flex-direction: column; gap: 10px;
	padding: var(--_space);
	scrollbar-width: thin;
	scrollbar-color: var(--_border) transparent;
}
/* Drawn inside: the panel clips anything outside the scroll area. */
.kf-messages:focus-visible { outline-offset: -2px; }

.kf-message { display: flex; flex-direction: column; gap: 4px; max-width: 85%; animation: kf-in 160ms ease-out; }
.kf-message[data-role='user'] { align-self: flex-end; align-items: flex-end; }
.kf-message[data-role='bot'] { align-self: flex-start; align-items: flex-start; }
.kf-root[data-mode='fullscreen'] .kf-message { max-width: min(85%, 640px); }

@keyframes kf-in {
	from { opacity: 0; transform: translateY(4px); }
	to { opacity: 1; transform: none; }
}

.kf-bubble {
	padding: 9px 14px;
	border-radius: var(--_bubble-radius);
	overflow-wrap: anywhere;
	min-width: 0; max-width: 100%;
}
.kf-message[data-role='user'] .kf-bubble {
	background: var(--_user-background); color: var(--_user-text);
	border-bottom-right-radius: 6px;
	white-space: pre-wrap;
}
.kf-message[data-role='bot'] .kf-bubble {
	background: var(--_bot-background); color: var(--_bot-text);
	border-bottom-left-radius: 6px;
}

/* Markdown inside a reply. */
.kf-bubble > :first-child { margin-top: 0; }
.kf-bubble > :last-child { margin-bottom: 0; }
.kf-bubble p, .kf-bubble ul, .kf-bubble ol, .kf-bubble pre, .kf-bubble blockquote, .kf-table { margin: 0 0 0.6em; }
.kf-bubble [data-level] { margin: 0.8em 0 0.35em; line-height: 1.3; font-weight: 650; }
.kf-bubble [data-level='1'] { font-size: 1.15em; }
.kf-bubble [data-level='2'] { font-size: 1.05em; }
.kf-bubble [data-level='3'] { font-size: 1em; }
.kf-bubble ul, .kf-bubble ol { padding-inline-start: 1.35em; }
.kf-bubble li + li { margin-top: 0.2em; }
.kf-bubble blockquote { padding-inline-start: 0.8em; border-inline-start: 3px solid var(--_border); color: var(--_text-muted); }
.kf-bubble a { color: var(--_link); text-decoration: underline; text-underline-offset: 2px; }
.kf-bubble code {
	font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace;
	font-size: 0.875em;
	padding: 0.1em 0.35em; border-radius: 5px;
	background: var(--_code-background);
}
.kf-bubble pre {
	padding: 10px 12px; border-radius: 10px;
	background: var(--_code-background);
	overflow-x: auto; white-space: pre;
}
.kf-table { overflow-x: auto; max-width: 100%; }
.kf-table table { border-collapse: collapse; font-size: 0.9375em; line-height: 1.4; }
/* Words stay whole; a cell with a long text wraps, and the box scrolls. */
.kf-table th, .kf-table td { padding: 5px 14px 5px 0; min-width: 4em; max-width: 18em; text-align: start; vertical-align: top; overflow-wrap: break-word; border-bottom: 1px solid var(--_border); }
.kf-table th { font-weight: 650; white-space: nowrap; }
.kf-table th:last-child, .kf-table td:last-child { padding-right: 0; }
.kf-table tbody tr:last-child td { border-bottom: 0; }
.kf-bubble hr { border: 0; border-top: 1px solid var(--_border); margin: 0.9em 0; }
.kf-bubble s { opacity: 0.75; }
.kf-bubble pre code { padding: 0; background: none; font-size: 0.8125em; line-height: 1.55; }

.kf-sent-files { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 4px; align-items: flex-end; }
.kf-sent-file {
	display: inline-flex; align-items: center; gap: 6px; max-width: 100%;
	padding: 4px 10px; border-radius: 999px;
	background: var(--_bot-background); color: var(--_text);
	font-size: 0.8125em;
}
.kf-sent-file .kf-icon { width: 14px; height: 14px; color: var(--_text-muted); }
.kf-sent-file span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.kf-actions { display: flex; gap: 2px; padding-inline: 4px; }
.kf-action {
	display: inline-flex; align-items: center; gap: 4px;
	padding: 3px 8px; border-radius: 8px;
	font-size: 0.75em; color: var(--_text-muted);
	transition: background-color 120ms ease, color 120ms ease;
}
.kf-action .kf-icon { width: 14px; height: 14px; }
.kf-action:hover:not(:disabled) { background: var(--_hover); color: var(--_text); }

.kf-message[data-status='empty'] .kf-bubble { color: var(--_text-muted); font-style: italic; }
.kf-message[data-status='error'] .kf-bubble {
	display: flex; gap: 10px; align-items: flex-start;
	background: var(--_error-background); color: var(--_error-text);
	border: 1px solid color-mix(in srgb, var(--_error-text) 30%, transparent);
}
.kf-message[data-status='error'] .kf-bubble > .kf-icon { margin-top: 2px; width: 18px; height: 18px; }
.kf-error-detail { display: block; margin-top: 2px; font-size: 0.8125em; opacity: 0.9; }
.kf-message[data-status='error'] .kf-action { color: var(--_error-text); font-weight: 600; }

.kf-typing { align-self: flex-start; }
.kf-typing .kf-bubble { display: inline-flex; gap: 4px; align-items: center; padding: 14px 16px; }
.kf-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--_text-muted); animation: kf-bounce 1.2s infinite ease-in-out; }
.kf-dot:nth-child(2) { animation-delay: 0.15s; }
.kf-dot:nth-child(3) { animation-delay: 0.3s; }
@keyframes kf-bounce {
	0%, 60%, 100% { transform: translateY(0); opacity: 0.5; }
	30% { transform: translateY(-4px); opacity: 1; }
}

/* ---------- Composer ---------- */

.kf-composer {
	flex: none;
	padding: 10px var(--_space) var(--_space);
	background: var(--_surface);
	border-top: 1px solid var(--_border);
}
.kf-files { display: flex; flex-wrap: wrap; gap: 6px; margin: 0 0 8px; padding: 0; list-style: none; }
.kf-chip {
	display: inline-flex; align-items: center; gap: 6px; max-width: 100%;
	padding: 3px 3px 3px 10px; border-radius: 999px;
	background: var(--_bot-background);
	font-size: 0.8125em;
}
.kf-chip-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.kf-chip-size { color: var(--_text-muted); flex: none; }
.kf-chip .kf-icon-button { width: 24px; height: 24px; border-radius: 50%; }
.kf-chip .kf-icon-button .kf-icon { width: 14px; height: 14px; }
.kf-notice { margin: 0 4px 8px; font-size: 0.8125em; color: var(--_error-text); }
/* Kept in the tree while empty, so screen readers announce what appears in it. */
.kf-notice:empty { margin: 0; }

.kf-input-row {
	display: flex; align-items: flex-end; gap: 6px;
	padding: 5px 5px 5px 14px;
	border: 1px solid var(--_input-border); border-radius: 22px;
	background: var(--_background);
	transition: border-color 120ms ease, box-shadow 120ms ease;
}
.kf-input-row.kf-with-attach { padding-left: 5px; }
.kf-input-row:focus-within {
	border-color: var(--_focus);
	box-shadow: 0 0 0 3px color-mix(in srgb, var(--_focus) 22%, transparent);
}
.kf-input {
	flex: 1; min-width: 0;
	min-height: 34px; max-height: 160px;
	padding: 6px 0; margin: 0;
	border: 0; outline: none; resize: none; overflow-y: auto;
	background: transparent; color: var(--_text);
	font: inherit; line-height: 1.45;
}
/* The row draws the focus ring; the textarea's own outline would double it. */
.kf-input:focus-visible { outline: none; }
/* iOS zooms the page into a field whose text is under 16px when it takes
   focus, and does not zoom back out. A touch screen gets at least 16px; a
   mouse keeps the widget's own size. */
@media (pointer: coarse) {
	.kf-input { font-size: max(16px, 1em); }
}
.kf-input::placeholder { color: var(--_text-muted); opacity: 1; }
.kf-attach { width: 34px; height: 34px; border-radius: 50%; }
.kf-send {
	display: grid; place-items: center; flex: none;
	width: 34px; height: 34px; border-radius: 50%;
	background: var(--_accent); color: var(--_accent-text);
	transition: opacity 120ms ease, transform 120ms ease;
}
.kf-send:hover:not(:disabled) { filter: brightness(1.08); }
.kf-send:active:not(:disabled) { transform: scale(0.94); }
.kf-send:disabled { opacity: 0.4; }
.kf-send .kf-icon { width: 18px; height: 18px; }

.kf-footer {
	margin: 8px 0 0; text-align: center; font-size: 0.75em; color: var(--_text-muted);
}
.kf-footer a { color: inherit; text-decoration: none; }
.kf-footer a:hover { text-decoration: underline; }

@media (prefers-reduced-motion: reduce) {
	.kf-root *, .kf-root *::before, .kf-root *::after {
		animation-duration: 0.01ms !important; animation-iteration-count: 1 !important;
		transition-duration: 0.01ms !important; scroll-behavior: auto !important;
	}
}
`;

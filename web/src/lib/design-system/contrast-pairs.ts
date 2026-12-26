// The colour pairs the Kunyit token set must keep legible, checked in both
// themes by tokens.contrast.test.ts.
//
// This list was rebuilt from the wording of FEAT-p75n7j's second acceptance
// criterion because the audit's contrast-report-v2.txt (92 pairs) is not
// available in this repository. It holds 49 pairs per theme (98 in all). If
// the report is recovered, reconcile against it by ADDING pairs, never by
// dropping one: the count test below the list fails on a removal.

export type PairKind = 'text' | 'non-text' | 'state';

export interface ContrastPair {
	fg: string;
	bg: string;
	/** Opaque backdrop a translucent `bg` is composited over (default --kf-raised). */
	over?: string;
	min: number;
	kind: PairKind;
}

const TEXT = 4.5;
const NON_TEXT = 3;

const text = (fg: string, bg: string, over?: string): ContrastPair => ({ fg, bg, over, min: TEXT, kind: 'text' });
const line = (fg: string, bg: string): ContrastPair => ({ fg, bg, min: NON_TEXT, kind: 'non-text' });

const READING_SURFACES = ['--kf-bg', '--kf-raised', '--kf-overlay'];
const ALL_SURFACES = ['--kf-canvas', '--kf-bg', '--kf-panel', '--kf-raised', '--kf-overlay'];
const STATUSES = ['success', 'warning', 'danger', 'info'];
const CATEGORIES = ['trigger', 'ai', 'flow', 'data', 'app', 'utility'];

export const TOKEN_PAIRS: ContrastPair[] = [
	// text ≥ 4.5:1
	...['--kf-fg', '--kf-fg-muted', '--kf-fg-subtle'].flatMap((fg) => READING_SURFACES.map((bg) => text(fg, bg))),
	...['--kf-accent', '--kf-accent-hover', '--kf-accent-press'].map((bg) => text('--kf-accent-fg', bg)),
	text('--kf-accent-text', '--kf-bg'),
	...STATUSES.map((s) => text(`--kf-${s}`, '--kf-raised')),
	...STATUSES.map((s) => text(`--kf-${s}`, `--kf-${s}-subtle`, '--kf-raised')),
	...STATUSES.map((s) => text(`--kf-${s}-fill-fg`, `--kf-${s}-fill`)),
	// non-text ≥ 3:1
	...ALL_SURFACES.map((bg) => line('--kf-focus', bg)),
	...ALL_SURFACES.map((bg) => line('--kf-selection', bg)),
	...['--kf-edge', '--kf-edge-hover', '--kf-edge-attachment'].map((fg) => line(fg, '--kf-canvas')),
	...CATEGORIES.map((cat) => line(`--kf-cat-${cat}`, '--kf-raised')),
	// FEAT-xj5tv6: ports are neutral chrome on the canvas, and the picker's
	// keyboard row is marked by a selection rule on the hover surface.
	line('--kf-port', '--kf-canvas'),
	line('--kf-port', '--kf-raised'),
	line('--kf-selection', '--kf-hover'),
	// FEAT-kpn0m3: the Fixed | Expression switch is a hover-surface track whose
	// idle segment is muted text and whose expression segment is accent text
	// on the selection row, which is translucent over that track.
	text('--kf-fg-muted', '--kf-hover', '--kf-panel'),
	text('--kf-accent-text', '--kf-selection-row', '--kf-hover'),
	// FEAT-xj5tv6 AC4: a note's own text, and the node labels that sit on a
	// note, on each of the seven sticky fills.
	...[1, 2, 3, 4, 5, 6, 7].map((index) => text('--kf-sticky-text', `--kf-sticky-${index}-fill`)),
	...[1, 2, 3, 4, 5, 6, 7].map((index) => text('--kf-fg', `--kf-sticky-${index}-fill`))
];

/**
 * The run-state badges (FEAT-4bvcrb): a badge is a fill in its state's hue
 * with the glyph and the item count cut out of it in the canvas colour. The
 * count is text (≥ 4.5:1 on the fill), and the same ratio is the badge against
 * the canvas it sits on (≥ 3:1 asked). The edge's item-count pill is muted
 * text on the card.
 */
export const RUN_STATE_PAIRS: ContrastPair[] = [
	...['running', 'success', 'warning', 'error', 'waiting', 'pinned'].map((state) => text('--kf-canvas', `--kf-run-${state}`)),
	text('--muted-foreground', '--card'),
	text('--muted-foreground', '--kf-canvas')
];

/**
 * Pairs the design budget (FEAT-egm8bf AC3) found failing on a live page:
 * a status badge's text on its subtle fill over the page background (not only
 * over --kf-raised), and the canvas credit link on the canvas.
 */
export const PAGE_PAIRS: ContrastPair[] = [
	...STATUSES.map((s) => text(`--kf-${s}`, `--kf-${s}-subtle`, '--kf-bg')),
	text('--kf-fg-muted', '--kf-canvas'),
	// The Delete button of a confirmation: danger on its own wash, in a dialog.
	text('--kf-danger', '--kf-danger-subtle', '--kf-overlay'),
	// FEAT-f3hx3a criterion 4: a skeleton row reads as a placeholder on the
	// page, at least 1.3:1, in both themes.
	{ fg: '--kf-skeleton', bg: '--kf-bg', min: 1.3, kind: 'state' }
];

/**
 * The colours of a template's parts (template-colours.svelte), in the box an
 * expression is typed in and in its list of suggestions, whose current row is
 * on --accent.
 */
export const TEMPLATE_PAIRS: ContrastPair[] = ['--kf-accent-text', '--code-keyword', '--code-function', '--code-string', '--code-number'].flatMap((fg) =>
	['--background', '--popover', '--accent'].map((bg) => text(fg, bg))
);

/** Guards the shadcn/Tailwind aliases that existing markup still uses. */
export const ALIAS_PAIRS: ContrastPair[] = [
	text('--foreground', '--background'),
	text('--foreground', '--card'),
	text('--foreground', '--popover'),
	text('--muted-foreground', '--background'),
	text('--muted-foreground', '--card'),
	text('--muted-foreground', '--muted'),
	text('--primary-foreground', '--primary'),
	text('--destructive', '--background'),
	text('--destructive', '--card'),
	text('--destructive-foreground', '--destructive'),
	text('--success', '--background'),
	text('--warning', '--background'),
	text('--warning-foreground', '--warning'),
	text('--sidebar-foreground', '--sidebar'),
	text('--accent-foreground', '--accent'),
	// FEAT-r8ph93: link text lives on --kf-accent-text, never on the kunyit
	// fill (1.7:1 in light) or on shadcn's --accent hover surface.
	text('--kf-accent-text', '--background'),
	text('--kf-accent-text', '--card'),
	text('--kf-accent-text', '--popover'),
	// The edge of a field, on the page, a card, a dialog and the side panel.
	...['--background', '--card', '--popover', '--kf-panel'].map((bg) => line('--input', bg))
	// --primary as text is deliberately absent: the kunyit fill is 1.7:1 on
	// white in light. Text that should read in the accent moved to
	// --kf-accent-text under FEAT-r8ph93, and palette-lint.test.ts refuses
	// that utility outright.
];

/**
 * The hover and pressed surfaces must read as a change on every surface a
 * hoverable row or control sits on, and as two different steps. A light
 * --kf-hover of .955 on the .962 panel was 1.02:1, so the sidebar's hover and
 * current-page fill vanished. 1.08:1 is the floor; it is a surface step, not
 * a text or boundary contrast.
 */
const STATE_SURFACES = ['--kf-bg', '--kf-panel', '--kf-raised', '--kf-overlay'];
const state = (fg: string, bg: string, min = 1.08): ContrastPair => ({ fg, bg, min, kind: 'state' });
export const STATE_PAIRS: ContrastPair[] = [
	...STATE_SURFACES.flatMap((bg) => [state('--kf-hover', bg), state('--kf-pressed', bg)]),
	state('--kf-pressed', '--kf-hover', 1.05)
];

/** Host accents an embed may set; the derived ink/white text must stay ≥ 4.5:1 on each. */
export const HOST_ACCENTS = ['#0ea5e9', '#1d4ed8', '#16a34a', '#dc2626', '#0891b2', '#111827'];

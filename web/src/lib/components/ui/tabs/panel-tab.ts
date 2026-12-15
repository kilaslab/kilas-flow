/**
 * The one tab style of the editor's side panels: the node inspector, the run
 * panel's Data | Console switch and the version history.
 *
 * Each of those once drew its own tabs, so moving between them changed the
 * tab height, size and underline. A panel tab is 28px tall, 13px at weight
 * 500 in every state (the selected tab is told by colour and the underline,
 * so it never changes width), and the selected tab carries a 2px
 * `--kf-selection` underline, a token checked at 3:1 against every surface in
 * contrast-pairs.
 *
 * It keys on `aria-selected`, which a hand-rolled `role="tab"` button and a
 * bits-ui Tabs trigger both set, so one string serves both.
 */
export const panelTabClass =
	'h-7 shrink-0 border-b-2 border-transparent px-0 py-0 text-[0.8125rem] leading-none font-medium text-muted-foreground transition-colors hover:text-foreground aria-selected:border-(--kf-selection) aria-selected:text-foreground';

/** The row the panel tabs sit in, ruled off from the panel below. Padding is the panel's own. */
export const panelTabListClass = 'flex shrink-0 items-end gap-3 border-b border-border';

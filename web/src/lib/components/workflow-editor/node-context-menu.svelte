<script lang="ts" generics="Action extends string">
	import { onMount } from 'svelte';

	import { clampMenuPosition, nextMenuIndex, type MenuItem, type Point, type Size } from '#lib/workflow-editor/node-menu.js';
	import { formatKeys } from '#lib/workflow-editor/shortcuts.js';

	/**
	 * The menu a right click (or Shift+F10 / the context-menu key) opens on a
	 * node, a wire, a selection or the empty canvas.
	 *
	 * It owns what a menu owns: where it sits, which item has focus, and when it
	 * goes away. What the items do belongs to the editor, which already has each
	 * one behind a shortcut, so this component is told the items and reports the
	 * one chosen.
	 *
	 * Keyboard: the first item takes focus on open, the arrows wrap, Home and End
	 * jump, Enter and Space activate the focused item (they are buttons), Escape
	 * and Tab close it and give focus back to the node it came from. A press
	 * anywhere outside closes it without taking focus, because the user is
	 * already pointing somewhere else.
	 */
	let {
		at,
		area,
		items,
		label,
		mac,
		onSelect,
		onClose
	}: {
		/** Where the menu was asked for, in the canvas region's own coordinates. */
		at: Point;
		/** The canvas region's size, which the menu must stay inside. */
		area: Size;
		items: MenuItem<Action>[];
		/** The accessible name: which node, or how many, the menu acts on. */
		label: string;
		mac: boolean;
		onSelect: (action: Action) => void;
		/** `restoreFocus` is false when the user pressed somewhere else; `onCanvas` when that was on the canvas. */
		onClose: (options: { restoreFocus: boolean; onCanvas?: boolean }) => void;
	} = $props();

	let menu = $state<HTMLDivElement>();
	let width = $state(0);
	let height = $state(0);
	const position = $derived(clampMenuPosition(at, { width, height }, area));

	function entries(): HTMLButtonElement[] {
		return menu ? [...menu.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')] : [];
	}

	onMount(() => {
		// The menu is moved inside the canvas once measured; scrolling to the item
		// before that would shift the canvas under it.
		entries()[0]?.focus({ preventScroll: true });
	});

	function onMenuKeydown(event: KeyboardEvent) {
		if (event.key === 'Tab') {
			// A menu is not part of the tab order: Tab leaves it, as in a native one.
			event.preventDefault();
			onClose({ restoreFocus: true });
			return;
		}
		const list = entries();
		const current = list.indexOf(globalThis.document.activeElement as HTMLButtonElement);
		const next = nextMenuIndex(list.length, current, event.key);
		if (next === current) return;
		event.preventDefault();
		list[next]?.focus();
	}

	/** On the window so Escape still closes the menu if focus has strayed out of it. */
	function onWindowKeydown(event: KeyboardEvent) {
		if (event.key !== 'Escape') return;
		event.preventDefault();
		onClose({ restoreFocus: true });
	}

	function onOutsidePress(event: PointerEvent) {
		if (menu && event.target instanceof Node && menu.contains(event.target)) return;
		onClose({ restoreFocus: false, onCanvas: event.target instanceof Node && Boolean(menu?.parentElement?.contains(event.target)) });
	}
</script>

<!-- Capture phase: Svelte Flow stops the press on a node and on the pane from
     bubbling, which is how a menu that listened in the bubble phase stayed open
     over the very thing the user clicked. The wheel is not listened for here:
     the editor closes the menu when a pan or zoom of the canvas starts, which
     a trackpad's momentum scroll from just before the click does not count
     as, so it cannot close the menu the moment it opened. -->
<svelte:window onkeydown={onWindowKeydown} onpointerdowncapture={onOutsidePress} onresize={() => onClose({ restoreFocus: false })} onblur={() => onClose({ restoreFocus: false })} />

<div
	bind:this={menu}
	bind:clientWidth={width}
	bind:clientHeight={height}
	role="menu"
	tabindex="-1"
	aria-label={label}
	aria-orientation="vertical"
	data-testid="node-context-menu"
	class="focus-region nodrag nopan absolute z-40 min-w-44 max-w-72 origin-top-left overflow-y-auto rounded-lg bg-popover p-1 text-popover-foreground shadow-(--kf-shadow-2) ring-1 ring-foreground/10 duration-(--kf-dur-base) ease-(--kf-ease-out) animate-in fade-in-0 zoom-in-95"
	style={`left: ${position.x}px; top: ${position.y}px; max-height: ${Math.max(120, area.height - 16)}px`}
	onkeydown={onMenuKeydown}
	oncontextmenu={(event) => event.preventDefault()}
>
	{#each items as item (item.action)}
		{#if item.separatorBefore}
			<div role="separator" class="my-1 h-px bg-border"></div>
		{/if}
		<button
			type="button"
			role="menuitem"
			tabindex="-1"
			data-menu-action={item.action}
			class="focus-inset flex w-full select-none items-center gap-4 rounded-md px-2 py-1 text-left text-sm active:bg-(--kf-pressed) {item.danger ? 'text-destructive hover:bg-destructive/10 focus:bg-destructive/10' : 'hover:bg-accent hover:text-accent-foreground focus:bg-accent focus:text-accent-foreground'}"
			onpointermove={(event) => event.currentTarget.focus({ preventScroll: true })}
			onclick={() => onSelect(item.action)}
		>
			<span class="min-w-0 flex-1 break-words">{item.label}</span>
			{#if item.keys}
				<kbd class="font-sans text-xs text-muted-foreground">{formatKeys(item.keys, mac)}</kbd>
			{/if}
		</button>
	{/each}
</div>

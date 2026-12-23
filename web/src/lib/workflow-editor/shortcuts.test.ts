import { describe, expect, it } from 'vitest';

import { SHORTCUT_REFERENCE, ariaKeyShortcuts, canvasShortcut, controlOwnsKey, editorShortcut, isCharacterKey, formatKeys, isMacPlatform, isTypingTarget, withShortcut } from './shortcuts';

const press = (key: string, modifiers: Partial<{ metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; code: string }> = {}) => ({
	key,
	...modifiers
});

describe('canvas keymap', () => {
	it('maps undo and redo to both spellings n8n accepts', () => {
		expect(canvasShortcut(press('z', { metaKey: true }))).toBe('undo');
		expect(canvasShortcut(press('z', { ctrlKey: true }))).toBe('undo');
		expect(canvasShortcut(press('z', { metaKey: true, shiftKey: true }))).toBe('redo');
		expect(canvasShortcut(press('Z', { metaKey: true, shiftKey: true }))).toBe('redo');
		expect(canvasShortcut(press('y', { ctrlKey: true }))).toBe('redo');
	});

	it('maps the editing keys', () => {
		expect(canvasShortcut(press('c', { metaKey: true }))).toBe('copy');
		expect(canvasShortcut(press('v', { metaKey: true }))).toBe('paste');
		expect(canvasShortcut(press('d', { metaKey: true }))).toBe('duplicate');
		expect(canvasShortcut(press('a', { metaKey: true }))).toBe('select-all');
		expect(canvasShortcut(press('s', { metaKey: true }))).toBe('save');
		expect(canvasShortcut(press('F2'))).toBe('rename');
		expect(canvasShortcut(press('Enter'))).toBe('open-selection');
	});

	// n8n's own map (UXE-10): the keys an n8n user presses without looking.
	// P joined them with FEAT-jrrqs2, when pinning became a thing the key
	// could toggle.
	it('maps the n8n keys for running, cutting, disabling, pinning and annotating', () => {
		expect(canvasShortcut(press('Enter', { metaKey: true }))).toBe('execute');
		expect(canvasShortcut(press('Enter', { ctrlKey: true }))).toBe('execute');
		expect(canvasShortcut(press('x', { metaKey: true }))).toBe('cut');
		expect(canvasShortcut(press('x', { ctrlKey: true }))).toBe('cut');
		expect(canvasShortcut(press('d'))).toBe('toggle-disabled');
		expect(canvasShortcut(press('D'))).toBe('toggle-disabled');
		expect(canvasShortcut(press('p'))).toBe('toggle-pinned');
		expect(canvasShortcut(press('P'))).toBe('toggle-pinned');
		expect(canvasShortcut(press('S', { shiftKey: true, code: 'KeyS' }))).toBe('add-sticky');
		// A plain S is not a sticky: only the shifted key is.
		expect(canvasShortcut(press('s'))).toBeNull();
		// A pinned selection is not a print dialog either: Cmd+P stays the
		// browser's, like Cmd+N.
		expect(canvasShortcut(press('p', { metaKey: true }))).toBeNull();
	});

	// Cmd+Shift+T is Chrome's "reopen closed tab" and never reaches the page.
	// Option turns T into a dead glyph on a Mac, so the physical key is read.
	it('tidies on Shift+Alt+T, by the physical key, and not on Cmd+Shift+T', () => {
		expect(canvasShortcut(press('ˇ', { shiftKey: true, altKey: true, code: 'KeyT' }))).toBe('tidy');
		expect(canvasShortcut(press('T', { shiftKey: true, altKey: true, code: 'KeyT' }))).toBe('tidy');
		expect(canvasShortcut(press('t', { metaKey: true, shiftKey: true, code: 'KeyT' }))).toBeNull();
		// Alt alone with a letter is a typed character on some layouts, not a shortcut.
		expect(canvasShortcut(press('∂', { altKey: true, code: 'KeyD' }))).toBeNull();
	});

	it('maps the viewport and discovery keys', () => {
		expect(canvasShortcut(press('1'))).toBe('fit-view');
		expect(canvasShortcut(press('0'))).toBe('reset-zoom');
		expect(canvasShortcut(press('+'))).toBe('zoom-in');
		expect(canvasShortcut(press('='))).toBe('zoom-in');
		expect(canvasShortcut(press('-'))).toBe('zoom-out');
		expect(canvasShortcut(press('Tab'))).toBe('add-step');
		expect(canvasShortcut(press('n'))).toBe('add-step');
		expect(canvasShortcut(press('N'))).toBe('add-step');
		expect(canvasShortcut(press('?'))).toBe('help');
	});

	it('claims the keys it lists in the help overlay, and nothing else', () => {
		const claimed: Record<string, true> = {};
		for (const entry of SHORTCUT_REFERENCE) {
			claimed[entry.action] = true;
			expect(entry.keys).not.toBe('');
		}
		expect(claimed.undo).toBe(true);
		expect(claimed.help).toBe(true);
		// P is listed for the overlay, so the overlay test of BUG-3k12ky covers
		// it by construction — but the claim is asserted here too, because a
		// pin key that is bound and not listed is the help overlay lying.
		expect(claimed['toggle-pinned']).toBe(true);

		// A Cmd combination the canvas does not handle must not fall through to
		// the plain-letter meaning: Cmd+N is the browser's new window.
		expect(canvasShortcut(press('n', { metaKey: true }))).toBeNull();
		expect(canvasShortcut(press('k', { metaKey: true }))).toBeNull();
		expect(canvasShortcut(press('Escape'))).toBeNull();
		expect(canvasShortcut(press('q'))).toBeNull();
		expect(canvasShortcut(press('Shift'))).toBeNull();
	});
});

describe('isTypingTarget', () => {
	it('is true for the controls that own the keyboard', () => {
		expect(isTypingTarget({ tagName: 'INPUT' } as unknown as EventTarget)).toBe(true);
		expect(isTypingTarget({ tagName: 'TEXTAREA' } as unknown as EventTarget)).toBe(true);
		expect(isTypingTarget({ tagName: 'SELECT' } as unknown as EventTarget)).toBe(true);
		expect(isTypingTarget({ tagName: 'DIV', isContentEditable: true } as unknown as EventTarget)).toBe(true);
		// A plain element inside a rich-text host inherits the editable flag.
		expect(
			isTypingTarget({ tagName: 'SPAN', closest: (selector: string) => (selector.includes('contenteditable') ? {} : null) } as unknown as EventTarget)
		).toBe(true);
	});

	it('is true for a styled select, a button with the combobox role, and for what is inside it', () => {
		const inCombobox = (selector: string) => (selector.includes('combobox') ? {} : null);
		expect(isTypingTarget({ tagName: 'BUTTON', closest: inCombobox } as unknown as EventTarget)).toBe(true);
		expect(isTypingTarget({ tagName: 'SPAN', closest: inCombobox } as unknown as EventTarget)).toBe(true);
		// A plain button is not: the canvas keeps its keys there.
		expect(isTypingTarget({ tagName: 'BUTTON', closest: () => null } as unknown as EventTarget)).toBe(false);
	});

	it('gives a focused styled select the keys a native one owned, so a typed letter never reaches the canvas', () => {
		const trigger = { tagName: 'BUTTON', closest: (selector: string) => (selector.includes('combobox') ? {} : null) } as unknown as EventTarget;
		for (const key of ['d', 'p', 'Delete', 'Backspace', 'ArrowDown', 'Enter', ' ']) {
			expect(editorShortcut(press(key), trigger), key).toBeNull();
		}
		expect(editorShortcut(press('s', { metaKey: true }), trigger)).toBe('save');
	});

	it('is false for the canvas itself', () => {
		expect(isTypingTarget({ tagName: 'DIV' } as unknown as EventTarget)).toBe(false);
		expect(isTypingTarget(null)).toBe(false);
	});
});

describe('controlOwnsKey', () => {
	it('gives every key to a field the user is typing in', () => {
		expect(controlOwnsKey({ tagName: 'INPUT' } as unknown as EventTarget, 'Enter')).toBe(true);
		expect(controlOwnsKey({ tagName: 'TEXTAREA' } as unknown as EventTarget, 's')).toBe(true);
		expect(controlOwnsKey({ tagName: 'SELECT' } as unknown as EventTarget, 'Enter')).toBe(true);
	});

	// Enter opens the selected node on the canvas and activates a focused
	// button or link. Without this the editor took the press the user aimed at
	// the control.
	it('gives Enter to the button or link that has focus', () => {
		expect(controlOwnsKey({ tagName: 'BUTTON' } as unknown as EventTarget, 'Enter')).toBe(true);
		expect(controlOwnsKey({ tagName: 'A' } as unknown as EventTarget, 'Enter')).toBe(true);
		// A control built from a div is still a button to the keyboard.
		expect(
			controlOwnsKey(
				{ tagName: 'SPAN', closest: (selector: string) => (selector.includes('role="button"') ? {} : null) } as unknown as EventTarget,
				'Enter'
			)
		).toBe(true);
	});

	// Tab is keyboard navigation (BUG-ywbvfa). On the canvas it opens the node
	// picker, n8n-style, but on a toolbar button, an inspector control or a tab
	// it must move focus: swallowing it there trapped a keyboard user on the
	// first control of the editor.
	it('gives Tab to a focused control and keeps it for add-step on the canvas', () => {
		const role = (r: string) =>
			({ tagName: 'DIV', closest: (selector: string) => (selector.includes(`role="${r}"`) ? {} : null) }) as unknown as EventTarget;
		expect(controlOwnsKey({ tagName: 'BUTTON' } as unknown as EventTarget, 'Tab')).toBe(true);
		expect(controlOwnsKey({ tagName: 'A' } as unknown as EventTarget, 'Tab')).toBe(true);
		expect(controlOwnsKey({ tagName: 'SUMMARY' } as unknown as EventTarget, 'Tab')).toBe(true);
		for (const r of ['button', 'tab', 'menuitem', 'switch', 'checkbox', 'option', 'combobox']) {
			expect(controlOwnsKey(role(r), 'Tab'), r).toBe(true);
		}
		// The canvas region, a node (role="group") and the page itself.
		expect(controlOwnsKey({ tagName: 'DIV', closest: () => null } as unknown as EventTarget, 'Tab')).toBe(false);
		expect(controlOwnsKey(role('group'), 'Tab')).toBe(false);
		expect(controlOwnsKey({ tagName: 'BODY' } as unknown as EventTarget, 'Tab')).toBe(false);
		expect(controlOwnsKey(null, 'Tab')).toBe(false);
		expect(editorShortcut(press('Tab'), { tagName: 'BUTTON' } as unknown as EventTarget)).toBeNull();
		expect(editorShortcut(press('Tab'), { tagName: 'DIV', closest: () => null } as unknown as EventTarget)).toBe('add-step');
	});

	// The dock's top edge, its Chat/Logs line and the right rail's grip are
	// focusable separators (the WAI-ARIA window splitter). Tab on one opened
	// the node picker, and Enter, d or p acted on the canvas selection; a
	// focused handle owns its keys, save aside.
	// The logs and chat dock: focus on a reply, a log row or a dock button
	// left the canvas selection out of sight, yet Ctrl+X cut it, Ctrl+C copied
	// it, d and p toggled it, and Tab or n opened the node picker.
	it('gives every key but save to anything inside the dock', () => {
		const inDock = (tagName: string) =>
			({ tagName, closest: (selector: string) => (selector === '[data-owns-keys]' ? {} : null) }) as unknown as EventTarget;
		for (const target of [inDock('BUTTON'), inDock('DIV'), inDock('LI'), inDock('A')]) {
			for (const key of ['Tab', 'Enter', 'd', 'p', 'n', 'x', 'c', 'Delete', '?']) {
				expect(controlOwnsKey(target, key), key).toBe(true);
			}
			expect(editorShortcut(press('x', { ctrlKey: true }), target)).toBeNull();
			expect(editorShortcut(press('c', { ctrlKey: true }), target)).toBeNull();
			expect(editorShortcut(press('d'), target)).toBeNull();
			expect(editorShortcut(press('Tab'), target)).toBeNull();
			expect(editorShortcut(press('s', { ctrlKey: true }), target)).toBe('save');
		}
		// A node on the canvas keeps its keys.
		const node = { tagName: 'DIV', closest: (selector: string) => (selector.includes('role="group"') ? {} : null) } as unknown as EventTarget;
		expect(editorShortcut(press('d'), node)).toBe('toggle-disabled');
	});

	it('gives every key but save to a focused resize handle', () => {
		const separator = { tagName: 'DIV', closest: (selector: string) => (selector.includes('role="separator"') ? {} : null) } as unknown as EventTarget;
		for (const key of ['Tab', 'Enter', 'd', 'p', 'n', 'ArrowUp', '1', '?']) {
			expect(controlOwnsKey(separator, key), key).toBe(true);
		}
		expect(editorShortcut(press('Tab'), separator)).toBeNull();
		expect(editorShortcut(press('Enter'), separator)).toBeNull();
		expect(editorShortcut(press('d'), separator)).toBeNull();
		expect(editorShortcut(press('s', { ctrlKey: true }), separator)).toBe('save');
		// The canvas around it keeps its keys.
		expect(editorShortcut(press('d'), { tagName: 'DIV', closest: () => null } as unknown as EventTarget)).toBe('toggle-disabled');
	});

	// Svelte Flow's multi-select box (.svelte-flow__selection-wrapper) is a
	// role="button" with tabindex -1 that takes focus after a marquee
	// selection. It is a control by role, so Tab leaves it rather than opening
	// the picker; pinned so the choice is deliberate if Svelte Flow or this
	// rule changes.
	it('lets Tab leave the multi-select box (a role="button") instead of opening the picker', () => {
		const selectionBox = {
			tagName: 'DIV',
			className: 'svelte-flow__selection-wrapper',
			closest: (selector: string) => (selector.includes('role="button"') ? {} : null)
		} as unknown as EventTarget;
		expect(controlOwnsKey(selectionBox, 'Tab')).toBe(true);
		expect(editorShortcut(press('Tab'), selectionBox)).toBeNull();
	});

	// Only Enter is contended: a button does not own Cmd+S, and the canvas
	// shortcut for it has to keep working while one has focus.
	it('leaves the canvas keys a focused button does not own', () => {
		expect(controlOwnsKey({ tagName: 'BUTTON' } as unknown as EventTarget, 's')).toBe(false);
		expect(controlOwnsKey({ tagName: 'A' } as unknown as EventTarget, 'z')).toBe(false);
		expect(controlOwnsKey({ tagName: 'DIV' } as unknown as EventTarget, 'Enter')).toBe(false);
		expect(controlOwnsKey(null, 'Enter')).toBe(false);
	});
});

// UXE-11: Cmd+S inside a parameter opened the browser's "Save page as…".
describe('editorShortcut', () => {
	const input = { tagName: 'INPUT' } as unknown as EventTarget;
	const pane = { tagName: 'DIV' } as unknown as EventTarget;

	it('saves from inside a field the user is typing in', () => {
		expect(editorShortcut(press('s', { metaKey: true }), input)).toBe('save');
		expect(editorShortcut(press('s', { ctrlKey: true }), input)).toBe('save');
	});

	it('leaves every other key to the field', () => {
		expect(editorShortcut(press('a', { metaKey: true }), input)).toBeNull();
		expect(editorShortcut(press('z', { metaKey: true }), input)).toBeNull();
		expect(editorShortcut(press('x', { metaKey: true }), input)).toBeNull();
		expect(editorShortcut(press('d'), input)).toBeNull();
		expect(editorShortcut(press('Enter', { metaKey: true }), input)).toBeNull();
	});

	it('is the canvas keymap everywhere else', () => {
		expect(editorShortcut(press('a', { metaKey: true }), pane)).toBe('select-all');
		expect(editorShortcut(press('d'), pane)).toBe('toggle-disabled');
		expect(editorShortcut(press('Enter'), { tagName: 'BUTTON' } as unknown as EventTarget)).toBeNull();
	});
});

// UXE-10: the overlay printed ⌘ on every OS.
describe('formatKeys', () => {
	it('prints Mac glyphs on a Mac', () => {
		expect(formatKeys('Mod+Shift+Z', true)).toBe('⌘⇧Z');
		expect(formatKeys('Shift+Alt+T', true)).toBe('⇧⌥T');
		expect(formatKeys('Mod+Enter', true)).toBe('⌘↵');
	});

	it('prints Ctrl and named modifiers elsewhere', () => {
		expect(formatKeys('Mod+Shift+Z', false)).toBe('Ctrl+Shift+Z');
		expect(formatKeys('Shift+Alt+T', false)).toBe('Shift+Alt+T');
		expect(formatKeys('Mod+Enter', false)).toBe('Ctrl+Enter');
	});

	it('keeps plain keys and alternatives as they are', () => {
		expect(formatKeys('+ / -', false)).toBe('+ / -');
		expect(formatKeys('Tab / N', true)).toBe('Tab / N');
		expect(formatKeys('F2', false)).toBe('F2');
	});

	it('lists every reference entry in both spellings', () => {
		for (const entry of SHORTCUT_REFERENCE) {
			expect(formatKeys(entry.keys, true)).not.toContain('Mod');
			expect(formatKeys(entry.keys, false)).not.toContain('⌘');
		}
	});
});

describe('isMacPlatform', () => {
	it('reads the platform the browser reports', () => {
		expect(isMacPlatform({ platform: 'MacIntel', userAgent: '' })).toBe(true);
		expect(isMacPlatform({ platform: 'iPad', userAgent: '' })).toBe(true);
		expect(isMacPlatform({ platform: 'Win32', userAgent: 'Mozilla/5.0 (Windows NT 10.0)' })).toBe(false);
		expect(isMacPlatform({ platform: 'Linux x86_64', userAgent: 'Mozilla/5.0 (X11; Linux x86_64)' })).toBe(false);
		expect(isMacPlatform({ platform: '', userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0)' })).toBe(true);
		expect(isMacPlatform(undefined)).toBe(false);
	});
});

describe('withShortcut', () => {
	it('names the key the way the platform prints it', () => {
		expect(withShortcut('Undo', 'undo', true)).toBe('Undo (⌘Z)');
		expect(withShortcut('Undo', 'undo', false)).toBe('Undo (Ctrl+Z)');
		expect(withShortcut('Redo', 'redo', true)).toBe('Redo (⌘⇧Z)');
		expect(withShortcut('Redo', 'redo', false)).toBe('Redo (Ctrl+Shift+Z)');
		expect(withShortcut('Execute', 'execute', true)).toBe('Execute (⌘↵)');
		expect(withShortcut('Execute', 'execute', false)).toBe('Execute (Ctrl+Enter)');
		expect(withShortcut('Tidy up', 'tidy', true)).toBe('Tidy up (⇧⌥T)');
		expect(withShortcut('Tidy up', 'tidy', false)).toBe('Tidy up (Shift+Alt+T)');
	});

	it('gives each zoom button its own key, not the overlay row for both', () => {
		expect(withShortcut('Zoom in', 'zoom-in', false)).toBe('Zoom in (+)');
		expect(withShortcut('Zoom out', 'zoom-out', false)).toBe('Zoom out (-)');
		expect(withShortcut('Fit view', 'fit-view', true)).toBe('Fit view (1)');
		expect(withShortcut('Shortcuts', 'help', false)).toBe('Shortcuts (?)');
	});

	it('names only keys the canvas keymap really takes', () => {
		// Each tooltip key, pressed on the canvas, asks for the same action.
		const tooltipKeys: Record<string, ReturnType<typeof press>> = {
			undo: press('z', { ctrlKey: true }),
			redo: press('z', { ctrlKey: true, shiftKey: true }),
			save: press('s', { ctrlKey: true }),
			execute: press('Enter', { ctrlKey: true }),
			tidy: press('T', { code: 'KeyT', altKey: true, shiftKey: true }),
			'fit-view': press('1'),
			'zoom-in': press('+'),
			'zoom-out': press('-'),
			help: press('?')
		};
		for (const [action, event] of Object.entries(tooltipKeys)) {
			expect(canvasShortcut(event)).toBe(action);
		}
	});
});

describe('ariaKeyShortcuts', () => {
	it('spells the modifiers out for the platform', () => {
		expect(ariaKeyShortcuts('undo', true)).toBe('Meta+Z');
		expect(ariaKeyShortcuts('undo', false)).toBe('Control+Z');
		expect(ariaKeyShortcuts('redo', false)).toBe('Control+Shift+Z');
		expect(ariaKeyShortcuts('save', true)).toBe('Meta+S');
		expect(ariaKeyShortcuts('execute', false)).toBe('Control+Enter');
		expect(ariaKeyShortcuts('tidy', false)).toBe('Shift+Alt+T');
	});

	it('writes zoom in as = since a bare + is the separator, and zoom out as -', () => {
		expect(ariaKeyShortcuts('zoom-in', false)).toBe('=');
		expect(canvasShortcut(press('='))).toBe('zoom-in');
		expect(ariaKeyShortcuts('zoom-out', false)).toBe('-');
	});

	it('separates alternatives with a space', () => {
		expect(ariaKeyShortcuts('add-step', false)).toBe('Tab N');
	});

	it('is undefined for an action with no key', () => {
		expect(ariaKeyShortcuts('open' as never, false)).toBeUndefined();
	});
});

describe('isCharacterKey', () => {
	it('is a printed key on its own, so the keys a reader needs to get around stay', () => {
		for (const key of ['n', 'D', '1', '?', '+']) expect(isCharacterKey({ key }), key).toBe(true);
		for (const key of ['Tab', 'Enter', 'F2', 'Escape', 'ArrowUp']) expect(isCharacterKey({ key }), key).toBe(false);
		expect(isCharacterKey({ key: 's', ctrlKey: true })).toBe(false);
		expect(isCharacterKey({ key: 't', shiftKey: true, altKey: true })).toBe(false);
	});
});

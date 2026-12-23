<<<<<<< HEAD
---
title: Accessibility
description: What works without a mouse, the editor's keys, what is checked, and what is not.
---

KilasFlow aims at [WCAG 2.2](https://www.w3.org/TR/WCAG22/), level AA. This page
says what is checked and what is not. It does not claim conformance: nobody
outside the project has audited it, and it has not been tried with a real screen
reader or by people who use one.

## The editor without a mouse

Everything a workflow needs can be done from the keyboard.

| Keys | What they do |
| --- | --- |
| Tab, Shift+Tab | Go through the toolbar, the nodes, the connections and the panel |
| Enter on a node | Select it; Enter again opens it |
| Arrow keys on a selected node | Move it. With Shift, further |
| Tab on a selected node, or N | Add a step after it |
| Shift+F10 on a node | Its actions, with **Connect to…**, which draws a connection without dragging |
| Enter on a connection, then Delete | Remove it |
| Escape | Let go of the node or connection; close the open panel or menu |
| D, P, F2 | Turn the node off or on, pin its data, rename it |
| Ctrl+Enter | Execute the workflow (⌘ instead of Ctrl on a Mac) |
| Ctrl+S, Ctrl+Z | Save, undo |
| 1, 0, + and - | Show everything, normal size, zoom |
| ? | The full list |

A canvas draws only the nodes in view. On a large workflow, press 1 first, so
that Tab reaches all of them.

The width of the side panel and the height of the logs change with the arrow keys
while their edge has the focus.

### Turn off keys of one letter

If you dictate to your computer, words can arrive as key presses, and a "d"
turns a node off. Open **Keyboard shortcuts** in the toolbar and switch off
**Shortcuts of one key**. The browser remembers the choice.

## What a screen reader is told

- A node says its name, then what kind it is, whether it is off or pinned, how
  its last run ended, and which keys work on it.
- A connection says which steps it joins.
- The end of a run, a copied node, a saved change and a chat reply are announced
  as they happen.
- A field with a mistake is marked as such, and its message is read with it. A
  [hosted form](/concepts/webhooks/) that comes back incomplete opens on the
  first field to look at.
- Pages say their language, also after you switch between English and Indonesian.

## What is checked

On every change, a browser test runs [axe-core](https://github.com/dequelabs/axe-core)
with its WCAG 2.2 A and AA rules over the dashboard, the editor, a run, the
hosted form, the approval page and the hosted chat, in the dark and the light
theme. A finding that axe calls serious or critical fails the build. A second
test selects, connects and runs nodes with the keyboard alone.

A tool like axe finds only part of the problems a person would.

## What is not

- **Real screen readers, voice control and magnifiers.** The names, roles and
  announcements were read from the browser's accessibility tree.
- **Your content.** A form or chat shows the title, labels and colours you give
  it, and an [embedded editor](/guides/white-label/) takes your accent colour.
- **Node packs** from others bring their own labels.
- **Placing a node by hand** needs a drag or the arrow keys. **Tidy up** in the
  zoom controls arranges all of them with one click.

Something you can't use? [Open an
issue](https://github.com/kilaslab/kilas-flow/issues) with the page, what you
pressed and what you use to read the screen.
||||||| b575cc111
=======
---
title: Accessibility
description: What works without a mouse, the editor's keys, what is checked, and what is not.
---

KilasFlow aims at [WCAG 2.2](https://www.w3.org/TR/WCAG22/), level AA. This page
says what is checked and what is not. It does not claim conformance: nobody
outside the project has audited it, and it has not been tried with a real screen
reader or by people who use one.

## The editor without a mouse

Everything a workflow needs can be done from the keyboard.

| Keys | What they do |
| --- | --- |
| Tab, Shift+Tab | Go through the toolbar, the nodes, the connections and the panel |
| Space on a node, then Enter | Select it, then open it |
| Arrow keys on a selected node | Move it. With Shift, further |
| Tab on a selected node, or N | Add a step after it |
| Shift+F10 on a node | Its actions, with **Connect to…**, which draws a connection without dragging |
| Space on a connection, then Delete | Remove it |
| Escape | Let go of the node or connection; close the open panel or menu |
| D, P, F2 | Turn the node off or on, pin its data, rename it |
| Ctrl+Enter | Execute the workflow (⌘ instead of Ctrl on a Mac) |
| Ctrl+S, Ctrl+Z | Save, undo |
| 1, 0, + and - | Show everything, normal size, zoom |
| ? | The full list |

A canvas draws only the nodes in view. On a large workflow, press 1 first, so
that Tab reaches all of them.

The width of the side panel and the height of the logs change with the arrow keys
while their edge has the focus.

### Turn off keys of one letter

If you dictate to your computer, words can arrive as key presses, and a "d"
turns a node off. Open **Keyboard shortcuts** in the toolbar and switch off
**Shortcuts of one key**. The browser remembers the choice.

## What a screen reader is told

- A node says its name, then what kind it is, whether it is off or pinned, how
  its last run ended, and which keys work on it.
- A connection says which steps it joins.
- The end of a run, a copied node, a saved change and a chat reply are announced
  as they happen.
- A field with a mistake is marked as such, and its message is read with it. A
  [hosted form](/concepts/webhooks/) that comes back incomplete says so in its
  title and links to each field to look at.
- Pages say their language, also after you switch between English and Indonesian.

## What is checked

On every change, a browser test runs [axe-core](https://github.com/dequelabs/axe-core)
with its WCAG 2.2 A and AA rules over the dashboard, the editor, a run, the
hosted form, the approval page and the hosted chat, in the dark and the light
theme. A finding that axe calls serious or critical fails the build. A second
test selects, connects and runs nodes with the keyboard alone.

A tool like axe finds only part of the problems a person would.

## What is not

- **Real screen readers, voice control and magnifiers.** The names, roles and
  announcements were read from the browser's accessibility tree.
- **Your content.** A form or chat shows the title, labels and colours you give
  it, and an [embedded editor](/guides/white-label/) takes your accent colour.
- **Node packs** from others bring their own labels.
- **Placing a node by hand** needs a drag or the arrow keys. **Tidy up** in the
  zoom controls arranges all of them with one click.

Something you can't use? [Open an
issue](https://github.com/kilaslab/kilas-flow/issues) with the page, what you
pressed and what you use to read the screen.
>>>>>>> fix/accessibility

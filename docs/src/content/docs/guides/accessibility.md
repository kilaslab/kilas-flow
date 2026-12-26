---
title: Accessibility
description: Use the editor without a mouse, turn off one-letter keys, and see what is tested and what is not.
---

You can build and run a workflow with the keyboard alone. KilasFlow aims at [WCAG
2.2](https://www.w3.org/TR/WCAG22/), level AA, but does not claim conformance. Nobody
outside the project has audited it, and it has not been tried with a real screen reader.

## The editor without a mouse

| Keys | What they do |
| --- | --- |
| Tab, Shift+Tab | Go through the toolbar, the canvas and the panel |
| Home, End | Go to the first or the last step |
| Space on a node, then Enter | Select it, then open it |
| Arrow keys on a selected node | Move it. With Shift, further |
| Tab on a selected node, or N | Add a step after it |
| Shift+F10 on a node | Its actions, with **Connect to…**, which draws a connection |
| Space on a connection, then Delete | Remove it |
| Escape | Let go of the node or connection; close the open panel or menu |
| D, P, F2 | Turn the node off or on, pin its data, rename it |
| Ctrl+Enter | Execute the workflow (⌘ instead of Ctrl on a Mac) |
| Ctrl+S, Ctrl+Z | Save, undo |
| 1, 0, + and - | Show everything, normal size, zoom |
| ? | The full list |

- On the canvas, Tab follows the workflow: a step, its buttons and connections, what is
  attached to it, then the next step. Sticky notes come last.
- To leave a large workflow, press End and then Tab. From a step's panel, Shift+Tab goes back
  to that step.
- The arrow keys resize the side panel and the logs while their edge has the focus.
- **Tidy up** in the zoom controls arranges all nodes. Undo brings back the old places and
  the view.

### Turn off keys of one letter

If you dictate to your computer, a word can arrive as key presses, and a "d" turns a
node off. Open **Keyboard shortcuts** in the toolbar and switch off **Shortcuts of one
key**. The browser remembers the choice.

## What a screen reader is told

- A node says its name, its kind, whether it is off or pinned, how its last run ended,
  and which keys work on it. A connection says which steps it joins.
- The end of a run, a copied node, a saved change and a chat reply are announced.
- A field with a mistake is marked, and its message is read with it. A [hosted
  form](/concepts/webhooks/#form) that comes back incomplete says so in its title and
  links to each field.
- Pages say their language, English or Indonesian.

## What is tested

On every change, [axe-core](https://github.com/dequelabs/axe-core) checks the dashboard,
the editor, a run, the hosted form, the approval page and the hosted chat, in both
themes. A serious or critical finding fails the build. Other tests select,
connect and run nodes with the keyboard alone, and go through a large workflow with Tab.

Not tested:

- real screen readers, voice control and magnifiers
- your own titles, labels and colours in a form, a chat or an [embedded
  editor](/guides/white-label/)
- the labels of node packs from others

If there is something you can't use, [open an
issue](https://github.com/kilaslab/kilas-flow/issues). Say which page it is, what you
pressed and what you use to read the screen.

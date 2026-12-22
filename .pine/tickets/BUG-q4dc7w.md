---
id: BUG-q4dc7w
title: A double click near the right edge of the canvas does not open the node
status: done
priority: medium
labels:
    - editor
created: "2026-12-22T18:12:00Z"
updated: "2026-12-22T18:12:00Z"
---

# Description

Seen in a picture of the showcase: the first click of a double click selects the node and brings the side panel in over it, so the second click lands on the panel. The panel's text is selected and the node view does not open.

# Acceptance Criteria
- [x] A double click opens the node view also where the panel comes in over the node
- [x] A double click on a word in a panel that was already there still selects the word

# Implementation Plan

# Notes

The panel notes when it came in. A second press on it within half a second of that belongs to the node.

# Related Files

# Attachments

## Progress

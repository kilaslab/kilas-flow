---
id: FEAT-p4n7fd
title: The node panel keeps what is typed, fits its width and asks each thing once
status: done
priority: high
labels:
    - editor
    - ux
created: "2026-12-23T03:00:00Z"
updated: "2026-12-23T03:00:00Z"
---

# Description

A sweep over the panel of every node type (166 types, 1,034 resource and operation pairs, 64 credential forms) found edits that got lost and controls that said one thing twice. JSON saved with Ctrl+S from inside the field was not saved, and unfinished JSON was gone once another step was selected. Enter on a suggested expression put a new line instead of the suggestion. An IF's conditions were wider than the panel. The HTTP Request asked for its authentication in three places that could contradict one another. A Telegram step switched to another resource kept an operation that resource does not have. The node's type id stood under its name, and its description was cut off at the bottom.

# Acceptance Criteria
- [x] JSON is stored as it is typed, finished or not, and says when it is not valid yet
- [x] Suggestions open where the caret is, in a field and in a row, and Enter or Tab takes one
- [x] Conditions, Set rows and key-value rows fit the panel; a new row is ready to type in
- [x] HTTP Request has one Authentication setting, and only the picker that goes with it
- [x] An operation that the chosen resource does not have is replaced by one it has
- [x] An on/off setting is one line; Fixed and Expression show when the field is used
- [x] Under the name stands what the node is; the whole description closes the panel
- [x] Test shows only for credentials that can be tested

# Implementation Plan

# Notes

How the HTTP Request stores its authentication is unchanged: `signInWay` reads the three parameters as one answer and `signInParameters` writes them back. Left for later: a preview of the result on a Set or IF row.

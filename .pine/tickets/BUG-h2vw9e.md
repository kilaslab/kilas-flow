---
id: BUG-h2vw9e
title: The editor shows no parameter's description
status: done
priority: high
labels:
    - editor
    - nodes
created: "2026-12-22T19:15:00Z"
updated: "2026-12-22T19:22:00Z"
---

# Description

Found while checking that the API Endpoint node says what its Fast setting gives up: the text was in the node's definition and nowhere on screen. BUG-rjd6fm took the paragraph under every label out so that a notice would not say its text twice, and with it more than a thousand descriptions of what a parameter does.

# Acceptance Criteria
- [x] A parameter with a description offers it beside its label: on hover, by keyboard, and always on a touch screen
- [x] A notice still says its text once
- [x] An API Endpoint set to Fast says what that gives up without being asked

# Implementation Plan

# Notes

The text opens under the label and not in a tooltip, so that it can be read on a phone, selected, and kept open while the field is filled in. The button takes no space of its own, so no panel looks different at rest.

# Related Files

# Attachments

## Progress

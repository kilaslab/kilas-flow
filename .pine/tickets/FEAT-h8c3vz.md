---
id: FEAT-h8c3vz
title: A node's form shows what the chosen operation reads, and lists are rows
status: done
priority: high
labels:
    - nodes
    - editor
    - ux
created: "2026-12-23T03:45:00Z"
updated: "2026-12-23T03:45:00Z"
---

# Description

A sweep over all node types found forms that could not be filled in from the editor. Gmail and Google Drive showed every field for every operation and listed operations the chosen resource does not have. Their options were a sentence of field names with nothing to add: no CC, no attachments, nobody to share a file with. A Switch's rules and a Summarize's fields were JSON to write by hand, and the times a trigger looks for new items could not be set at all. Telegram listed "sendMessage", Notion "to_do", GitHub "Get Issues (repository)".

# Acceptance Criteria
- [x] The operations listed are the ones the chosen resource has, in every built-in node with resources
- [x] Gmail and Google Drive show each field only for the operations that read it, and their filters and options are fields
- [x] A Switch's rules and a Summarize's fields are rows; workflows that store them as a list open, run and export as before
- [x] Triggers that look for new items have a form for how often, and the most frequent row counts
- [x] Messages, prompts and SQL have a box of several lines
- [x] Sharing or deleting a folder in Drive acts on the folder named, not on the incoming item's id
- [x] The Indonesian texts cover what changed

# Implementation Plan

# Notes

An option's `visibleWhen` says what the form offers, not what the node accepts: a workflow that stores another pair still shows it and runs as it did. Left for later: Google Docs' actions, Discord's embeds and the output parser's schema are still JSON.

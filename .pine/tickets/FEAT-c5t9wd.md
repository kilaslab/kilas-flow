---
id: FEAT-c5t9wd
title: Chat replies show tables, and the public pages speak and look like their reader
status: done
priority: medium
labels:
    - chat
    - ui
    - i18n
    - docs
created: "2026-12-23T03:10:00Z"
updated: "2026-12-23T03:40:00Z"
---

# Description

A model that answered with a table left rows of pipes and dashes in the chat, and an address it wrote out was plain text. The hosted chat page was English for everyone. The API reference opened dark for everyone, on a white page until its script arrived, and offered a button to Scalar's hosted client.

# Acceptance Criteria
- [x] Tables, rules, struck text and bare http(s) addresses render in the hosted chat, the widget and the editor's test chat, and still only as DOM nodes
- [x] A wide table scrolls inside its bubble
- [x] The new marks are parsed in linear time, as the old ones are
- [x] The hosted chat's own words follow the browser's language (English, Indonesian); the author's texts stay as written
- [x] The API reference opens in the app's theme, or the device's for a published reference, from the first paint
- [x] The reference no longer links to Scalar's hosted API client

# Implementation Plan

# Notes

`sdk-chat/src/markdown.ts` and `web/src/lib/workflow-editor/chat-markdown.ts` are kept in step by hand and share their test cases.

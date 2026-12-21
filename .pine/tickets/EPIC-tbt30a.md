---
id: EPIC-tbt30a
title: Chat Trigger and its chat at n8n parity
status: done
priority: high
labels:
    - chat
    - n8n-parity
created: "2026-12-21T16:55:00Z"
updated: "2026-12-21T21:10:00Z"
---
# Description

A Chat Trigger answered only an editor panel. n8n's chat is a product surface: a chat dock under the canvas with the run's logs beside it, a hosted chat page with a shareable link, an embeddable widget, authentication, streaming, earlier messages, files, flows that ask and wait (Respond to Chat), and import and export between the two tools. This epic brings KilasFlow's chat to that level, as a clean reimplementation: n8n (Sustainable Use License) was read as a reference only.

# Goals

- FEAT-rwitwa: the canvas chat and logs dock (#359).
- FEAT-hbb8ze: the `@kilaslab/flow-chat` widget served at `/chat-widget/v1` (#357).
- FEAT-7patfk: the public Chat Trigger: hosted page, widget endpoint, authentication, streaming, earlier messages, uploads, limits (#358).
- FEAT-pla7rg: Respond to Chat, a chat that asks, waits and continues (#383).
- FEAT-odcb5w: import and export of n8n's Chat Trigger (#384).
- Browser tests and showcase scenes for the hosted chat, and the origin check on chat messages (#385).

# Notes

- FEAT-x99nzy (open): a message's files are kept in the stored execution input as base64; move them to binary storage.
- Known limits are listed on each ticket: waits last 24 hours, the canvas chat cannot answer a Respond to Chat wait.

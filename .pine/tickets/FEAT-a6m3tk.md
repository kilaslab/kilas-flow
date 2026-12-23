---
id: FEAT-a6m3tk
title: 'Execution defaults to Automatic, which is Durable for now'
status: done
priority: high
labels:
    - nodes
created: "2026-12-23T01:20:00Z"
updated: "2026-12-23T01:20:00Z"
---

# Description

An engine that picks the fast path by itself, where a crash can lose nothing that matters, needs to know which endpoints left the choice to it. The editor writes a node's defaults into the document, so once a release has shipped with Durable as the default, every endpoint made with it reads as if its author had asked for Durable.

# Acceptance Criteria
- [x] Execution has a value of its own for "not chosen", and it is the default
- [x] It behaves as Durable, and says so
- [x] A document without the parameter still works

# Implementation Plan

# Notes

# Related Files

# Attachments

## Progress

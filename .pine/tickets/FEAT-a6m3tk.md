---
id: FEAT-a6m3tk
title: 'Execution is an option, and an endpoint without it is Automatic'
status: done
priority: high
labels:
    - nodes
created: "2026-12-23T01:20:00Z"
updated: "2026-12-23T01:20:00Z"
---

# Description

An engine that picks the fast path by itself, where a crash can lose nothing that matters, needs to know which endpoints left the choice to it. The editor writes the defaults of a node's own fields into the document, so once a release has shipped with Durable as that default, every endpoint made with it reads as if its author had asked for Durable. Most people should not meet the choice at all.

# Acceptance Criteria
- [x] Execution sits under the endpoint's Options, and nothing is stored until somebody adds it
- [x] An endpoint without it, or with Automatic, works like Durable, and the option says so
- [x] The label of Fast says what a crash costs, without a click
- [x] A document saved by an unreleased build with the old field still opens and runs, as Automatic

# Implementation Plan

# Notes

# Related Files

# Attachments

## Progress

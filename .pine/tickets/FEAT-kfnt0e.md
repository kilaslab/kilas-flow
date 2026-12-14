---
id: FEAT-kfnt0e
title: 'Move the AI runtime to microsoft/agent-framework-go 0.4'
status: todo
priority: medium
labels:
    - deps
    - ai
    - stability
created: "2026-12-14T18:07:21Z"
updated: "2026-12-14T18:07:21Z"
---
# Description

Dependabot's Go group (#71) wants microsoft/agent-framework-go 0.4.0. That release changes the middleware API the AI runtime is built on, so the 2026-12-14 dependency sweep (#82) bumped the other 16 modules and left this one at its current version.

# Acceptance Criteria
- [ ] go.mod requires agent-framework-go 0.4.x and the AI runtime compiles against its middleware API.
- [ ] The AI agent, tool-calling and memory tests pass unchanged on SQLite and PostgreSQL.
- [ ] Dependabot's go group no longer proposes this module.

# Notes

Found while merging the Go dependency group on 2026-12-14. Check the upstream changelog for the middleware rename before touching call sites.

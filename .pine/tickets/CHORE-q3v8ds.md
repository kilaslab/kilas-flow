---
id: CHORE-q3v8ds
title: 'Read a statement once, not for every run that sends it'
status: done
priority: medium
labels:
    - performance
    - engine
created: "2027-01-01T12:20:00Z"
updated: "2027-01-01T12:40:00Z"
---

# Description

Every run of a workflow with a database step reads the text of its statement two or three times, to see that it is one allowed statement and whether it only reads. The text is the same each time. Each run also begins on a small stack that grows step by step, and copies the whole description of a credential's type to look at two of its fields.

# Acceptance Criteria
- [x] The answer for a statement's text is remembered, by dialect and by what is known of the server
- [x] A refusal is worked out anew, with the same message
- [x] What is remembered is bounded, and long texts are left out
- [x] A run has the stack it takes from the start
- [x] Results, records and refusals stay the same

# Related Files
internal/sqlguard/remembered.go, internal/engine/inline.go, internal/credentials/registry.go

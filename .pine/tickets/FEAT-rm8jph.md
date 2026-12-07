---
id: FEAT-rm8jph
title: Security review of the Code node workers for untrusted MitraChat tenant code
status: todo
priority: high
labels:
    - security
    - code-node
    - mitrachat
parent: EPIC-g2xm4b
phase: p1
created: "2026-12-07T03:14:45Z"
updated: "2026-12-07T07:57:34Z"
---

# Description

The owner decided on 2026-12-07 that the Code (JavaScript) node is on for MitraChat tenants from the pilot. MitraChat tenants are not trusted, and the code runs in worker processes of the shared KilasFlow server (`internal/jsworker`). The optional seccomp profile for these workers is not written (FEAT-0ynje5).

Review the worker confinement for untrusted tenant code before the pilot opens to a second organisation. This ticket does not block the first organisation (the owner accepted that risk).

The MitraChat `run_code` agent tool stays on the MitraChat Python runner (`apps/runner`). The two executors are not merged.

# Acceptance Criteria

- [ ] A security review of `internal/jsworker` answers: can one tenant's code read another tenant's data, reach the network, read the server environment or use up the worker pool.
- [ ] Each finding has a ticket with a priority.
- [ ] The per-tenant and per-run limits (time, memory, output size) are set for the MitraChat deployment and recorded in the operate documentation.
- [ ] FEAT-0ynje5 has a decision: write the profile before general availability, or record why it is not necessary.

# Related Files
- internal/jsworker/
- docs/src/content/docs/concepts/safety-boundaries.md

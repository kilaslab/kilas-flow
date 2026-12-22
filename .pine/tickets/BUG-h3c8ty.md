---
id: BUG-h3c8ty
title: 'A cookie or token handed out by Respond to Webhook reached the caller as [redacted]'
status: done
priority: high
labels:
    - webhooks
    - security
created: "2026-12-22T17:00:00Z"
updated: "2026-12-22T17:10:00Z"
---

# Description

Found while building a login on top of KilasFlow. A Respond to Webhook node with a
`Set-Cookie` or `X-Token` response header sent the caller `[redacted]`: the answer
went through the redaction of the live event feed, or of the stored node run, on its
way to the waiting request. No workflow could log anybody in with a cookie.

The other direction leaked: a token inside a JSON body was shown in full on the run,
because the body is stored as one string and only key names are looked at.

# Acceptance Criteria
- [x] The caller gets every header and the body as the workflow wrote them, from the process that ran the workflow and from another one that reads the stored answer.
- [x] The executions API and the live feed withhold credential headers, and credential fields inside a JSON body written as text.
- [x] `X-Auth-Token` is recognised, as the comment beside the list always said.

# Decisions
- **An answer made of the last node's data stays redacted**: it is read back from the run, and may hold a credential nobody meant to send. The docs say to use a Respond node for tokens.

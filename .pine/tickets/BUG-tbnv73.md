---
id: BUG-tbnv73
title: Send Email sends the hidden draft when its body comes out empty
status: done
priority: medium
created: "2027-01-01T17:44:52Z"
updated: "2027-01-01T17:44:52Z"
---

# Description

Send Email with Email format set to Text sent the HTML body that the form no longer shows, such as an old draft, when the expression in Text found nothing. HTML did the same with the text.

The error for one of several items named neither the item nor that the mails before it had gone out.

# Expected

The item fails and names the field. A node that has a body in the other format alone still sends that one.

# Acceptance Criteria
- [x] Failing test first: `TestSendEmailFailsAnItemWithoutABodyInItsFormat`

# Related Files
- nodes/email.go
- nodes/http.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `7cf8704b` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `7cf8704b` — fix(nodes): Send Email does not send the hidden draft for an empty body

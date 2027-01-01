---
id: FEAT-k5d2mw
title: A new step opens ready to fill in
status: in_progress
priority: high
created: "2027-01-01T09:30:00Z"
updated: "2027-01-01T09:30:00Z"
---

# Description

Found while building first workflows as a new user:

- The trigger list was alphabetical, so Webhook and Schedule, which most
  workflows start with, sat below a dozen app triggers.
- IF, Filter, Switch, Set and Schedule opened with an empty list and an "Add"
  button. A Schedule left that way never starts.
- A condition with nothing on its left side passed without a word.
- AI models, memories and tools kept the notice "connect this to an agent"
  after they were connected.
- Execute asked for a form's or webhook's sample request before it said which
  required fields were still empty.
- Long descriptions pushed the fields out of sight.

Saved workflows and the API keep their meaning: the first row is the value a
step is added with in the editor (`Initial`), not a default.

# Acceptance Criteria
- [x] Manual Trigger, Webhook, Schedule, Chat and Form lead the trigger list
- [x] IF, Filter, Switch and Set open with one row
- [ ] Schedule opens with one rule
- [x] A condition with no left value says so under the row
- [ ] The connect notice goes once the step is connected
- [ ] Missing fields are named before a sample request is asked for
- [x] English and Indonesian

# Related Files

- nodes/core.go
- nodes/flow.go
- nodes/webhook.go
- web/src/lib/workflow-editor/catalog.ts
- web/src/lib/workflow-editor/panel-about.ts
- e2e/tests/new-step-rows.spec.ts

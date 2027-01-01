---
id: BUG-k4tq7w
title: One tenant's endless scripts hold up the Code steps of all
status: done
priority: high
labels:
    - engine
created: "2027-01-01T08:00:00Z"
updated: "2027-01-01T09:00:00Z"
---

# Description

Scripts waited in one line for all tenants. Twenty scripts without an end from one tenant kept a small script of another waiting for 39 s and more, until all of them had reached their time limit. And once a script had held much memory, those of every tenant waited for a minute for any one that ran.

# Acceptance Criteria
- [x] A free place goes to the tenant with the fewest scripts at work: `TestTenantsTakeTurns`
- [x] A tenant with none at work begins beside the others once theirs have run for a second: `TestATenantsEndlessScriptsDoNotHoldUpAnother`
- [x] What a large script held is expected of its own tenant's next ones, and of a tenant that nothing is known of: `TestALargeScriptIsNotExpectedOfATenantWithSmallOnes`
- [x] One tenant alone has the same places and the same speed (`make js-load`)

# Related Files
internal/jsworker/memory.go

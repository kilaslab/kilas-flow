---
id: BUG-9q32gx
title: 'Coding Agent: a session cannot go on after go test, and its folders stay on disk'
status: done
priority: medium
created: "2027-01-01T17:41:10Z"
updated: "2027-01-01T17:41:10Z"
---

# Description

1. Coding Agent on a server whose user is not root, permission with commands: after a tool that closes its files to its own user (Go's module cache, `chmod a-w`), the session cannot be continued, a conversation from a memory silently starts a new session, and the session's home and the run's scratch are never deleted, also not by the retention sweep.
2. `changedFiles` skips `.git`, while the guide says to look there for a changed git hook. A folder the agent closed had its files listed as deleted.

Cause: `tidyHome`, `session.remove`, `sweep` and the scratch directories used `os.RemoveAll`; `purge` alone used `removeTree`, which opens closed directories.

# Expected

1. What a tool closed is deleted like the rest, and the session goes on.
2. `.git/config` and hooks are listed when they change. Files in a closed folder are not called deleted, and `changedFilesTruncated` is set.

# Acceptance Criteria
- [x] Failing tests first, then passing, run as a user who is not root: `TestSessions`, `TestTheChangesNameWhatGitWouldRun`

# Related Files
- internal/codingagent/store.go
- internal/codingagent/local.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `c5d04215` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `c5d04215` — fix(codingagent): what a tool closed to its own user is deleted too

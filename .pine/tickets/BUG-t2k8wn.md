---
id: BUG-t2k8wn
title: 'A request answered with 503 can leave a failed run'
status: done
priority: medium
labels:
    - engine
    - stability
created: "2026-12-23T04:05:00Z"
updated: "2026-12-23T04:05:00Z"
---

# Description

When the database dies between writing a run's row and saying so, the sender is told that the delivery was not taken, and sends it again. The row that was written was later marked failed, a run nobody can explain. The failure run "database, one process" found it.

# Acceptance Criteria
- [x] The row is taken back once the database answers, and nothing is counted or announced. A row whose write is still on its way then is run once more, as a queued one would be
- [x] A row another worker has taken over by then stays
- [x] Tested on SQLite and PostgreSQL

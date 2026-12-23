---
id: BUG-r4z8hp
title: 'What follows a run in the receiving process: a lost answer, and readers that wait too long'
status: done
priority: medium
labels:
    - engine
created: "2026-12-23T06:45:00Z"
updated: "2026-12-23T06:45:00Z"
---

# Description

Found in a review of the runs that execute in the process that took the request.

- The outcome of a saved run is committed and the database's answer is lost. The write is sent again, finds the run no longer held, and the engine took it for another worker's: no static data, no error workflow, no announcement.
- A run that works on after Respond to Webhook made every reader of the history wait the full half second.
- A workflow that reads its workspace's runs did not have the process write down what it had answered.

# Acceptance Criteria
- [x] An outcome that is sent again says how the run ended, and writes, counts and announces nothing twice; one that another worker ended is still not taken for it
- [x] A reader waits 50 ms at most for runs that go on after their answer, and still finds the ones that ended
- [x] The KilasFlow node lists and reads runs as the API does
- [x] Tested on SQLite and PostgreSQL

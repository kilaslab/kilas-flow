---
id: BUG-w3n8qf
title: 'Two tests of the memory that files take fail by chance on a slow computer'
status: done
priority: medium
labels:
    - tests
    - reliability
created: "2027-01-01T20:50:00Z"
updated: "2027-01-01T21:20:00Z"
---

# Description

`TestReadWriteFileHoldsNoFile` counted memory that only waited to be collected, up to 9 MB on one slow core, where 6 are allowed. `TestStepsAskForTheFilesTheySend` built all node definitions inside what it measured, 9 MB for the speech step, and counted them as the step's. With the whole package on one core the first failed in 3 of 4 rounds.

# Acceptance Criteria
- [x] The first looks at what is held right after a collection, and still fails where the store reads the whole file
- [x] The second makes its steps ready before it measures
- [x] The limits stay as they were

# Related Files
nodes/whole_files_test.go

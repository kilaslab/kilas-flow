---
id: BUG-w3n8qf
title: 'A test of the memory that files take fails by chance on a slow computer'
status: done
priority: medium
labels:
    - tests
    - reliability
created: "2027-01-01T20:50:00Z"
updated: "2027-01-01T21:20:00Z"
---

# Description

`TestStepsAskForTheFilesTheySend` built all node definitions inside what it measured, 9 MB for the speech step, and counted them as the step's. With the whole package on one slow core it failed in about one of six rounds.

# Acceptance Criteria
- [x] The steps are ready before anything is measured
- [x] The limits stay as they were

# Related Files
nodes/whole_files_test.go

---
id: PERF-f2jz9k
title: Outlook attaches files without asking for their memory
status: done
priority: low
labels:
    - nodes
created: "2027-01-01T10:00:00Z"
updated: "2027-01-01T11:00:00Z"
---

# Description

Outlook sends attached files as text inside its request, and was the one mail step that did not count what that takes, so several runs with large attachments at once could take more than the server has. Compression answered a ZIP archive with a password with an error about its format.

# Acceptance Criteria
- [x] Outlook asks for the memory of its attachments first, and waits for others: `TestStepsAskForTheFilesTheySend`
- [x] Compression says that the archive has a password

# Related Files
nodes/stored_files.go

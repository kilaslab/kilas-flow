---
id: BUG-e5cgbr
title: Another file is sent when the expression that names it finds nothing
status: done
priority: medium
created: "2027-01-01T17:57:02Z"
updated: "2027-01-01T17:57:03Z"
---

# Description

Nodes that send a file take the name of the item's field that holds it, `data` when none is given. An expression that found nothing counted as none given, so another file of the item went out: in an HTTP request, as a webhook's answer, or in a post on LinkedIn or Facebook, an upload to YouTube or Google Drive, or a commit on GitHub.

# Expected

The item fails, names the field, and sends nothing. A field left blank still means `data`.

# Acceptance Criteria
- [x] Failing tests first: `TestHTTPRequestSendsNoOtherFileThanTheOneNamed`, `TestRespondWithABinaryFileChoosesWhichFile`, `TestLinkedInPostsNoOtherImageThanTheOneNamed`, `TestGitHubCommitsABinaryField`, `TestFacebookGraphUploadsTheItemsFileAsMultipart`

# Related Files
- nodes/http_body_options.go
- nodes/http_multipart.go
- nodes/webhook.go
- nodes/linkedin.go
- nodes/facebook_graph.go
- nodes/github_exec.go
- nodes/youtube_exec.go
- nodes/google_drive.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `99ab1ff4` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `99ab1ff4` — fix(nodes): no other file is sent than the one that is named

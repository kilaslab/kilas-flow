---
id: BUG-g4d7kc
title: 'Google Drive, Calendar and Docs steps that leave out or misread what was set'
status: done
priority: medium
labels:
    - nodes
    - google
    - import
created: "2027-01-02T01:30:00Z"
updated: "2027-01-02T03:00:00Z"
---

# Description

The requests of the Google Calendar, Drive, Docs, Tasks and YouTube steps, checked setting by setting against Google's API description. An imported Drive download gave a PDF of a spreadsheet where n8n gives an Excel file, several Drive options were kept and never sent, a download put the file's id and name over the item's, and guests taken from another calendar event were sent as broken text.

# Acceptance Criteria
- [x] An imported Google Drive step downloads, searches and lists as in n8n
- [x] A download leaves the item's own fields; steps in saved workflows go on as before
- [x] Properties, descriptions, colours and restrictions that a Drive step sets are sent
- [x] Google Calendar takes guests as a list or from another event, an ID copied from a link, and answers the next occurrence
- [x] Google Docs takes a link from Google Drive

# Related Files
nodes/google_drive.go, nodes/google_calendar.go, nodes/google_docs.go, internal/interop/n8n/googledrive.go

---
id: BUG-rfw8ln
title: A slow database ends the wait for another server's token refresh
status: done
priority: medium
labels:
    - reliability
    - credentials
created: "2026-12-22T23:00:00Z"
updated: "2026-12-22T23:00:00Z"
---

# Description

A run that waits for another server's OAuth2 token refresh takes the lease over once it has run out, and gives up when it is still refused two polls after a lease's length of waiting. The deadline was compared with the time the refused claim was answered, not the time it was asked, so a claim asked while the lease still stood and answered late ended the run with 'another server has been refreshing its token for too long'. Found through one red CI run of TestARenewalLeaseWhoseHolderDiedExpires.

# Acceptance Criteria
- [x] A claim asked before the deadline never ends the wait
- [x] A test with a slow first answer fails on the old code

# Implementation Plan

# Notes

In production the lease is two minutes and a poll 200 ms, so it takes a database that needs over 400 ms at that moment.

# Related Files

# Attachments

## Progress

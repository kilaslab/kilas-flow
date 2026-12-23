---
id: BUG-fp7wtm
title: A form whose workflow pauses never shows its author's ending
status: done
priority: medium
labels:
    - forms
    - ux
created: "2026-12-23T16:30:00Z"
updated: "2026-12-23T16:30:00Z"
---

# Description

A hosted form with a Wait of a few seconds between a page and the next one, or before the Form Ending, answered its visitor "Form submitted" the moment the run paused. The next page or the ending was reached by the run, and by nobody else. The page for a run that works on for long asked again through a meta refresh, which browsers ignore on a page whose sandbox allows no script, so that page stood still too.

# Acceptance Criteria
- [x] A pause of up to two minutes with a page of the form behind it keeps the visitor, and then shows that page, the ending or its redirect
- [x] A longer pause, or one that no page comes after, is answered at once as before
- [x] It works after the trigger's own page, on any server of an installation, without script
- [x] The address made for that says nothing about the run, opens nothing else and ends after ten minutes
- [x] A run that fails or is stopped in the pause is told
- [x] A reload of the ending shows the ending, unless the run was stopped before it was first opened
- [x] After a pause nobody is taken to the form of a Wait node, which is somebody else's to answer
- [x] A run that works for long is asked about less and less, and not after ten minutes
- [x] A run that is no longer stored counts as over, and the author's thanks are never cut or replaced
- [x] A form without a pause answers as fast as before

# Implementation Plan

# Notes

The pause's own resume token is not given to the visitor: whoever holds it can end the pause at /resume and hand the run items.

# Related Files
internal/webhook/form_follow.go, internal/webhook/form_waiting.go

# Attachments

## Progress

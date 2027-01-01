---
id: BUG-p2n88x
title: RSS loses entries after an unescaped ampersand and the summaries of Atom feeds
status: done
priority: medium
created: "2027-01-01T17:48:13Z"
updated: "2027-01-01T17:48:14Z"
---

# Description

RSS Read and the RSS Feed Trigger lost entries or their text while the run succeeded:

- A `&` that nobody escaped, or `&nbsp;`, ended the feed: only the entries before it were read. So did a feed that was cut off on the way.
- An Atom entry with only a summary had an empty `content` and the first 120 characters as `contentSnippet`. One whose content is markup (`type="xhtml"`) was empty.
- An entry with neither a guid nor a link, which RSS allows, never started a run.

# Expected

The whole feed is read, or the step fails and says where it stops. The summary is the content when there is no other. An entry without a guid and a link is known by its title and date; those already in the feed start no run.

# Acceptance Criteria
- [x] Failing tests first: `TestRSSReadReadsTheWholeFeedOrFails`, `TestRSSReadFindsTheTextOfAnAtomEntry`, `TestTheRssPollerKnowsAnEntryByItsTitleAndDate`

# Related Files
- nodes/rss.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `5c028521` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `5c028521` — fix(nodes): RSS reads the whole feed, Atom summaries and entries without a guid

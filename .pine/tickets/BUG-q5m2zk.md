---
id: BUG-q5m2zk
title: Sort, Merge, Split Out, HTML and Edit Fields give another result than in n8n
status: done
priority: medium
labels:
    - nodes
    - n8n
created: "2027-01-01T09:10:00Z"
updated: "2027-01-01T09:10:00Z"
---

# Description

Measured on a real n8n: Sort ignores case, Merge merges objects that both items have, Split Out splits an object into its values, HTML 1.2 takes the first of several matches, Edit Fields keeps or leaves out `o.x`. The import named some of these and not others. Names of fields written as expressions, or with a comma or a colon in them, were lost without a word.

# Decision

New steps give n8n's results, saved ones go on as they were (BUG-n6v4qe). The setting is put only on steps it is about: a Sort by fields, a Merge that combines, an Edit Fields with a dot in its list, an HTML that extracts.

What belongs to one version of n8n's node crosses in the import: HTML up to 1.1 joins the text of all matches and becomes 1.1, Compare Datasets up to 2.0 without a choice takes input B, and If and Filter 1 take an empty list for empty text (`options.emptyLists`).

Left as they are:
- The order in which Merge puts out items it keeps without a match. n8n's differs, but how was not written down.
- The error output of a step that failed as a whole holds the error alone. Five kinds of steps fail that way, and each would need the setting.

# Acceptance Criteria
- [x] `TestStepsGiveTheirNewResultsAndKeepTheOldOnes`, `TestTheStepsThatKeepTheirResultsAreRegistered`
- [x] `TestAStepCrossesAsItsVersionReadIt`, `TestAnExportKeepsNamesAndVersions`, `TestAnEmptyListIsAnEmptyTextWhereTheFilterSaysSo`
- [x] `TestRenameKeysWorksOutTheNewName`, `TestNamesThatNoFieldHasAreRefused`, `TestASplitWithoutTheFieldsItNamesSaysSo`

# Related Files
internal/workflow/old_results.go
nodes/transform.go
nodes/executors.go
nodes/html.go
nodes/data_utility.go
internal/interop/n8n/html.go

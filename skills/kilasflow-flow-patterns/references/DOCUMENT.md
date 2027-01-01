# What a workflow document holds besides its graph

`nodes` and `connections` are the graph. These fields are easy to miss, because
the editor sets them in a menu or a dialog.

## The whole workflow

| Field | What it does |
| --- | --- |
| `settings.timezone` | zone of schedules and dates, such as `Asia/Jakarta` |
| `settings.errorWorkflow` | id of the workflow that starts when this one fails |
| `settings.executionTimeout` | longest run in seconds; a negative number is no limit |
| `settings.saveDataSuccessExecution` | `all` or `none`: keep runs that succeeded |
| `settings.saveDataErrorExecution` | `all` or `none`: keep runs that failed, were cancelled or crashed |
| `settings.saveManualExecutions` | `false` drops manual runs |
| `settings.saveExecutionProgress` | `false` saves the steps when the run ends, which is faster and shows less while it runs |
| `tags` | up to 20 labels; `kilasflow workflow list --tag` finds them |
| `pinData` | output that a manual run takes in place of running a node |

A run that is not kept can't be read, so leave the saving settings alone until
the workflow works.

## One node

| Field | What it does |
| --- | --- |
| `disabled` | `true` switches the node off: its first input passes through, and a trigger starts nothing |
| `settings.retryOnFail` | try again after a failure, with `maxTries` and `waitBetweenTries` |
| `settings.timeoutSeconds` | deadline of one call of the node |
| `settings.onError` | `stopWorkflow`, `continueRegularOutput` or `continueErrorOutput` |
| `settings.executeOnce` | run for the first item only |
| `settings.alwaysOutputData` | hand on one empty item when the node found nothing |
| `settings.notes` | a note for people; `settings.notesInFlow` shows it on the canvas |

## Pinned output

```json
{ "pinData": { "Get orders": [{ "json": { "id": 7, "total": 120000 } }] } }
```

- The key is the node's **name**. Rename the node and the key goes with it.
- A manual run, `kilasflow run` and `workflow run-draft` included, takes the items and
  does not run the node. Its row in `exec get` says `pinned`. A run from a trigger
  ignores pins.
- Use one to test the steps after a call that costs money or sends something. Look for
  pins before you trust a test: a green run may have called nothing.
- To work on a real run's data, copy the `output` of the step from `kilasflow exec get`
  into `pinData`. Keep it below 256 KB, the most the editor takes.
- Take it out when you are done.

## Notes on the canvas

`kilasflow.stickyNote` is a node without ports. It holds Markdown in `content` and takes
no connection. Use one to say what a part of a large workflow is for. Place nodes 240
apart from left to right, so a person can read what you built.

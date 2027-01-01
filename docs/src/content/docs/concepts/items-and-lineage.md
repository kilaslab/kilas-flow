---
title: Items between steps
description: What a step receives, what it passes on, and how an expression finds the item another one came from.
sidebar:
  order: 3
---

Steps pass each other lists of **items**. An item is one JSON object, such as an order
or a table row, plus any [files](/guides/files/) that belong to it:

```json
{
  "json": { "sku": "KB-01", "price": 45 },
  "binary": { "photo": { "id": "bin_…", "fileName": "kb-01.jpg", "mediaType": "image/jpeg", "size": 48213 } }
}
```

An expression reads the fields as `$json.sku`. The files are in the server's file store,
and the item only names them.

A node runs once and gets the whole list. Most nodes then do their work for each item:
an HTTP Request with three items sends three requests, or more when it
[gets more pages](/guides/lists-in-pages/). **Wait** waits once for all of them.

## Find the item this one came from

A webhook receives an order, an HTTP Request looks up the customer, and the next node
needs the order number again. After the HTTP Request, `$json` is the customer.
`$('Webhook').item` is the order this customer belongs to:

```
{{ $('Webhook').item.json.body.orderId }}
```

This works for several items at once, because KilasFlow records which item each one was
made from. It follows that record back through IF, Switch, Set, Filter, Sort, Merge and
loops. Behind an Aggregate or a Summarize it finds the item that all the gathered ones
came from, if there is one.

When there is no single answer, the expression fails and says why. It never takes the
first item instead.

| What happened | What to write |
| --- | --- |
| A **Merge** combined two items of that node into this one | `$('Name').all()`, `.first()` or `.last()` |
| A node got several items and gave another number without saying how, such as a Code node that returns new objects | Set [`pairedItem`](#in-a-code-node) there, or keep the value you need in the item |
| The item came from an earlier run of a node in a loop. Only the latest run can be read. | Keep the value in the item |
| The item never passed that node, for example it came down the other branch of an IF | `$('Name').first()` or `.all()` |

A workflow that you call from another one returns items without this record.

To see the link in the editor, open a node and hover over a row. The item it came from
is marked on the other side. **Show item lineage** in the JSON view prints it.

## In a Code node

An item that you got and return keeps its link, in any order. New objects are linked too
in two cases: when only one item came in, and when you return as many as came in, by
position. Otherwise the link is lost, unless you say which input item each one belongs
to:

```js
return $input.all()
  .map((item, index) => ({ json: { total: item.json.price * item.json.quantity }, pairedItem: index }))
  .filter((item) => item.json.total > 100);
```

## In a node you write

This is an item in Go:

```go
type Item struct {
	JSON   map[string]any       `json:"json"`
	Binary map[string]BinaryRef `json:"binary,omitempty"`
	Paired *PairedItem          `json:"pairedItem,omitempty"`
}

type NodeInput  map[string][]Item   // by the name of the input port
type NodeOutput [][]Item            // one list per output port, in the order they are declared
```

- The node is called once with all its items, so loop over them yourself. They are
  copies, and you may change them.
- `NodeOutput` goes by position: the *false* branch of an IF is index 1.
- KilasFlow links the items by position when the node has one input port and puts out as
  many items as it got. If your node filters, sorts, combines or splits items, set
  `Paired` yourself.
- If you cannot say where an item came from, set `Lost` on its `PairedItem`. A lookup
  then fails with a reason.
- Store a file's bytes through the binary store and put only the reference in `Binary`.
  One file is at most `binary.max_bytes`, 16 MiB by default. A server without
  `binary.root` has no store.

## Loops and retries

A node in a loop runs once for each round, and each item records the run it came from.
The run is `$runIndex`, counted from 0. A retry after a failure is another attempt of
the same run. An item at the start of a round can read a later step of the loop with
`$('Name').item`, which gives that step's item of the round before. That works where one
item came back into the loop, as with a batch size of 1. In the run's trace, `attempt` counts these over all items of the run, so a node
that continues after a failure can have more of them than its `maxTries`.

If a node [continues after a
failure](/concepts/execution-model/#failure-retries-and-tolerance), it puts out one
error item for each input item, so `.item` still works after it. A Code node that runs
once for all items gives a single error item, and its link is lost if several came in.

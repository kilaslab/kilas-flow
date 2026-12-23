---
title: Items between steps
description: What a step receives, what it passes on, and how KilasFlow knows which output came from which input.
sidebar:
  order: 3
---

Data moves between steps as **items**. One item is one JSON object, such as an
order, an email or a table row, plus any files that belong to it. A step
receives a list of items and passes a list on. A step runs once for the whole
list, so three orders are three items in one call.

You need the rest of this when an expression has to find the item it came from
in an earlier step, or when you write a node. This is an item in the code:

```go
type Item struct {
	JSON   map[string]any       `json:"json"`
	Binary map[string]BinaryRef `json:"binary,omitempty"`
	Paired *PairedItem          `json:"pairedItem,omitempty"`
}

type NodeInput  map[string][]Item   // keyed by destination port
type NodeOutput [][]Item            // one stream per declared output port, in order
```

- **The fields sit under `json`.** That is why an expression reads `$json.email`
  and why `$('Node Name').first().json` has that shape. The shape is n8n's, so
  the expressions of an imported workflow work without rewriting.
- **Input is keyed by port name, output by position.** A node has to know which
  port an item came in on. What it puts out is a list for each output port, in
  the order the ports are declared: `IF`'s false branch is output index 1.

## A node is called once, over all of its items

The runner hands an executor everything on each input port in one call. A node
that wants per-item behaviour loops inside itself. This is why `Wait` waits once
for all its items: "wait an hour" said over a hundred items means an hour, not a
hundred hours.

Each node is handed a deep copy of its items, so an executor may change its
input in place and nothing else sees it. `cloneItem` makes every such copy,
which is why provenance is copied there rather than at each call site: missing
it in one place is the kind of failure that stays invisible until one specific
graph shape hits it.

## Binary payloads are references, never bytes

An item's `binary` map holds `BinaryRef` values, not content:

```go
type BinaryRef struct {
	ID        string `json:"id"`
	FileName  string `json:"fileName,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	Size      int64  `json:"size,omitempty"`
}
```

The bytes live on a filesystem root managed by `internal/binary`, keyed by
tenant, execution and that ID. Only this metadata enters a workflow document, an
execution record, an API response body or a log line. That is why the fields are
the ones a person needs to recognise an attachment, and none that could carry
its content. A trace of a run that moved a 4 MB PDF is a few hundred bytes.

Two operational consequences follow.

The store is **scoped to the execution before an executor ever sees it**, so a
node cannot read another tenant's payload even by holding a reference it should
not have. And an unset `binary.root` leaves the store nil rather than boxing a
nil into the interface, so a node can *ask* whether storing a payload is even
possible and degrade cleanly. A node that had to attempt a write to find out is
a node that fails where it could have reported.

Writes are bounded by `binary.max_bytes`, which defaults to 16 MiB, and an
oversized payload is refused rather than truncated. Tenant, execution and
reference identifiers are each validated against the same conservative path
pattern before they become a directory name. All three are checked the same way,
wherever they came from.

## Lineage: which input item did this output item come from?

This is the `pairedItem` contract, and it is what makes `$('Node Name').item`
answerable.

```go
type PairedItem struct {
	SourceNodeID string `json:"sourceNodeId"`
	SourcePort   string `json:"sourcePort,omitempty"`
	RunIndex     int    `json:"runIndex"`
	ItemIndex    int    `json:"itemIndex"`
	Lost         bool   `json:"lost,omitempty"`
	Parent       *PairedItem `json:"parent,omitempty"`
	From         []ItemRef   `json:"from,omitempty"`
}

type ItemRef struct {
	NodeID string `json:"nodeId"`
	Port   string `json:"port"`
	Output int    `json:"output"`
	Run    int    `json:"run"`
	Index  int    `json:"index"`
}
```

n8n expresses the same idea as `{item, input?}` pointing at an incoming item
index. KilasFlow needs more for two structural reasons: its ports are named
rather than positional, so the origin has to name a port; and a node can run
several times in one execution, so the origin has to name a run. The origin is
therefore a node, a port, a run and an item.

### One origin, plus an explicit "lost"

n8n models the origin as a *list* of candidates. KilasFlow records a single
origin and, when the correspondence genuinely cannot be established, sets `Lost`
instead. One origin plus an explicit marker is easier to reason about and is
enough for every expression in the import corpus; a list would force every
consumer to handle an ambiguity that only aggregating nodes can produce.

`Lost` is set after a merge of unrelated streams, or after a node that changed
the item count without saying how. This is the whole point of the design: a
lookup against lost lineage **fails with a reason** rather than quietly returning
the first item. Returning the first item is correct only when every node
processed exactly one item, and confidently wrong otherwise. That is the worst
way for an imported workflow to fail, because the output looks plausible.

### Who fills it in

An executor sets its own provenance when it knows it. The runner fills in what
the executor did not, by position, but only under a narrow rule:

> Inference by position applies only when a node has exactly one incoming item
> port and produced exactly as many items as it consumed.

That is the shape of every one-to-one node: Set, HTTP Request, a database query,
a model call. A node that reorders, filters, aggregates or fans out **must** set
its own provenance, because guessing there would produce a confident answer that
happens to be wrong.

### A fan-out's items are origins of their own

Several items of one node's output can share one origin: Split Out splits one
item's list, or a Code node returns several items for one input. The runner then
makes each of them an origin of its own: that node, run, port and position, with
the origin they shared kept as `Parent`. Everything further down copies that
stamp, so a Sort, a Filter or a Code node that reorders after the fan-out cannot
move an item away from the one it came from.

`$('X').item` compares the current item's origin with X's items first, then
each `Parent` in turn: X after the fan-out shares the item's own origin, X
before it shares the parent. A fan-out after another nests one level deeper,
up to sixteen levels; past that the levels in the middle are dropped, and the
item's own origin, the nearest fan-outs and the root are kept.

A node that tolerates its own failure emits one error item per input item for
exactly this reason: downstream item counts and lineage survive a tolerated
failure, so an expression reaching back past it still resolves. The exception
is a node that failed as one call over its whole batch (the Code node in
**Run Once for All Items** mode): its one error item descends from its one
input item when there was one, and its lineage is lost when there were
several, as for any node that changes the item count.

### Hops: the exact item each one was handed

The origin says where an item's lineage started; `From` says which item it was
made from, one step back. When the runner delivers items along a connection it
stamps each delivered copy with the address it was read from: the node that
produced it, the port and output, that node's run, and the item's position in
it. A node that hands its input on (IF, Switch, Filter, Sort, Limit, Merge in
append or choose-branch mode, the Loop / Split in Batches node) copies the
item's provenance, so each output item's `From` is the address of the input
item it was. A one-to-one node such as Set gets the same from the runner's
inference, and each item of a fan-out keeps the hop of the item it was split
from. A Merge that combines items records every item it combined.

`$('X').item` follows those addresses back through the runs this execution
kept, hop by hop, until it reaches node X. Because every hop names a port and a
run, two ports or two runs sharing one origin can no longer be mistaken for each
other. The answer is:

| What the walk finds | What `.item` says |
| --- | --- |
| exactly one item of X, in the run of X that is kept | that item |
| one item of X, but from an earlier run (a batch held behind a loop) | a refusal: only X's latest run is kept |
| several items of X (a Merge that combined two of them) | a refusal naming how many; choose with `.all()`, `.first()` or `.last()` |
| one item of X, but another combined parent's path stops before X with its lineage lost | a refusal: the item may descend from more than one item of X |
| no item of X, and the path stops before X where lineage was lost | a refusal: lineage was lost after X |
| no item of X, every path followed to its end, though X feeds the node the item came from (IF's other arm, Merge's other input) | a refusal: the item did not pass through X |

A Merge item with two parents therefore pairs with the parent on the path from
X; when both paths reach X it refuses rather than picking one. A path that
never passed X is not counted against it, but an item none of whose paths
passed X, though X lies upstream of where it came from, is refused: it came
round X. Any item of X the origin comparison found for it (the one sharing a
trigger item, or the one at the same position) would be one it does not descend
from. When the walk reaches neither X nor a loss and X is not upstream at all (a
node on another branch), or a path ended at an item whose hops were not
recorded, the older origin comparison below answers, as it did before hops
existed. Each walk reads one address per hop, so pairing a batch of items costs
no search of X's output per item, and a walk is bounded so a pathological graph
refuses rather than running on.

Hops point into this execution's own runs. Pinned data and a partial run's
reused output carry no hops, since their addresses would name another
execution, and sub-workflow results keep no lineage at all.

**Executions suspended before hops existed.** `From` is omitted when empty, so
a checkpoint or pending invocation written by an older version decodes with no
hops at all, which reads as "not recorded" rather than as a hop to item zero.
Such items pair exactly as they did before the upgrade: through the origin
comparison and the pointers below, which refuse rather than guess. Items the
resumed execution produces after the upgrade record hops and pair exactly.

### The origin comparison, and when it answers

When an item has no hops, or the walk could not settle it as above,
`$('X').item` compares the item's origin with X's items, then each `Parent` in
turn, as described above. An origin only one item of X shares pairs with that
item. When several share it, or none does and every item of X records one, the
item's own position pairs with X's item at the same position, which is n8n's
answer for a same-order chain. It is refused when X has no item there. An origin
marked `Lost`, or a node that recorded no provenance, is a refusal that names
the reason. There is no fallback to the first item, because the first item is
the right answer only when every node processed exactly one, and confidently
wrong otherwise.

## Item counts and node runs

`RunIndex` on a `PairedItem` refers to the same counter as `RunIndex` on a
[node run record](/concepts/execution-model/): the Nth time that node ran in this
execution, counting from zero. A node inside a loop produces one run per
iteration, and an item's lineage names which iteration produced it.

That is distinct from `Attempt`, which counts retries of the *same* run.
Conflating them would make a retry inside a loop unrepresentable.

## Source

`internal/workflow/document.go` (`Item`, `BinaryRef`, `PairedItem`,
`NodeInput`, `NodeOutput`), `internal/engine/runner.go` (`cloneItem`,
`stampProvenance`, `anchorFanOuts`, `toleratedOutput`, `nodeItemFor`), `internal/binary/` (the
payload store and its bounds).

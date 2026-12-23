---
title: Transactions
description: Save what several database steps do as a whole, or save nothing.
---

An order takes a piece out of stock, writes the order, and adds a line to the
ledger. If the third step fails, the first two should not have happened. The
**Database Transaction** node runs its steps that way: PostgreSQL, MySQL or
SQLite saves all of their changes, or none.

You don't need it for one statement. A single `INSERT`, `UPDATE` or `DELETE` is
already saved whole or not at all.

## Build one

1. Add **Database Transaction** and pick the database and its credential.
2. Connect the first step to its **Steps** output, and the last step back to the
   node.
3. Connect what comes afterwards, such as the answer to the caller, to **Saved**.

```text
API Endpoint ─▶ Database Transaction ──Saved──▶ Respond to Webhook
                  │              ▲
                Steps            │
                  ▼              │
             Take from stock ─▶ Write the order
```

The PostgreSQL, MySQL and SQLite nodes among the steps take part by themselves
when they use **the same credential** as the transaction. Anything may stand
between them: an If, a Set, a Code node, a loop, or a sub-workflow, whose
database nodes take part too.

What the last step returns leaves on **Saved**, after the database has
confirmed that everything is stored.

## When a step fails

The transaction is rolled back and the node fails, with the name of the step and
what it said. Its **On Error** setting decides what happens next: the workflow
stops, or the items the transaction was given leave on **Error**, so you can
answer with a 409 instead of a failed run.

The transaction is also rolled back when

- the steps take longer than the **time limit** (30 seconds, 300 at most);
- the steps end without coming back to the node. A `SELECT` that finds nothing
  hands nothing on, so the next step does not run. Turn on **Always Output Data**
  on that step if no rows is fine;
- the run is cancelled, or the server stops while the steps run. The run starts
  again from the beginning after a restart, and finds nothing of the first try in
  the database.

A server that stops right after the transaction was saved, before the run ended,
also starts the run again, and then the changes are already there. A unique key,
such as the order number, makes the second try fail in place of saving the order
twice.

To take everything back on purpose, connect a **Stop and Error** node: "sold
out" is a reason like any other.

A step whose own On Error lets the run go on takes back only what it did itself,
and the other steps are still saved. The exception is a statement that runs out
of time on PostgreSQL or MySQL: it ends the connection, and nothing is saved.

## Two callers at the same time

A transaction alone does not stop two callers from reading the same stock level
and both selling the last piece. Lock the row when you read it:

```sql
SELECT stock FROM products WHERE id = $1 FOR UPDATE
```

The second caller waits there until the first has finished, and then reads the
new level. This works on PostgreSQL and MySQL. On SQLite one transaction writes
at a time, so the second caller waits at the start of its transaction, for five
seconds at most, and needs no lock.

Often a condition in the `UPDATE` is enough, and faster: `UPDATE products SET
stock = stock - 1 WHERE id = $1 AND stock > 0 RETURNING stock` returns no row
when nothing is left.

With the **isolation level** *Repeatable read* or *Serializable*, the database
may refuse a transaction that got in the way of another. Two transactions that
wait for each other are refused too. The database's code is in the error item,
such as `40001` or `40P01` on PostgreSQL. To try again, connect **Error** to an
If that looks at the code, and the If back to the transaction. A transaction runs
at most 100 times in one execution, not counting the batches of a Loop Over Items,
so one that fails for good ends the run.

## What it does not cover

- **Requests and messages.** An email that a step sent stays sent, and a payment
  stays charged. An event that **Send Event** sent is on the page already. Do these
  after **Saved**.
- **Data tables.** They live in KilasFlow's own database. See [writing to one
  table at once](/concepts/datastore-concurrency/).
- **Another credential.** Its nodes save on their own, even when it names the
  same server.
- **A sub-workflow started in the background.** It is a run of its own.

A transaction cannot wait for a person or a timer, so the editor refuses a Wait
among its steps. It also refuses a node that answers the caller, because the
answer would go out before anything is saved, and a second transaction inside the
first. MySQL saves everything so far as soon as a table is created or changed, so
`CREATE`, `ALTER`, `DROP` and `TRUNCATE` are refused inside a transaction there.
Its tables have to use InnoDB, the default. A MyISAM table keeps every change.

## Keep it short

While the steps run, others wait for the rows they changed, and the transaction
holds one connection to the database. Fetch what you need before it, and keep
slow requests and AI steps outside. MySQL finishes the statement it is working on
even when the time limit is over, and keeps its locks until then.

Every step works on all of the items before the next one starts, so ten orders
that arrive together are saved together. To save each on its own, put the
transaction in a **Loop Over Items** with a batch size of 1.

## Try it in the editor

*Execute step* on one of the steps runs the steps before it as well, shows what
each returned, and saves nothing. On a node after **Saved** it runs the whole
transaction and saves it.

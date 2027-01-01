---
title: Transactions
description: Save what several database steps do together, or save nothing.
---

The [Database Transaction](/reference/nodes/database-transaction/) node saves the changes of several PostgreSQL, MySQL or SQLite steps
together. If one step fails, the database takes all of them back. A single statement doesn't need
it.

:::caution[One node, many items]
A PostgreSQL or MySQL node runs its statement once for each item. If item 3 fails, items 1 and 2 stay
saved, and *Retry on fail* writes them again on each try. To save all items or none, set the node's
option *Query batching* to **Transaction**.
:::

## Take an order

This endpoint takes one piece out of stock and writes the order. Create the tables in PostgreSQL:

```sql
CREATE TABLE products (id int PRIMARY KEY, stock int NOT NULL);
CREATE TABLE orders (id bigserial PRIMARY KEY, product_id int NOT NULL, email text NOT NULL);
INSERT INTO products VALUES (1, 5);
```

```text
API Endpoint → Database Transaction
  Steps → Take from stock → IF → true → Write the order → back to Database Transaction
                               → false → Stop and Error
  Saved → Respond with 201
  Error → Respond with 409
```

1. **API Endpoint**: `POST /v1/orders`.
2. **Database Transaction**: choose PostgreSQL and its credential. In its settings, set *On error*
   to **Continue (using error output)**.
3. Connect **Steps** to a PostgreSQL node with **the same credential**, *Execute query*, and the
   *Query parameters* `{{ [$json.body.productId] }}`:

   ```sql
   UPDATE products SET stock = stock - 1
   WHERE id = $1 AND stock > 0 RETURNING id
   ```

4. **IF** `{{ $json.id }}` exists, go on. Otherwise lead to a **Stop and Error** node with the
   message `sold out`.
5. A second PostgreSQL node writes the order, with the parameters
   `{{ [$json.id, $('API Endpoint').item.json.body.email] }}`:

   ```sql
   INSERT INTO orders (product_id, email) VALUES ($1, $2) RETURNING id
   ```

6. Connect this last step back to **Database Transaction**.
7. Connect **Saved** to a Respond to Webhook node with status `201` and the body
   `{{ { order: $json.id } }}`. Connect **Error** to another one with status `409`.

![The finished workflow: the steps leave Database Transaction at Steps and come back to it, and Saved and Error lead to the two answers](../../../assets/guides/transaction-canvas-light.webp)

**Saved** puts out what the last step returned, after the database has saved everything. **Error**
puts out the items the transaction was given. `{{ $json.error.message }}` names the step and says why
it failed, and `{{ $json.error.code }}` has the database's code.

:::caution[A statement that matches no row]
It doesn't fail. An *Execute query*, *Insert*, *Update* or *Delete* on PostgreSQL or MySQL, and an *Execute* on
SQLite, put out `{"rowsAffected": 0}`, the next step runs and the transaction is saved. When a write has
to hit a row, such as stock that may be gone, check it with an IF, as in step 4. Without a `RETURNING`,
check that `{{ $json.rowsAffected }}` is not 0.

A *Select*, and a *Query* on SQLite, put out nothing, so the steps don't come back and everything is
taken back. Turn on *Always output data* there if no rows is fine.
:::

## What takes part

Database nodes with the same credential take part, also in a loop or a sub-workflow. Other nodes may
stand between them. These are not taken back:

- **Requests, messages and [events](/guides/live-updates/).** Send them and take payments after
  **Saved**.
- **[Data tables](/guides/data-tables/)**, and database nodes with another credential, even for the
  same server.
- **A sub-workflow started in the background.**
- **MySQL tables that don't use InnoDB.**

The editor refuses three kinds of step: one that can pause the run, one that answers the caller, and a
second transaction. On MySQL, a step with `CREATE`, `ALTER`, `DROP` or `TRUNCATE` fails, because MySQL
would save everything at once.

## When nothing is saved

- **A step fails**, unless its own *On error* lets the run go on. Then only that step is taken back. If
  its statement ran out of time on PostgreSQL or MySQL, everything is.
- **The steps take longer than *Time limit***, 30 seconds by default and 300 at most.
- **The steps don't come back** to the node.
- **The run is cancelled, or the server dies.** After a restart the run starts again from its first step.

If the server dies right after saving, the run starts again too, and the changes are already there.
Give the order a unique number from the caller, so that the second try fails and is not saved twice.

## Two callers at once

To read a row, decide and then change it, lock it when you read it. On PostgreSQL and MySQL the second
caller waits until the first is done, and reads the new value:

```sql
SELECT stock FROM products WHERE id = $1 FOR UPDATE
```

MySQL writes `?` for `$1`. SQLite needs no lock, because one transaction runs at a time. The next one
waits up to five seconds.

*Isolation level* sets a stricter level than the database's own on PostgreSQL and MySQL. The database can
then refuse a transaction that got in the way of another, with a code such as `40001`. To try again,
lead **Error** through an IF back to the transaction. It runs at most 100 times in one run, or in each
batch of a Loop Over Items.

## Keep it short

Others wait for the rows you changed, and the transaction holds a connection. Keep slow requests and AI
steps outside. All items are saved together. To save each by itself, put the transaction in a **Loop Over
Items** with a batch size of 1.

**Execute step** on one of the steps runs those before it and saves nothing. On a node after **Saved** it
saves the transaction.

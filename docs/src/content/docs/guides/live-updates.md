---
title: Live updates
description: Send events from your workflows to an open web page, such as an order's new status.
---

A web page keeps a connection to an [API endpoint](/concepts/api-endpoints/) open, and any workflow can
send events to it. **Respond to Webhook** opens the connection on a channel, and [Send
Event](/reference/nodes/send-event/) sends to that channel. The page reads the events with `EventSource`,
which every browser has.

## Show when an order ships

You need a table `orders` with the columns `id`, `user_id`, `status` and `updated_at`, and users who [log
in with a cookie](/guides/sign-up-and-log-in/#keep-the-token-in-a-cookie). `EventSource` sends cookies,
but it cannot send an `Authorization` header.

### Open the stream

**API Endpoint** `GET /v1/orders/events` → **JWT** → **Respond to Webhook**

1. Set *Authentication* of the endpoint to **None**. JWT verifies the session cookie, and its error
   output answers `401`.
2. Respond to Webhook: *Respond with* **Event stream**, and *Channel* `orders-{{ $json.claims.sub }}`.

The run ends, and the connection stays open.

:::caution
Whoever gets this answer hears everything on the channel. Name the channel after something you checked,
such as the user in the token. With `orders-{{ $json.query.user }}`, anyone could listen to anyone.
:::

### Send an event

**API Endpoint** `POST /v1/orders/:id/ship` → **PostgreSQL** → **IF** → **Send Event** → **Respond to
Webhook**

1. Set *Authentication* to **API key**, so that only your warehouse can call it.
2. PostgreSQL: *Execute query*, with the *Query parameters* `{{ [$json.params.id] }}`:

   ```sql
   UPDATE orders SET status = 'shipped', updated_at = now()
   WHERE id = $1 RETURNING id, user_id, status, updated_at
   ```

3. IF there is an `{{ $json.id }}`, go on. Otherwise no order has this number, so answer `404`.
4. Send Event: *Channel* `orders-{{ $json.user_id }}`, *Event name* `order`, *Data* **JSON**, and in
   *JSON* only what the page may see:

   ```
   {{ { id: $json.id, status: $json.status, updated_at: $json.updated_at } }}
   ```

Send Event sends one event for each item and passes the items on. An event without a name of its own is
called `message`.

### Read it in the page

```js
function listen() {
  const source = new EventSource('/endpoints/<handle>/v1/orders/events');
  source.onopen = loadOrders; // your own function: gets all orders and shows them
  source.addEventListener('order', (event) => showOrder(JSON.parse(event.data)));
  source.onerror = () => {
    // The browser reconnects by itself, except after an answer such as 401 or 429.
    if (source.readyState === EventSource.CLOSED) setTimeout(listen, 30000);
  };
}
listen();
```

To try the endpoint without a page:

```sh
curl -N -H "Cookie: session=$TOKEN" "$KILASFLOW/endpoints/$HANDLE/v1/orders/events"
```

## Don't miss a change

KilasFlow does not store events. A page that is offline when you send one never gets it.

- **Load the current state in `onopen`.** It runs after every reconnect too. Everything sent from then on
  arrives.
- **Compare `updated_at`.** An event can arrive while `loadOrders` still waits, so ignore an order that is
  older than the one on the page.
- **Send the new state**, such as `shipped`, and not a change such as `+1`. A run that is retried can send
  its event again.

## Limits

| What | Limit | Past it |
| --- | --- | --- |
| Time a connection stays open | One hour | The browser reconnects, and the workflow checks the caller again. |
| Data of one event | 64 KB | The step fails. Send an id and let the page load the rest. |
| Events of one step to one channel | 1 MB together | The step fails and sends none. |
| Name of a channel or an event | 200 characters | The step fails. An event can't be called `open` or `error`. |
| Open connections in each server process | 2,000 for a workspace, 5,000 in all. [Raise them](#raise-the-number-of-connections). | `429` or `503`, with `Retry-After` |

- **A user who logs out** can hear the channel until the connection ends, so for up to an hour.
- **Each connection is a request and a run.** After a restart all pages reconnect within seconds. Those
  past [`ratelimit.webhook_per_minute`](/operate/configuration-reference/#ratelimitwebhook_per_minute),
  600 by default, get a `429`.
- **Browsers open six connections to a site over HTTP/1.1**, in all tabs together. Serve the site over
  HTTP/2.
- **A page that reads too slowly** is disconnected, and reconnects.
- **All workflows of a workspace share its channels.** So an API key bound to one workflow can't save or
  run a workflow with these nodes, and an embed session [needs more
  access](/guides/embed-sessions/#confinement).

### Raise the number of connections

[`webhook.max_streams`](/operate/configuration-reference/#webhookmax_streams) is the limit of one server
process, and [`webhook.max_streams_per_tenant`](/operate/configuration-reference/#webhookmax_streams_per_tenant)
that of one workspace in it. Each connection is also an open file, here and in the proxy, so raise the limit of
open files with it (`ulimits.nofile` in Compose). With several processes behind a load balancer, each has its own share.

`kilasflow_event_streams_open` and the [series beside it](/operate/metrics/) show how close you are.

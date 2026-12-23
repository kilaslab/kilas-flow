---
title: Live updates
description: Push an order's status, a notification or progress from a workflow to an open web page, with server-sent events.
---

A page can keep one connection to an [API endpoint](/concepts/api-endpoints/) open
and hear from your workflows as things happen, instead of asking every few
seconds. Two nodes do it:

- **Respond to Webhook**, set to *Respond with* **Event stream**, keeps the caller
  connected to a *Channel* you name.
- **Send Event**, in any workflow, sends an event to everyone who is connected to a
  channel.

The connection carries [server-sent
events](https://developer.mozilla.org/docs/Web/API/Server-sent_events), which every
browser reads with `EventSource`. It goes one way, from the server to the page.

## An example: the status of an order

A shop's page shows a customer's orders. When a parcel leaves, the page changes by
itself.

### 1. The endpoint that listens

**API Endpoint** `GET /v1/orders/events` → **JWT** → **Respond to Webhook**

1. `EventSource` sends the site's cookies and cannot send a header of your own, so
   the endpoint has *Authentication* **None** and the JWT node checks the session
   cookie, as in [Keep the token in a
   cookie](/guides/sign-up-and-log-in/#keep-the-token-in-a-cookie). Its error output
   answers `401`.
2. Respond to Webhook: *Respond with* **Event stream**, *Channel*
   `orders-{{ $json.claims.sub }}`.

The run ends here, and the connection stays open.

:::caution
Whoever gets this answer hears everything on the channel. Take the name from what
you have checked, such as the user in the token, and never from the request alone:
with `orders-{{ $json.query.user }}` anyone could listen to anyone.
:::

### 2. The workflow that sends

It can start in any way: from another endpoint, a payment provider's webhook, a
schedule. Here the warehouse calls it.

**API Endpoint** `POST /v1/orders/:id/ship` → **PostgreSQL** → **Send Event** →
**Respond to Webhook**

1. PostgreSQL changes the order and returns it:

   ```sql
   UPDATE orders SET status = 'shipped', updated_at = now()
   WHERE id = $1 RETURNING id, user_id, status, updated_at
   ```

2. Send Event: *Channel* `orders-{{ $json.user_id }}`, *Event name* `order`, and
   *Data* **JSON** with the fields the page may see:

   ```
   {{ { id: $json.id, status: $json.status, updated_at: $json.updated_at } }}
   ```

One event goes out for each item, and the items continue unchanged.

### 3. The page

```js
function listen() {
  const source = new EventSource('/endpoints/<handle>/v1/orders/events');
  source.onopen = loadOrders; // your GET /v1/orders: the orders as they are now
  source.addEventListener('order', (event) => showOrder(JSON.parse(event.data)));
  source.onerror = () => {
    // The browser connects again by itself, unless the answer was no stream.
    if (source.readyState === EventSource.CLOSED) setTimeout(listen, 5000);
  };
}
listen();
```

Let `showOrder` ignore an order whose `updated_at` is older than what the page
shows. An event can arrive while `loadOrders` is still on its way.

## Load the state whenever the stream opens

Nothing is stored. An event reaches who is connected at that moment, once, and a page
that was asleep, offline or just reconnecting does not get it later.

That is why `onopen` loads the orders, and not only the first time: `EventSource`
fires it after every reconnect. The server says that the stream is open only once it
is listening, so whatever is sent after that arrives. What changed before is in the
state you load. A page that does both is never behind.

*First event*, on the Respond to Webhook node, sends something as soon as the
connection is open. It is made before that moment, so it does not replace loading the
state.

A run that is retried, or taken over after a crash, can send its event again. Send
what is true now (`"status": "shipped"`) rather than what to add (`"+1"`), and
twice does no harm.

## Good to know

- **A connection lives up to an hour.** Then the server closes it, the browser opens
  it again, and the workflow checks the login again. Someone who logs out or loses
  access can go on hearing the channel until then. A stream opened with `POST` may
  carry an [`Idempotency-Key`](/concepts/api-endpoints/#idempotent-requests): the
  request sent again listens for what is left of that hour, without another run.
- **Size and names.** An event holds up to 64 KB of data; for more, send an id and let
  the page load the rest. The events one step sends to a channel hold up to 1 MB
  together, or the step fails and sends none. A channel's name has 1 to 200 characters. An event cannot be
  called `open` or `error`, which the browser uses for the connection itself.
- **Order.** Events of one run arrive in the order they were sent. Two runs that send at
  the same moment can arrive in either order.
- **Channels belong to the workspace.** The same name in another workspace is another
  channel. Every workflow of a workspace can use every channel of it, so an [embed
  session](/guides/embedding/#what-the-editor-may-reference-confinement-and-allow) that
  is confined to one workflow cannot use these two nodes, and neither can an API key
  bound to one workflow.
- **Limits.** Each server process holds up to 2,000 open streams for a workspace and
  5,000 in all. Past that, opening one is answered `429` or `503` with `Retry-After`. A
  listener that does not keep up with what is sent is disconnected and has to
  reconnect.
- **Several servers.** With PostgreSQL, an event sent by any server or worker reaches
  the listeners on all of them. A server that loses its connection to the database
  ends its streams, because it could miss an event; the browsers reconnect.
- **Proxies.** A quiet stream sends a comment every 15 seconds, and the response asks
  nginx not to buffer it. Browsers open at most six connections to a site over
  HTTP/1.1, and every tab with a stream takes one. Serve the site over HTTP/2 and that
  limit is gone.
- **Requests.** Opening a stream is one request and one run. The endpoint's request
  log shows how long it took to open, not how long it stayed open. After a restart
  every open page asks at once, and those over the workspace's
  [requests a minute](/operate/configuration-reference/#ratelimitwebhook_per_minute)
  are answered `429`; the page's own `setTimeout` above brings them back.
- **Without a browser**, any HTTP client that reads the answer as it arrives will do:
  `curl -N <address>`.

To show the words of an AI answer as they are generated, an endpoint has [a response
mode of its own](/concepts/api-endpoints/#streaming-ai-output).

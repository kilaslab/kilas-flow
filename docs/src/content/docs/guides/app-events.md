---
title: Events from your app
description: Start your customers’ workflows when something happens in your product, with signed events and safe retries.
---

When something happens in your product, your app can post a signed request to a
customer's workflow, and the workflow starts.

If your backend holds the customer's KilasFlow key, [publish a host
event](/guides/trigger-workflows/#publish-a-host-event) instead. One call starts every
workflow that listens, with no address and no signature. Sign requests when the sender
should not hold a key, or already sends signed webhooks.

You need two things:

- **A trigger pack**, which names your events and says how they are signed. [Write
  one](/guides/node-authoring/#step-5-triggers) or [generate it from your OpenAPI
  document](/guides/openapi-pack/).
- **A sender in your app**, which this page builds.

The examples send to the WAHA trigger (`pack.wahaTrigger`), which comes with KilasFlow.

## Get the address

Each trigger has its own address, `/webhook/{route}` on the KilasFlow server. Read it
from `GET /api/v1/workflows/{id}/webhooks`. It stays the same when the workflow is
switched off and on, and works only while the workflow is active. Anyone who has it can
send to it, so always set a signature secret.

A pack can also [register the address in your
app](/reference/node-packs/#lifecycle) when the workflow is activated.

## Sign the request

Unless the pack says otherwise, the signature is **HMAC-SHA512 of the raw request body,
in lowercase hex**, with no prefix and no timestamp. The pack names the header. WAHA
uses `X-Webhook-Hmac`.

Sign the exact bytes you send. In Node:

```ts
import { createHmac } from 'node:crypto';

const body = JSON.stringify(event);
const signature = createHmac('sha512', secret).update(body).digest('hex');

await fetch(`${kilasflow}/webhook/${route}`, {
  method: 'POST',
  headers: {
    'content-type': 'application/json',
    'X-Webhook-Hmac': signature,
    'X-Webhook-Request-Id': deliveryId,
  },
  body,
});
```

In Go:

```go
mac := hmac.New(sha512.New, []byte(secret))
mac.Write(body) // the exact bytes you send, not a re-marshalled copy
signature := hex.EncodeToString(mac.Sum(nil))

req, _ := http.NewRequest(http.MethodPost, webhookURL, bytes.NewReader(body))
req.Header.Set("Content-Type", "application/json")
req.Header.Set("X-Webhook-Hmac", signature)
req.Header.Set("X-Webhook-Request-Id", deliveryID)
```

A request with a bad signature starts nothing:

| The sender | Answer |
| --- | --- |
| sent no signature | `401`: `this endpoint requires a X-Webhook-Hmac signature` |
| signed other bytes, or used another secret | `401`: `the X-Webhook-Hmac signature does not match the request body` |

If your product already signs its webhooks another way, declare [that
scheme](/reference/node-packs/#hmac) in the pack. It can use SHA-256, base64, a prefix or a
timestamp.

:::caution[Without a timestamp, a captured request can be sent again]
The signature proves who sent a request, not when. To refuse old requests, use a scheme
with a timestamp and `toleranceSeconds`.
:::

## Retries and the delivery-id header

Send an id of your own with every request, the first one included. Use a message id or
an event number, and the same value when you retry. A repeat within five minutes does
not run the workflow again. It answers with the first run:

```json
{"duplicate": true, "executionId": "exec_…", "status": "succeeded"}
```

The status is `200`. It is `202`, without a `status` field, if the first run is not
recorded yet. The body never holds the first run's own response.

**Set the header's name on the trigger in the workflow.** It is the parameter
`deliveryIdHeader`, and WAHA's is `X-Webhook-Request-Id`. The editor fills it in, but a
workflow you create through the API has to include it. Without it, every retry runs the
workflow again.

## Try it

This script creates a workflow on the WAHA trigger, activates it and sends it a signed
event. Set `BASE` to your server's address and `KILASFLOW_TOKEN` to a key from
**Settings > API keys**.

```sh
# 0. Every /api/v1 call takes a key.
curl() { command curl -H "Authorization: Bearer $KILASFLOW_TOKEN" "$@"; }

# 1. Create a credential the trigger binds (activation refuses without one).
curl -X POST "$BASE/api/v1/credentials" -H 'content-type: application/json' \
  -d '{"name":"verify","type":"wahaApi","fields":{"baseUrl":"https://waha.invalid","apiKey":"k"}}'

# 2. Create the workflow. hmacSecret signs; deliveryIdHeader makes retries safe.
curl -X POST "$BASE/api/v1/workflows" -H 'content-type: application/json' \
  -d '{"schemaVersion":1,"name":"verify-app-events","settings":{},"connections":[],
       "nodes":[{"id":"trigger","name":"WAHA Trigger","type":"pack.wahaTrigger","typeVersion":202502,
         "position":{"x":0,"y":0},"credentials":{"wahaApi":"<credential id>"},
         "parameters":{"path":"recipe","session":"default","hmacSecret":"topsecret",
           "deliveryIdHeader":"X-Webhook-Request-Id"}}]}'

# 3. Activate and read the address.
curl -X POST "$BASE/api/v1/workflows/<id>/activate"
curl "$BASE/api/v1/workflows/<id>/webhooks"   # .url is /webhook/<route>

# 4. Sign and send.
BODY='{"event":"message.any","session":"default","payload":{"from":"me"}}'
SIG=$(printf '%s' "$BODY" | openssl dgst -sha512 -hmac topsecret | awk '{print $2}')
curl -X POST "$BASE/webhook/<route>" -H 'content-type: application/json' \
  -H "X-Webhook-Hmac: $SIG" -H 'X-Webhook-Request-Id: d-1' -d "$BODY"
# → 200 {"message":"Workflow was started"}

# 5. Send the same delivery id again: answered, not run.
#    → 200 {"duplicate":true,"executionId":"…","status":"succeeded"}

# 6. Leave out the signature, or sign different bytes: 401, no run.
```

`GET /api/v1/executions?workflowId=<id>` then lists one run. For an unknown route or a
wrong method, see [Webhooks](/reference/api/webhooks/).

---
title: Events from your app
description: Start your customers’ workflows when something happens in your product, with signed events and safe retries.
---

Your product can start a customer's workflow when something happens in it: a
message arrives, an order is paid, a contact changes. It does that by posting a
signed HTTP request to an address KilasFlow gives the workflow.

If your backend holds the customer's KilasFlow key, [publishing a host
event](/guides/trigger-workflows/#publish-a-host-event) is simpler: one call
starts every workflow that listens, with no address and no signature. Use the
signed request on this page when the sender should not hold a key, or already
sends signed webhooks.

Two halves make this work:

- **A trigger pack** declares which events exist and how a request is signed.
  Write it by hand with
  [Step 5 of the authoring guide](/guides/node-authoring/#step-5-triggers), or
  [generate it from an OpenAPI document](/guides/openapi-pack/).
- **Your app** signs and sends each event. That is what you build here.

Both halves must use the same signature format. KilasFlow checks the signature
before it starts anything, so a request signed wrongly never becomes a run. The
examples use the WAHA trigger pack that ships with KilasFlow
(`pack.wahaTrigger`), with an HMAC secret set.

## The signature, exactly

The default scheme, which the WAHA trigger also declares, is **HMAC-SHA512 over
the exact raw request body, written as lowercase hex, with no prefix and no
timestamp**. The header name is whatever the pack's `hmac.header` says
(`X-Webhook-Hmac` for WAHA).

- Sign the **raw bytes** of the body, before any transport encoding and after
  any JSON serialisation. Sign what you send, byte for byte.
- Hex, lowercase by convention; the comparison is case-insensitive, so an
  uppercase-hex sender passes too. Base64 is a different declared `encoding`,
  not a different way to write hex.
- No `sha512=` prefix, no version marker, nothing between the header's start
  and the digest.
- No timestamp, and therefore no staleness check. Replay protection comes
  from the delivery-id header, not from the signature.

In Node:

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

In two cases the request is refused and no run is created:

| What the sender did | Answer |
| --- | --- |
| Omitted the header | `401`: `this endpoint requires a X-Webhook-Hmac signature`. |
| Signed different bytes, or with a different secret | `401`: `the X-Webhook-Hmac signature does not match the request body`. |

A pack may declare a scheme that is not the default one: `sha256`, base64
encoding, a prefix such as `sha256=` or `v1,`, a `signingString` template
over body, timestamp and headers, a `timestampHeader` with a
`toleranceSeconds` replay guard, or the `standardWebhooks` preset. The
[reference table](/guides/node-authoring/#the-scheme-algorithm-encoding-prefix-signing-string-timestamp)
lists every field. If your product already signs its webhooks a particular
way, declare that way; the recipe above is only the zero-configuration case.

## Retries and the delivery-id header

Your app will retry a delivery when KilasFlow is slow or the network blinks,
and a retried delivery must not run the workflow twice. The trigger declares
which header carries your identifier for the delivery (`deliveryIdHeader`;
WAHA names `X-Webhook-Request-Id`). You fill it with a value unique to
this event: a message id, an event sequence number, a UUID minted per send.

- A repeated identifier inside a five-minute window is answered **without
  running the workflow again**, and the answer mirrors the original outcome.
  When the first execution already finished, the retry sees its status
  (`{"duplicate": true, "executionId": …, "status": "succeeded"}`). While it
  is still running, the retry is answered `202`, because the delivery was
  accepted.
- The window is a dedup window, not a replay guard. It makes *your* retries
  safe; it cannot stop a malicious replay of a captured delivery. The HMAC
  does that, and a scheme with no timestamp does not check freshness.
- Send the identifier on **every** delivery, including the first: the window
  is claimed before the execution is queued, so two concurrent retries of the
  same delivery cannot both run.
- The header name must be **set on the trigger node's parameters in the
  workflow document**. The pack's parameter default fills the editor's form,
  but a document written without the key binds no header name, and such a
  trigger dedupes nothing. This is deliberate: the only content-based
  alternative (hashing the body) would treat two genuinely identical messages
  as one delivery.

## The route

A trigger's inbound address is `/webhook/{route}`. The route segment is random,
minted once per trigger node, and stays the same when the workflow is switched off
and on. Treat it as a capability, not a name: anyone who holds it can deliver,
which is why the signature matters. Read it from
`GET /api/v1/workflows/{id}/webhooks`, which returns one `url` per trigger node, a
path on the KilasFlow server. Deactivating the workflow unbinds the route. The
routing answers (unknown route, wrong method, filtered deliveries) are in
[Webhooks](/reference/api/webhooks/).

If your pack declares a registration `lifecycle`, activation can also *tell
your app* the new URL: the `set` request templates the minted URL as
`{{ .PublicURL }}`. A lifecycle request is an ordinary governed outbound call
under the egress policy and the credential's scope, and it templates over a
fixed vocabulary:

| Family | Reads | Escaped? |
| --- | --- | --- |
| `{{ .Parameter.<key> }}` | a node parameter, as text (string, number, boolean) | yes: one path segment, or a query value, or JSON-escaped in a body string |
| `{{ .ParameterJSON.<key> }}` | any parameter as JSON (a `multiOptions` list, a collection) | yes, and outside a JSON string it is the JSON value itself |
| `{{ .Captured.<key> }}` | a value the registration's answer kept (`lifecycle.set.capture`) | yes, like a parameter |
| `{{ .PublicURL }}`, `{{ .Route }}` | the minted delivery URL, the route segment | no: they are the addresses the request is built on |
| `{{ .<field> }}` | a non-secret field of the credential the request authenticates with | no: a credential's base URL is an address by design |

Anything else in a lifecycle template is refused when the pack loads, and the
[authoring guide](/guides/node-authoring/#step-5-triggers) covers capture,
removal and the secret-from-answer scheme in full.

## A verification recipe

The page's claims, as a script you can run against any install with the WAHA
pack (which ships in the binary). It creates a workflow on the trigger,
activates it, and fires the four deliveries above. With authentication on, add
`-H "Authorization: Bearer $TENANT_KEY"` to steps 1 to 3:

```sh
# 0. Every /api/v1 call takes a key: make one under Settings > API keys.
curl() { command curl -H "Authorization: Bearer $KILASFLOW_TOKEN" "$@"; }

# 1. Create a credential the trigger binds (activation refuses without one).
curl -X POST "$BASE/api/v1/credentials" -H 'content-type: application/json' \
  -d '{"name":"verify","type":"wahaApi","fields":{"baseUrl":"https://waha.invalid","apiKey":"k"}}'

# 2. Create the workflow. hmacSecret signs; deliveryIdHeader dedupes.
curl -X POST "$BASE/api/v1/workflows" -H 'content-type: application/json' \
  -d '{"schemaVersion":1,"name":"verify-app-events","settings":{},"connections":[],
       "nodes":[{"id":"trigger","name":"WAHA Trigger","type":"pack.wahaTrigger","typeVersion":202502,
         "position":{"x":0,"y":0},"credentials":{"wahaApi":"<credential id>"},
         "parameters":{"path":"recipe","session":"default","hmacSecret":"topsecret",
           "deliveryIdHeader":"X-Webhook-Request-Id"}}]}'

# 3. Activate and read the minted route.
curl -X POST "$BASE/api/v1/workflows/<id>/activate"
curl "$BASE/api/v1/workflows/<id>/webhooks"   # .url is /webhook/<route>

# 4. Sign and deliver.
BODY='{"event":"message.any","session":"default","payload":{"from":"me"}}'
SIG=$(printf '%s' "$BODY" | openssl dgst -sha512 -hmac topsecret | awk '{print $2}')
curl -X POST "$BASE/webhook/<route>" -H 'content-type: application/json' \
  -H "X-Webhook-Hmac: $SIG" -H 'X-Webhook-Request-Id: d-1' -d "$BODY"
# → 200 {"message":"Workflow was started"}

# 5. Replay the same delivery id: answered, not run.
#    → 200 {"duplicate":true,"executionId":"…","status":"succeeded"}

# 6. Drop the signature, or sign different bytes: 401, no execution.
```

`GET /api/v1/executions?workflowId=<id>` shows exactly one execution after
steps 4–6: the replay answered from the record, and the refusals never became
runs.

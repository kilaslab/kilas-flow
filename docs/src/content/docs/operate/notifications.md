---
title: Notifications
description: Signed events to your backend when a run fails or finishes, or a workflow is switched on or off.
sidebar:
  order: 6.5
---

KilasFlow can post a signed event to your backend when a run ends or a workflow is
switched on or off. Each tenant has one address of its own.

## Turn it on

1. Set a signing key on every server process, and restart. Without it, nothing is sent:

   ```bash
   export KILASFLOW_NOTIFICATIONS_SIGNING_KEY="$(openssl rand -base64 32)"
   ```

2. Give the tenant an address, with the [operator
   key](/operate/tenants/#the-operator-credential):

   ```bash
   curl -X PATCH "$KILASFLOW_URL/api/v1/tenants/acme" \
     -H "Authorization: Bearer $OPERATOR_KEY" \
     -H "Content-Type: application/json" \
     -d '{"settings":{"notifications":{"url":"https://app.example.com/hooks/kilasflow","events":["execution.failed","workflow.deactivated"]}}}'
   ```

`url` is an `http` or `https` address without a user name or password. Set it to `null`
to turn notifications off. The server's [outbound policy](/operate/security/) applies, so
a private address needs an entry in `outbound.allowed_private_endpoints`.

`events` lists what to send. Without it, only failed runs are sent.

| Event | Sent when |
| --- | --- |
| `execution.failed` | a run fails, runs out of time, passes a wait's deadline, or loses its worker too often |
| `execution.completed` | a run succeeds |
| `workflow.activated` | a workflow is switched on, or a version is published |
| `workflow.deactivated` | an active workflow is switched off or deleted |

A cancelled run sends nothing.

## What you receive

```http
POST /hooks/kilasflow HTTP/1.1
Content-Type: application/json
webhook-id: evt_01a21c17-36f0-78be-899d-df593b434988
webhook-timestamp: 1795761613
webhook-signature: v1,K5oZfzN95Z9UVu1EsfQmfVNQhnkZ2pj9o9NDN/H/pI4=

{"id":"evt_01a21c17-36f0-78be-899d-df593b434988","type":"execution.failed","tenantId":"acme","createdAt":"2026-11-27T08:20:13.168568Z","data":{"executionId":"exec_…","workflowId":"wf_…","workflowVersionId":"wfv_…","status":"failed","trigger":"webhook","error":{"code":"node.failed","message":"…"},"startedAt":"…","finishedAt":"…"}}
```

The `data` of a `workflow.*` event has `workflowId`, `versionId` and `name`.

Answer with a `2xx` status within ten seconds (`notifications.timeout`). Anything else
counts as failed, a redirect too. KilasFlow tries again within 30 seconds, then
waits longer each time, up to an hour. After 8 attempts (`notifications.max_attempts`) it
gives up, and the event stays in the [log](#the-delivery-log) as `dead`.

**The same event can arrive twice.** Skip an `id` you have handled. Take the `id` from
the body, because the signature does not cover the `webhook-id` header.

## Check the signature

1. Take the raw body and the `webhook-timestamp` header.
2. Compute the HMAC-SHA256 of `{webhook-timestamp}.{raw body}` with the tenant's secret,
   and write it in base64.
3. Compare `v1,` and that value with `webhook-signature`, in constant time.
4. Refuse a timestamp more than five minutes from now.

A Standard Webhooks library can't check it: the event id is not signed, and the secret is
used as text. A KilasFlow trigger with `hmac.preset: standardWebhooks` can.

### Get a tenant's secret

Each tenant has its own secret, made from your signing key and the tenant's id. Compute
it, and give it to whoever runs that tenant's address:

```bash
printf 'kilasflow-notifications:%s' acme \
  | openssl dgst -sha256 -hmac "$KILASFLOW_NOTIFICATIONS_SIGNING_KEY" -binary \
  | base64
```

Never give out the signing key itself. If you change it, every tenant's secret changes at
once.

## The delivery log

```bash
curl "$KILASFLOW_URL/api/v1/notifications/deliveries?status=dead" \
  -H "Authorization: Bearer $TENANT_KEY"
```

This lists the tenant's events, newest first. It takes a tenant key with `workflow:read`.
An embed session and a key bound to one workflow are refused.

| Field | Meaning |
| --- | --- |
| `status` | `pending`, `delivered` or `dead`. You can filter on it. |
| `attempts`, `lastStatusCode`, `lastError` | What happened so far |
| `nextAttemptAt` | When it is tried again |
| `payload` | The exact body |

An entry also has the event's id and type, and the scheme and host of the address. The
rest of the address is left out, because it can hold a token. Set `limit` from 1 to 200;
the default is 50.

If `lastError` says `the egress policy refused the endpoint`, the server may not call
that address.

Events are deleted after `notifications.retention`, also those that never arrived. The
default is a week, and you can set one hour to 90 days. A new `url` applies to new events
only. Those already waiting still go to the old one.

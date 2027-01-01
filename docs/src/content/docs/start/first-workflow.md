---
title: Your first workflow
description: Build a small API that takes an order, works out the total and answers. It takes ten minutes.
---

The API you build prices an order. For a total over 100 it
answers `202` and `"status": "review"`, and for the rest `200` and
`"status": "accepted"`.

You build it in the editor (steps 2 to 4). Steps 5 and 6 make the same workflow over
the API and from the command line.

If you [installed KilasFlow with Docker](/start/install/), it is running and you have an
account, so start at [step 2](#2-build-the-workflow-in-the-editor). You need `curl`, and
`jq` for step 5.

## 1. Start the server from a build

This step is for the binary you [built from source](/start/install/#building-from-source).
If the Docker one runs, stop it with `docker compose down`, because both use port 8080.
In the root of the checkout, run:

<!-- snippet: e2e server -->
```sh
export KILASFLOW_SERVER_PORT=8080
export KILASFLOW_DATABASE_DSN=first-workflow-data/kilasflow.db
./bin/kilasflow
```

The server is ready when the log says `http server listening`. You can ignore the
warnings about an encryption key and an embed signing key. Leave it running, and use a
second terminal in the same folder for the rest.

Open **http://localhost:8080** and create the owner account. That also signs you in.

## 2. Build the workflow in the editor

Open **http://localhost:8080/app/workflows** and click **New workflow**. Name it
`Order triage` and click **Create workflow**.

![The Workflows page, with New workflow marked at the top right](../../../assets/guides/new-workflow-light.webp)

### Receive the order

Click the **+** above **Start with a trigger**, search for **Webhook** and pick it.

![An empty canvas, with the plus above Start with a trigger marked](../../../assets/guides/first-trigger-light.webp)

![The list of nodes: 1, the search field with webhook typed in it. 2, the Webhook node in the results](../../../assets/guides/node-search-light.webp)

Its settings open on the right. Set:

| Field | Value |
| --- | --- |
| Path | `orders` |
| HTTP method | `POST` |
| Respond | Using a Respond to Webhook node |

![The editor with the Webhook node on the canvas and its settings on the right: 1, Path. 2, HTTP method. 3, Respond](../../../assets/guides/webhook-settings-light.webp)

The path is only a label. The real address is random, and you see it in step 4.

### Work out the price

Hover over the Webhook node, click the **+** beside it, and add a **Set** node.

![The Webhook node on the canvas, with the plus to its right marked](../../../assets/guides/add-step-light.webp)

Right-click it, choose **Rename**, and call it `Price order`. Set **Input fields to
include** to **No input fields**, so the output holds only what you set. Then click **Add
field** three times:

| Name | Type | Value |
| --- | --- | --- |
| `customer` | String | `{{ $json.body.customer }}` |
| `total` | Number | `{{ $json.body.quantity * $json.body.unitPrice }}` |
| `status` | String | `{{ $json.body.quantity * $json.body.unitPrice > 100 ? 'review' : 'accepted' }}` |

![The settings of Price order: 1, Input fields to include. 2, the three fields with their types and values](../../../assets/guides/set-fields-light.webp)

`{{` starts an [expression](/concepts/expressions/), which is JavaScript. `$json` is what
comes into the node, here the request, so `$json.body.customer` is the `customer` in its
JSON body.

### Answer the caller

Add a **Respond to Webhook** node after **Price order** and set:

| Field | Value |
| --- | --- |
| Respond with | First incoming item |
| Status code | point at the field, switch it to **Expression**, then `{{ $json.status === 'review' ? 202 : 200 }}` |

![The settings of Respond to Webhook, with the Expression switch beside Status code marked](../../../assets/guides/expression-switch-light.webp)

The editor saves on its own a moment after you stop editing; the toolbar then says
**All changes saved**. **Save** (Ctrl+S) at the top saves at once.

## 3. Run it with test data

Click **Execute workflow** under the canvas.

![The finished workflow, Webhook to Price order to Respond to Webhook, with Execute workflow marked below it](../../../assets/guides/order-triage-light.webp)

The editor asks you for a request. Replace its sample with this, and click **Run with this
request**:

```text
{
  "headers": {},
  "query": {},
  "body": { "customer": "Ada", "quantity": 3, "unitPrice": 45 }
}
```

![The sample request: 1, the field for the JSON. 2, Run with this request](../../../assets/guides/sample-request-light.webp)

Each node gets a tick as it finishes. Double-click **Price order** to see what came in
beside what went out:

```text
{ "customer": "Ada", "total": 135, "status": "review" }
```

![Price order, opened: 1, what came in. 2, its settings. 3, what went out](../../../assets/guides/node-view-light.webp)

The **Executions** tab in the toolbar lists every run. Open one to look inside each step
again.

## 4. Switch it on and call it

Turn on the switch marked **Inactive** in the toolbar. It now says **Active**. Edits you
make from now on are saved as a draft: the live version keeps running until you press
**Publish changes**.

![The right end of the toolbar, with the switch beside Inactive marked](../../../assets/guides/active-switch-light.webp)

Click the **Webhook** node and press **Copy URL** under **Webhook URL**.

![The top of the settings of the Webhook node, with Copy URL beside the address marked](../../../assets/guides/webhook-url-light.webp)

Put the address into a variable in
a terminal, `WEBHOOK_URL=http://localhost:8080/webhook/…`. Then send two orders:

<!-- snippet: e2e call -->
```sh
curl -sS -X POST "$WEBHOOK_URL" -H 'Content-Type: application/json' \
  -d '{"customer":"Ada","quantity":3,"unitPrice":45}' -w '  HTTP %{http_code}\n'
curl -sS -X POST "$WEBHOOK_URL" -H 'Content-Type: application/json' \
  -d '{"customer":"Grace","quantity":2,"unitPrice":12.5}' -w '  HTTP %{http_code}\n'
```

<!-- snippet: e2e call-output -->
```text
{"customer":"Ada","status":"review","total":135}  HTTP 202
{"customer":"Grace","status":"accepted","total":25}  HTTP 200
```

That is a working API. It accepts any order for now: one without a `unitPrice` gets
`"total": null`. An [API endpoint](/concepts/api-endpoints/) can check each request first,
and has an address such as `POST /v1/orders`.

You can stop here and [put the editor in an app](/guides/embed-quickstart/).

## 5. The same workflow over the API

The API takes a key. Open **Settings** in the menu, press **New API key** and give it the
label `first workflow`. The key starts with `kfa1_` and is shown only once.

![The Settings page: 1, Settings in the menu. 2, New API key beside API keys](../../../assets/guides/api-keys-light.webp)

![The new key, with its label filled in and Create key marked](../../../assets/guides/api-key-new-light.webp)

<!-- snippet: e2e api-key -->
```sh
export KILASFLOW_URL=http://127.0.0.1:8080
export KILASFLOW_TOKEN=kfa1_…   # the key you just made
```

This is the workflow you built, as a file. A value that is an expression is written
`{"mode": "expression", "value": "…"}`:

<!-- snippet: e2e workflow-file -->
```sh
cat > order-triage.json <<'EOF'
{
  "schemaVersion": 1,
  "name": "Order triage",
  "nodes": [
    {
      "id": "webhook",
      "name": "Webhook",
      "type": "kilasflow.webhook",
      "typeVersion": 1,
      "position": { "x": 0, "y": 0 },
      "parameters": { "path": "orders", "httpMethod": "POST", "responseMode": "responseNode" }
    },
    {
      "id": "price",
      "name": "Price order",
      "type": "kilasflow.set",
      "typeVersion": 1,
      "position": { "x": 240, "y": 0 },
      "parameters": {
        "include": "none",
        "assignments": {
          "assignments": [
            { "id": "customer", "name": "customer", "type": "string",
              "value": { "mode": "expression", "value": "{{ $json.body.customer }}" } },
            { "id": "total", "name": "total", "type": "number",
              "value": { "mode": "expression", "value": "{{ $json.body.quantity * $json.body.unitPrice }}" } },
            { "id": "status", "name": "status", "type": "string",
              "value": { "mode": "expression", "value": "{{ $json.body.quantity * $json.body.unitPrice > 100 ? 'review' : 'accepted' }}" } }
          ]
        }
      }
    },
    {
      "id": "respond",
      "name": "Respond",
      "type": "kilasflow.respondToWebhook",
      "typeVersion": 1,
      "position": { "x": 480, "y": 0 },
      "parameters": {
        "respondWith": "firstIncomingItem",
        "responseCode": { "mode": "expression", "value": "{{ $json.status === 'review' ? 202 : 200 }}" }
      }
    }
  ],
  "connections": [
    { "id": "c1", "kind": "main", "source": { "nodeId": "webhook", "port": "main" }, "target": { "nodeId": "price", "port": "main" } },
    { "id": "c2", "kind": "main", "source": { "nodeId": "price", "port": "main" }, "target": { "nodeId": "respond", "port": "main" } }
  ],
  "settings": {}
}
EOF
```

Create it, activate it and read its address:

<!-- snippet: e2e create -->
```sh
auth="Authorization: Bearer $KILASFLOW_TOKEN"
WORKFLOW_ID=$(curl -fsS -H "$auth" -H 'Content-Type: application/json' \
  -d @order-triage.json $KILASFLOW_URL/api/v1/workflows | jq -r .id)
curl -fsS -X POST -H "$auth" $KILASFLOW_URL/api/v1/workflows/$WORKFLOW_ID/activate | jq -c '{active, notices}'
WEBHOOK_URL=$KILASFLOW_URL$(curl -fsS -H "$auth" $KILASFLOW_URL/api/v1/workflows/$WORKFLOW_ID/webhooks | jq -r '.[0].url')
echo "$WEBHOOK_URL"
```

```text
{"active":true,"notices":[]}
http://127.0.0.1:8080/webhook/40e923dc52b8b9ab11237e8153e0a886
```

This is a second workflow with its own address. Send it the two orders from step 4, then
read the runs back, newest first:

<!-- snippet: e2e executions -->
```sh
curl -fsS -H "$auth" "$KILASFLOW_URL/api/v1/executions?workflowId=$WORKFLOW_ID&limit=2" \
  | jq -c '.items[] | {status, trigger}'
```

```text
{"status":"succeeded","trigger":"webhook"}
{"status":"succeeded","trigger":"webhook"}
```

`GET /api/v1/executions/{id}` returns one run with the input and output of every node.
Your server has the API reference at **http://localhost:8080/docs**.

## 6. The same workflow from the command line

This step needs the binary you built. It reads the two variables from step 5:

<!-- snippet: e2e cli -->
```sh
CLI_WORKFLOW_ID=$(./bin/kilasflow workflow create --file order-triage.json --quiet)
./bin/kilasflow workflow activate "$CLI_WORKFLOW_ID" --yes --quiet
./bin/kilasflow workflow webhooks "$CLI_WORKFLOW_ID" --quiet
./bin/kilasflow run "$CLI_WORKFLOW_ID" --trigger webhook \
  --input '{"body":{"customer":"Ada","quantity":3,"unitPrice":45}}' --wait \
  | jq -c '.data | {status, answer: .output.respond[0][0].json}'
```

```text
wf_01a27aed-487f-74df-aa3f-8ec78415855f
/webhook/4c549e285a52e5c97919d6b056e03245
{"status":"succeeded","answer":{"customer":"Ada","status":"review","total":135}}
```

`activate` asks for `--yes` because it opens a public address. `run --wait` does what
**Execute** does in the editor, and exits with 1 if the run failed. The [command line
reference](/reference/cli/) has every command.

## Clean up

With Docker, delete the workflows in the editor. If you started the server from a build,
stop it with Ctrl-C and remove what these steps made:

<!-- snippet: e2e cleanup -->
```sh
rm -rf first-workflow-data order-triage.json
```

The server also made a `data` folder for its caches. Delete it too, unless you keep
another KilasFlow in this checkout, because its database is in there.

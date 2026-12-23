---
title: Your first workflow
description: Ten minutes. You build a workflow that takes an order over HTTP, works out the total and answers the caller, first in the editor, then from a file.
---

You are going to make a small API. Someone sends it an order, it works out the
total, and it answers at once: `202` and `"status": "review"` for an order over
100, `200` and `"status": "accepted"` for the rest.

You build it in the editor, try it, switch it on and call it with `curl`. If you
like working from files, two more steps make the same workflow over the API and
with the command line.

## Before you start

**You followed [Installation](/start/install/) with Docker?** Then KilasFlow is
running and asks for no sign-in. Go straight to [step
2](#2-build-the-workflow-in-the-editor). You need `curl`, and `jq` for step 5.

**You built the binary yourself?** ([Building from
source](/start/install/#building-from-source) makes `bin/kilasflow`.) Do step 1,
which also turns sign-in on. If the Docker one is still running, stop it first with
`docker compose down`, because both use port 8080. You need two terminals in the root of the checkout,
and `curl`, `jq` and `openssl`.

CI runs every command on this page against a fresh build and compares the
answers. The clicks in steps 2 to 4 it replaces with the file from step 5.

## 1. Start the server from a build

Put the settings for this try-out in a file. They turn sign-in on, make an
account, and keep the database in a folder of its own:

<!-- snippet: e2e settings -->
```sh
cat > .env.first-workflow <<EOF
KILASFLOW_SERVER_PORT=8080
KILASFLOW_DATABASE_DSN=first-workflow-data/kilasflow.db
KILASFLOW_AUTH_ENABLED=true
KILASFLOW_AUTH_SIGNING_KEY=$(openssl rand -base64 32)
KILASFLOW_AUTH_BOOTSTRAP_EMAIL=you@example.com
KILASFLOW_BOOTSTRAP_PASSWORD=change-me-locally
KILASFLOW_AUTH_COOKIE_INSECURE=true
EOF
```

The last line lets the browser stay signed in over plain `http://localhost`.
Never set it on a server others can reach.

In the first terminal, start the server:

<!-- snippet: e2e server -->
```sh
set -a; . ./.env.first-workflow; set +a
./bin/kilasflow
```

It is ready when the log says `http server listening`. The warnings about an
encryption key and an embed signing key don't matter here. Leave it running.

Open **http://localhost:8080/app/workflows** and sign in as `you@example.com`
with the password `change-me-locally`.

## 2. Build the workflow in the editor

Open **http://localhost:8080/app/workflows**, click **New workflow**, name it
`Order triage` and click **Create workflow**.

### Receive the order

Click the **+** above **Start with a trigger**, search for **Webhook** and pick it. Its
settings open beside the canvas. Set:

| Field | Value |
| --- | --- |
| Path | `orders` |
| HTTP method | `POST` |
| Respond | Using a Respond to Webhook node |

The path is only a label. KilasFlow makes up a random address for this node, and
you will see it in step 4.

### Work out the price

Hover the Webhook node, click the **+** beside it, and add a **Set** node.
Rename it `Price order` (right-click the node, **Rename**). Set **Input Fields
to Include** to **No Input Fields**, so the output holds only what you set, and
click **Add field** three times:

| Name | Type | Value |
| --- | --- | --- |
| `customer` | String | `{{ $json.body.customer }}` |
| `total` | Number | `{{ $json.body.quantity * $json.body.unitPrice }}` |
| `status` | String | `{{ $json.body.quantity * $json.body.unitPrice > 100 ? 'review' : 'accepted' }}` |

Typing `{{` turns a value into an [expression](/concepts/expressions/). `$json`
is what comes into the node, here the request, so `$json.body.customer` is the
`customer` in its JSON body. What you write inside is JavaScript: sums,
comparisons and `? :` all work.

### Answer the caller

Add a **Respond to Webhook** node after **Price order** and set:

| Field | Value |
| --- | --- |
| Respond with | First incoming item |
| Status code | point at the field, switch it to **Expression**, then `{{ $json.status === 'review' ? 202 : 200 }}` |

The caller gets what **Price order** made, as JSON, with the status code the
expression picks.

Click **Save**.

## 3. Run it with test data

Click **Execute**. Nobody has sent an order yet, so the editor asks you for one.
Replace its sample with:

```text
{
  "headers": {},
  "query": {},
  "body": { "customer": "Ada", "quantity": 3, "unitPrice": 45 }
}
```

and click **Run with this request**. Each node gets a tick as it finishes.
Double-click **Price order** to see what came in beside what went out:

```text
{ "customer": "Ada", "total": 135, "status": "review" }
```

Every run is kept, wherever it was started. The **Executions** tab in the toolbar
lists them, and you can open any of them to look inside each step again.

## 4. Switch it on and call it

Save, then turn on the switch marked **Inactive** in the toolbar. It now says
**Active**. Click the **Webhook** node. **Webhook URL** now shows the address and says that it is live.
Copy it into a variable in a terminal, `WEBHOOK_URL=http://localhost:8080/webhook/…`,
and send two orders:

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

That is a working API. Both runs are in the executions list.

It trusts its callers for now: an order without a `unitPrice` gets
`"total": null` and is accepted. An [API endpoint](/concepts/api-endpoints/) can
check each request against a schema before the workflow starts. A webhook can
also answer in [other ways](/concepts/webhooks/#four-ways-to-answer), such as at
once, before the work is done.

You can stop here and go on to [embedding the editor](/guides/embed-quickstart/).
Steps 5 and 6 do the same without the editor.

## 5. The same workflow over the API

Everything you did in the editor is also an API call. With sign-in on, the API
needs a key. These lines sign in and make one. (With sign-in off, as after a
Docker install, run only the first line.)

<!-- snippet: e2e api-key -->
```sh
export KILASFLOW_URL=http://127.0.0.1:8080
curl -fsS -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"email":"you@example.com","password":"change-me-locally"}' \
  $KILASFLOW_URL/api/v1/auth/login > /dev/null
export KILASFLOW_TOKEN=$(curl -fsS -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"label":"first workflow"}' $KILASFLOW_URL/api/v1/api-keys | jq -r .token)
```

The key starts `kfa1_` and is shown only once. You can also make one in the
editor, under **Settings**, **API keys**.

This is the workflow you built, as a file. Where a value is an expression, the
file says so with `{"mode": "expression", "value": "…"}`:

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

This is a second workflow, with an address of its own. Send it the two orders
from step 4 and you get the same two answers. Then read the runs back, newest
first:

<!-- snippet: e2e executions -->
```sh
curl -fsS -H "$auth" "$KILASFLOW_URL/api/v1/executions?workflowId=$WORKFLOW_ID&limit=2" \
  | jq -c '.items[] | {status, trigger}'
```

```text
{"status":"succeeded","trigger":"webhook"}
{"status":"succeeded","trigger":"webhook"}
```

`GET /api/v1/executions/{id}` returns one run with what went into and out of every
node. Your own server has the whole API reference at
**http://localhost:8080/docs**.

## 6. The same workflow from the command line

This step needs the binary you built. It is a client of the API too, and reads
the two variables from step 5:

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

`activate` asks for `--yes` because it opens a public address. `run --wait` is
**Execute** in the editor: it starts the workflow with the input you give, waits,
and exits with 1 if the run failed. The [command line
reference](/reference/cli/) has every command.

## Clean up

With Docker, delete the two workflows in the editor. If you started the server
from a build, stop it with Ctrl-C and remove what this page made:

<!-- snippet: e2e cleanup -->
```sh
rm -rf first-workflow-data .env.first-workflow cookies.txt order-triage.json
```

The server also made a `data` folder for its caches. Delete that too, unless you
keep another KilasFlow in this checkout: its database is in there.

## Next steps

- **[Embed quickstart](/guides/embed-quickstart/)**: put this editor inside an app
  of your own.
- **[API endpoints](/concepts/api-endpoints/)**: give a workflow a proper address
  such as `POST /v1/orders`, with keys, limits and checks. You can also make a
  [REST API from a data table](/concepts/api-endpoints/#a-rest-api-from-a-data-table)
  in a few clicks.
- **[Import from n8n](/guides/n8n-migration/)**: bring a workflow you already have.
- **[Loops and waiting](/concepts/execution-model/#inside-one-run)**: repeat until
  something is ready, without keeping a worker busy.

---
title: Your first workflow
description: Ten minutes from a running server to a webhook that prices an order and answers its caller, built in the editor, then again over the API and with the CLI. Every command on the page is run in CI.
---

This page takes you from a server you have just built to a small workflow that
does something useful: it takes an order over HTTP, works out the total, and
answers the caller straight away. Orders over 100 come back `202` with
`"status": "review"`, the rest `200` with `"status": "accepted"`. You build it
in the editor, run it with test data, activate it and call it with `curl`. Then
you make the same workflow from a JSON file, over the API and with the CLI.

It takes about ten minutes.

**The commands on this page are tested.** CI reads this file, runs each command
block in order against a freshly built binary, and compares the answers with
the ones printed here. It changes the port number, and in place of the clicks
in steps 2 to 4 it creates the same workflow from the JSON document in step 5.
The test is `e2e/tests/first-workflow.spec.ts`.

## Before you start

- A checkout of the repository with the binary built, as in
  [Building from source](/start/install/#building-from-source): `make setup`,
  then `make build-all`, which leaves `bin/kilasflow`. If you run KilasFlow with
  Docker Compose instead, put the settings from step 1 in `.env`, and in step 6
  read `./bin/kilasflow` as `docker compose exec kilasflow kilasflow`.
- `curl`, `jq`, `openssl` and a browser.
- Two terminals, both in the root of the checkout.

## 1. Start the server and sign in

One file holds the settings for this try-out. It turns authentication on, so
there is an account to sign in with, and keeps the database in a directory of
its own rather than in `./data`:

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

`KILASFLOW_AUTH_COOKIE_INSECURE` lets the browser keep the session cookie over
plain `http://localhost`. It is for this machine only: never set it on a server
anything else can reach. The file name matches `.env.*` in `.gitignore`, so git
does not pick it up.

In the first terminal, start the server:

<!-- snippet: e2e server -->
```sh
set -a; . ./.env.first-workflow; set +a
./bin/kilasflow
```

The log ends with `http server listening`, and a line above it says
`created the first account email=you@example.com`. The warnings about the
encryption key and the embed signing key are expected: this workflow stores no
credentials and embeds nothing. Leave the server running.

Open **http://localhost:8080/app/workflows**. You are sent to the sign-in page.
Sign in as `you@example.com` with the password `change-me-locally`.

## 2. Build the workflow in the editor

Click **New workflow**, name it `Order triage` and click **Create workflow**.
The canvas is empty. Click **Add first workflow step**, search for **Webhook**
and pick it. Its settings open beside the canvas. Set:

| Field | Value |
| --- | --- |
| Path | `orders` |
| HTTP method | `POST` |
| Respond | Using a Respond to Webhook node |

The path is a label. The public address is a random route the server mints for
this node, and it does not change afterwards; see
[Triggers and webhooks](/concepts/webhooks/).

Hover the Webhook node, click the **+** beside it, and add a **Set** node.
Rename it `Price order` (right-click the node, **Rename**). Set **Input Fields
to Include** to **No Input Fields**, so the output holds only what you set, and
click **Add field** three times:

| Name | Type | Value |
| --- | --- | --- |
| `customer` | String | `{{ $json.body.customer }}` |
| `total` | Number | `{{ $json.body.quantity * $json.body.unitPrice }}` |
| `status` | String | `{{ $json.body.quantity * $json.body.unitPrice > 100 ? 'review' : 'accepted' }}` |

Typing `{{` in a value turns it into an expression. `$json` is the item coming
into the node, here the request the Webhook received, so `$json.body.customer`
is the `customer` field of the JSON body. An expression is JavaScript
expression syntax over a closed set of names: arithmetic, comparisons and the
ternary work, and nothing can reach the file system or the network. See
[Expressions](/concepts/expressions/) for what is available.

Add a **Respond to Webhook** node after **Price order** and set:

| Field | Value |
| --- | --- |
| Respond with | First incoming item |
| Status code | switch the field to **Expression**, then `{{ $json.status === 'review' ? 202 : 200 }}` |

The caller gets the item **Price order** made, as JSON, with the status code
the expression picks.

:::note[Why not an If node]
An If node feeding two Respond to Webhook nodes is the other way to write this,
and it runs. But a condition row in the editor stores what you type as its left
value as plain text, not as an expression, so `{{ $json.total }}` typed there is
compared as that literal string and a number comparison fails. Until that
changes, decide in an expression as above, or write the If node over the API
with the condition's `leftValue` set to
`{"mode": "expression", "value": "{{ $json.total }}"}`.
:::

Click **Save**.

## 3. Run it with test data

Click **Execute**. A workflow that starts at a webhook has no request to run
from, so the editor asks for one. Replace the sample it offers with:

```text
{
  "headers": {},
  "query": {},
  "body": { "customer": "Ada", "quantity": 3, "unitPrice": 45 }
}
```

and click **Run with this request**. The run is queued and the editor follows
it, so each node is marked as it finishes, with the number of items it produced
on its outgoing edge. Click **Price order** to see its input beside its output:

```text
{ "customer": "Ada", "total": 135, "status": "review" }
```

Every run is recorded node by node, whether it was started from the editor, a
webhook or the API. **Open this workflow's executions** lists them; open one to
read each node's input and output after the fact. A run from the editor
answers no caller, because nobody called: the Respond to Webhook node passes its
item through, and that is all you see of it here.

## 4. Activate it and call it

Turn on the **Workflow active** switch in the toolbar. Activating compiles the
saved revision and binds the webhook, so save first if you changed anything.
Click the **Webhook** node: **Webhook URL** now shows the public address and
says that it is live. In the second terminal, put it in a variable,
`WEBHOOK_URL=http://localhost:8080/webhook/…`, and call it twice:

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

Both runs are in the executions list with the trigger `webhook`. The caller is
answered the moment the Respond to Webhook node runs, and anything after it in
the workflow carries on; the other ways a webhook can answer are in
[Four ways to answer](/concepts/webhooks/#four-ways-to-answer). Note what this
version does not check: a request without `unitPrice` gets `"total": null` and
is accepted.

## 5. The same workflow over the API

Everything the editor did is an API call, and the API needs a key. You can
create one under **Settings**, **API keys**. From the second terminal it is two
calls, signing in and then minting the key:

<!-- snippet: e2e api-key -->
```sh
export KILASFLOW_URL=http://127.0.0.1:8080
curl -fsS -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"email":"you@example.com","password":"change-me-locally"}' \
  $KILASFLOW_URL/api/v1/auth/login > /dev/null
export KILASFLOW_TOKEN=$(curl -fsS -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"label":"first workflow"}' $KILASFLOW_URL/api/v1/api-keys | jq -r .token)
```

The token starts `kfa1_` and is shown only once. These two variables are also
what the CLI reads in step 6.

This is the workflow you built, as the document the editor saves. A parameter
holds either a fixed value or an expression, and an expression is the explicit
object `{"mode": "expression", "value": "…"}`, never a string that happens to
contain braces:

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

An empty `notices` list means the trigger needs nothing more. The route is new:
it belongs to this workflow's Webhook node, not to the one you built in the
editor. Run the two `curl` commands from step 4 again, and you get the same two
answers. Then read the runs back, newest first:

<!-- snippet: e2e executions -->
```sh
curl -fsS -H "$auth" "$KILASFLOW_URL/api/v1/executions?workflowId=$WORKFLOW_ID&limit=2" \
  | jq -c '.items[] | {status, trigger}'
```

```text
{"status":"succeeded","trigger":"webhook"}
{"status":"succeeded","trigger":"webhook"}
```

`GET /api/v1/executions/{id}` returns one run with every node's input and
output under `nodeRuns`. The running server serves its full API reference at
`/docs`.

## 6. The same workflow with the CLI

The binary is also a command-line client of the API. It reads the server and the
key from `KILASFLOW_URL` and `KILASFLOW_TOKEN`, which step 5 exported, and
prints one JSON envelope per command when its output is piped:

<!-- snippet: e2e cli -->
```sh
CLI_WORKFLOW_ID=$(./bin/kilasflow workflow create --file order-triage.json --quiet)
./bin/kilasflow workflow activate "$CLI_WORKFLOW_ID" --yes --quiet
./bin/kilasflow api list-workflow-webhooks --path id="$CLI_WORKFLOW_ID" | jq -r '.data[0].url'
./bin/kilasflow run "$CLI_WORKFLOW_ID" --trigger webhook \
  --input '{"body":{"customer":"Ada","quantity":3,"unitPrice":45}}' --wait \
  | jq -c '.data | {status, answer: .output.respond[0][0].json}'
```

```text
wf_01a27aed-487f-74df-aa3f-8ec78415855f
/webhook/4c549e285a52e5c97919d6b056e03245
{"status":"succeeded","answer":{"customer":"Ada","status":"review","total":135}}
```

`activate` is guarded and needs `--yes`, because activating is what publishes a
public endpoint. `run --wait` is the command-line version of the editor's
**Execute**: the input becomes the output of the trigger that `--trigger` names
by node id, the command waits for the run to finish, and it exits 1 if the run
failed. `kilasflow exec list --workflow "$CLI_WORKFLOW_ID"` lists the runs.
Every verb is in the [Agent CLI](/reference/cli/) reference.

## Clean up

Stop the server with Ctrl-C in the first terminal, then remove what this page
created:

<!-- snippet: e2e cleanup -->
```sh
rm -rf first-workflow-data .env.first-workflow cookies.txt order-triage.json
```

## Next steps

- **Bring a workflow over from n8n.** Import an n8n export and read what carried
  over and what did not: [Import and export n8n workflows](/guides/n8n-migration/).
- **Publish a REST API from a data table.** **Create REST API** on a data
  table's page makes a workflow of API Endpoint nodes that serves its rows:
  [A REST API from a data table](/concepts/api-endpoints/#a-rest-api-from-a-data-table).
- **Embed the editor in your own product.** Tenants, embed sessions and the host
  SDK, in fifteen minutes: [Embed quickstart](/guides/embed-quickstart/).
- **Poll until something is ready.** A loop that passes through a Wait node asks
  a service, waits and asks again, and holds no worker while it waits. A loop
  that goes back through an If, retrying until the answer passes, runs too:
  [Inside one run](/concepts/execution-model/#inside-one-run).

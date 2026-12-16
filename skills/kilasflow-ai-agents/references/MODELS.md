# Choosing a model node and its credential

Several node types supply a chat model to an agent or a chain: every node whose
output has the kind `ai_languageModel`. List them with
`kilasflow node list --json | jq -r '.data.items[] | select(.category != "Imported" and any(.outputs[]?; .kind == "ai_languageModel")) | .type'`,
and read the live definition of each with `kilasflow node describe <type>`. Each has one
output, `model`, of kind `ai_languageModel`, and none has an input. They differ
in where the model lives and which credential reaches it. The table lists the ones
that were shipped when this was written.

| Node | Model lives at | Credential type | Model is stored as |
| --- | --- | --- | --- |
| `kilasflow.lmChatOpenAi` | OpenAI | `openAiApi` | a resource locator, `{ "__rl": true, "mode": "list", "value": "gpt-5-mini" }` |
| `kilasflow.lmChatOpenRouter` | OpenRouter's catalogue | `openRouterApi` | a resource locator, `{ "__rl": true, "mode": "list", "value": "openai/gpt-4.1-mini" }` |
| `kilasflow.lmChatAnthropic` | Anthropic, over its own Messages API | `anthropicApi` | a resource locator, `{ "__rl": true, "mode": "list", "value": "claude-opus-5-5" }` |
| `kilasflow.lmChatAzureOpenAi` | a deployment in an Azure OpenAI resource | `azureOpenAiApi` | a string, the deployment name: `"model": "prod-gpt-4o"` |
| `kilasflow.lmOpenHuggingFaceInference` | Hugging Face Inference Providers, over the router's OpenAI-compatible chat completions | `huggingFaceApi` | a string, the model ID: `"model": "meta-llama/Llama-3.1-8B-Instruct"` |
| `kilasflow.chatModel` | any OpenAI-compatible endpoint, by `baseUrl` (Ollama, LM Studio, vLLM, a gateway) | `httpBearerAuth`, optional | a string, `"model": "llama3.1"` |

Read the live definition before you write one: `kilasflow node describe
kilasflow.lmChatOpenAi` prints every key, default and option, and the catalogue is
the authority if this table and it disagree.

## The credential

The key is a credential, referenced by id under its type:
`"credentials": { "openAiApi": "<credentialId>" }`. Create it once, with the
owner supplying the value into a body file that is never printed or committed:

```json kilasflow-request create-credential
{
  "name": "OpenAI production key",
  "type": "openAiApi",
  "fields": {
    "apiKey": "<the key, supplied by its owner>"
  },
  "allowedDomains": ["api.openai.com"]
}
```

```bash
kilasflow credential create --file openai.json --yes
kilasflow credential test <credentialId>
```

- `openAiApi` has an optional `url` field for a gateway; `openRouterApi` has only
  `apiKey`. A credential can only be sent to its `allowedDomains`, and an empty
  list means the type's own host (`api.openai.com`, `openrouter.ai`).
- `anthropicApi` holds `apiKey` and an optional `url` (default
  `https://api.anthropic.com`); the key is sent as `x-api-key` with
  `anthropic-version`, never as a bearer token. Its options keep n8n's names:
  `maxTokensToSample` (default 4096, as Anthropic requires a bound), `topK`,
  and `thinking` with `thinkingBudget`, where 0 asks for adaptive thinking.
  The newest Claude models refuse `temperature`, `topK` and `topP`, so leave
  them out for those.
- `azureOpenAiApi` holds `apiKey`, `resourceName`, `apiVersion` and an optional
  `endpoint`. Calls go to
  `https://<resourceName>.openai.azure.com/openai/deployments/<model>/chat/completions?api-version=<apiVersion>`
  with the key in the `api-key` header; the default scope is
  `*.openai.azure.com` and `*.cognitiveservices.azure.com`.
- `huggingFaceApi` holds `apiKey`, an access token allowed to call Inference
  Providers. The Hugging Face model calls
  `https://router.huggingface.co/v1/chat/completions` with it as a bearer
  token; `options.endpointUrl` points it at an OpenAI-compatible server of
  your own instead (a dedicated Inference Endpoint), whose host must then be
  in the credential's `allowedDomains`. The model must be a chat model some
  provider serves; `model:provider` picks the provider.
- `credential test` calls the provider with the stored key and answers pass or
  fail. It tests the credential, not the model name, the prompt or your quota.
- A node that names a credential of the wrong type is refused when the graph
  compiles, naming the types it accepts.

## A local or self-hosted model

A server that speaks the OpenAI chat-completions protocol (Ollama, LM Studio,
vLLM, a gateway) is a `kilasflow.chatModel`:

- Set `baseUrl` to the server's `/v1` address, for example
  `http://127.0.0.1:11434/v1`, and `model` to the name the server lists.
- It needs no credential. With none attached, the request carries no
  `Authorization` header, and the model list loads the same way. Attach an
  `httpBearerAuth` credential only for an endpoint that checks a token. The
  `kilasflow.embeddings` node follows the same rule, so an Ollama embeddings
  model (`baseUrl` `http://127.0.0.1:11434/v1`) runs with none too.
- The default egress policy refuses loopback and private addresses, so the
  operator grants exactly that endpoint in the server's configuration with
  `outbound.allowed_private_endpoints`, a list of `host:port` entries
  (`KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS` in the environment). The port
  is part of the grant and there are no wildcards. Never ask for
  `outbound.allow_private_networks`: it opens every private address to every
  workflow, and the policy is the thing that keeps a tenant's base URL away from
  the host's internals.
- A slow local model needs `options.timeout` raised (milliseconds); a value
  above the deployment's ceiling is refused rather than quietly lowered.
- List the models the server offers with `kilasflow node options`, passing the
  base URL the loader reads with `--param`: `kilasflow node options
  kilasflow.chatModel --property model --param
  baseUrl=http://127.0.0.1:11434/v1` answers the endpoint's own model list;
  add `--credential "$CREDENTIAL_ID"` for an endpoint that checks a token. The provider nodes need the same call with
  `--mode list` and their own address (`--param
  baseUrl=https://api.openai.com/v1` for `kilasflow.lmChatOpenAi`). A body kept
  in a file goes through `kilasflow api load-node-property-options`.

## Tuning

Everything under `options` is optional, and an option you do not add is not sent,
so the provider's own default applies.

- `reasoningEffort` (`none`, `low`, `medium`, `high`) sets how long a reasoning
  model may think. `none` turns thinking off, which makes a local thinking model
  many times faster.
- `temperature` lower is less random, and `0` is sent as zero rather than
  treated as unset. Change this or `topP`, not both.
- `maxTokens` caps one completion; `-1` leaves it to the model. `maxRetries`
  resends a rate-limited or failed request with backoff.
- The agent's own `maxIterations` bounds the model-and-tool rounds, and the
  output's `usage` shows what a run spent.

## When the model is the problem

- `credential test` fails: the key, the `url` or the allowed domains are wrong;
  fix the credential before the workflow.
- The run fails at the model node with a policy message about the address: the
  endpoint is not granted. Ask the operator for the `allowed_private_endpoints`
  entry; do not work around it.
- The agent answers without calling a tool the model should have called: the
  model may not support tool calls. A model that returns OpenAI-format
  `tool_calls` works; read the trace (`kilasflow exec get <executionId> --json`)
  to see whether any call was made.

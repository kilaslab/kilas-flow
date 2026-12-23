---
title: The epic acceptance capstone
description: Test a KilasFlow image against real Telegram, WAHA, a model and npm, and read the verdict.
sidebar:
  order: 7
---

The capstone is a test for maintainers. It checks what a stub cannot: that Telegram and WAHA
accept what KilasFlow sends, that the published image starts, and that the published SDK installs
in another project.

Pull requests run the same proofs against local stubs, with `make test-e2e`. The capstone runs by
hand and once a week.

## Run the rehearsal

The rehearsal tests a local image with Telegram, WAHA and the model emulated. It needs no account,
only Docker, Node, and `pnpm install` in `e2e/` and in `sdk/`:

```bash
make docker                        # build kilasflow:<describe> and kilasflow:latest
make test-e2e-capstone-rehearsal   # every proof, third parties emulated
```

## Run it for real

The real run pulls the published image, installs the published package and talks to the real
services. Put `cloudflared` on your `PATH` first. It gives each server a public HTTPS address and
needs no Cloudflare account.

```bash
export KILASFLOW_CAPSTONE_TELEGRAM_BOT_TOKEN=… KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID=…
export KILASFLOW_CAPSTONE_OPENROUTER_API_KEY=… KILASFLOW_CAPSTONE_MODEL=…
export KILASFLOW_CAPSTONE_WAHA_URL=… KILASFLOW_CAPSTONE_WAHA_API_KEY=…
export KILASFLOW_CAPSTONE_WAHA_SESSION_A=… KILASFLOW_CAPSTONE_WAHA_SESSION_B=…
KILASFLOW_CAPSTONE_IMAGE=ghcr.io/kilaslab/kilasflow:latest \
KILASFLOW_CAPSTONE_SDK_SPEC=@kilaslab/flow-sdk@latest \
  make test-e2e-capstone e2e-capstone-report
```

A proof without its credentials is skipped, and the report names the missing variables. To test
the real services before a release exists, set `KILASFLOW_CAPSTONE_IMAGE=kilasflow:latest`,
`KILASFLOW_CAPSTONE_PULL=0` and `KILASFLOW_CAPSTONE_SDK_SPEC=tarball`.

## What it proves

| Proof | What has to work |
| --- | --- |
| Image | The label, the version the server reports and the entry point agree |
| 1. Telegram and an AI agent | The bot's webhook is registered, the agent answers in the chat, and the webhook is gone afterwards |
| 2. WAHA for two tenants | The official chatting template is imported and activated, and each tenant gets its own `ping` and answers `pong` |
| 3. Data table on PostgreSQL | One is created, edited, written by a workflow and imported, and another tenant cannot read it |
| 4. Another project | A new project installs the SDK and uses the server |
| n8n import | The [test corpus](/guides/n8n-migration/) gives the same counts through the image's API |

Telegram does not let a bot write to itself, so the test sends the incoming message to the webhook
with the right secret. With `KILASFLOW_CAPSTONE_TELEGRAM_INBOUND=operator` it asks the chat for a
message and waits five minutes for you to write one.

The WAHA template has no licence, so the repository does not hold it. The run downloads it and
checks its SHA-256.

## Read the verdict

`make e2e-capstone-report` writes `report.json` and `report.md` in `e2e/capstone-results/`, and
sets the exit code:

| Outcome | Meaning | Exit code |
| --- | --- | ---: |
| `passed` | The proof ran and agreed | 0 |
| `skipped` | It could not be set up. The report says why and what to do. | 0 |
| `unavailable` | A service, the network or `cloudflared` did not work | 2 |
| `failed` | Something was wrong, or a proof left no record | 1 |

`make test-e2e-capstone` gives no verdict by itself, so always run the report after it.
`make e2e-capstone-scheduled` is the same report, but does not fail on `unavailable`.

The report holds no credentials, chat ids, session names, WhatsApp addresses or webhook addresses.

## Credentials

Only somebody with the right account can make these:

| Variable | What it is |
| --- | --- |
| `KILASFLOW_CAPSTONE_TELEGRAM_BOT_TOKEN` | A bot token from [@BotFather](https://t.me/BotFather) |
| `KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID` | The numeric id of a chat that has started the bot (`message.chat.id` in `getUpdates`) |
| `KILASFLOW_CAPSTONE_OPENROUTER_API_KEY` | An OpenRouter key, or one for `KILASFLOW_CAPSTONE_MODEL_BASE_URL` |
| `KILASFLOW_CAPSTONE_MODEL` | A model that key may call, such as `anthropic/claude-sonnet-4` |
| `KILASFLOW_CAPSTONE_WAHA_URL` | The address of a WAHA server |
| `KILASFLOW_CAPSTONE_WAHA_API_KEY` | That server's API key |
| `KILASFLOW_CAPSTONE_WAHA_SESSION_A` | A paired WhatsApp session on it |
| `KILASFLOW_CAPSTONE_WAHA_SESSION_B` | A second session, paired with another WhatsApp account |

- **Use a bot that does nothing else.** The test replaces its webhook and removes it afterwards. If
  the bot already delivers somewhere else, the proof is skipped.
- **The two WhatsApp accounts must be able to write to each other.** The test sends `ping` both
  ways and nothing else. It restarts the sessions, and restores their webhooks at the end. On the
  NOWEB engine, turn on the message store.
- A WAHA server on `localhost` or a private address works too.

## Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `KILASFLOW_CAPSTONE_IMAGE` | `ghcr.io/kilaslab/kilasflow:latest` | The image to test, with its tag |
| `KILASFLOW_CAPSTONE_PULL` | `1` | `0` uses a local image without pulling |
| `KILASFLOW_CAPSTONE_SDK_SPEC` | `@kilaslab/flow-sdk@latest` | The npm package to install. `tarball` packs `sdk/`. |
| `KILASFLOW_CAPSTONE_NPM_REGISTRY` | npm's own | Another registry for that package |
| `KILASFLOW_CAPSTONE_SIDES` | `real` | `emulated` runs proofs 1 and 2 without the real services |
| `KILASFLOW_CAPSTONE_TUNNEL` | `cloudflared` | The cloudflared program |
| `KILASFLOW_CAPSTONE_MODEL_BASE_URL` | `https://openrouter.ai/api/v1` | Another OpenAI-compatible provider |
| `KILASFLOW_CAPSTONE_TELEGRAM_INBOUND` | `signed` | `operator` waits for a person's message |
| `KILASFLOW_CAPSTONE_PG_IMAGE` | `pgvector/pgvector:pg17` | The PostgreSQL image |
| `KILASFLOW_CAPSTONE_CORPUS_STRICT` | unset | `1` fails when the import counts differ from the baseline |
| `KILASFLOW_CAPSTONE_KEEP` | unset | `1` keeps the containers of a failed run |
| `KILASFLOW_CAPSTONE_RUN_ID` | made for each run | The label on this run's containers and networks |

`KILASFLOW_CORPUS_DIR` names a copy of the test corpus outside `.corpus`.

## The weekly run

`.github/workflows/capstone.yml` runs every week, or when you start it. It has two jobs, and both
upload the report:

- **rehearsal** builds the image from the checkout. If it is red, the product or the test is broken.
- **published** tests the newest image and package, with the credentials that are set as repository
  secrets. If the image or the package does not exist, it fails with `artefact-missing`.

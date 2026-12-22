---
title: The epic acceptance capstone
description: The on-demand run of the four epic proofs against a real image and real third parties — what it proves, which credentials it needs, who can mint them, and how to read its verdict.
sidebar:
  order: 7
---

KilasFlow's definition of done for V2 is a scenario with four proofs: a Telegram
bot answering through an AI agent; the official WAHA chatting template imported,
activated, delivered to and replied from, for two tenants at once; a datastore
created, edited, workflow-written, n8n-imported and unreadable by a second
tenant; and an external application driving the product with no checkout of this
repository. All four must run with no Node.js process anywhere.

The capstone makes that scenario a command instead of a judgement call. It is
the second caller of the same proof bodies the per-PR suite runs — one
implementation, two arrangements, so the rarely-run one cannot rot.

- **The per-PR suite** (`e2e/tests/epic-acceptance.spec.ts`, `make test-e2e`)
  runs the proofs against a locally built binary and loopback stubs. It is
  hermetic, it runs on every pull request, and it is what catches a regression.
- **The capstone** (`e2e/capstone/`, `make test-e2e-capstone`) runs the same
  proofs against a docker image, real third-party services and the published
  npm package. It is on demand and on a schedule, never on a pull request.

A stub proves KilasFlow sends what it believes it should send. It cannot prove
that Telegram accepts `setWebhook` and delivers to the URL, that WAHA's HMAC is
computed over the bytes the trigger expects, that the published image's
distroless runtime has what it needs, or that `npm install @kilaslab/flow-sdk`
resolves in a project that is not this one. That is the capstone's job, and it
is why it is allowed to be slow, credential-hungry and occasionally unavailable.

## What it proves today

Every proof runs in two arrangements, chosen by `KILASFLOW_CAPSTONE_SIDES`:

- **real** (the default): the internet, the operator's credentials and a public
  HTTPS address per server from a [cloudflared](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/do-more-with-tunnels/trycloudflare/)
  quick tunnel.
- **emulated**: `e2e/fixtures/epic-emulators.ts` plays Telegram's Bot API, an
  OpenAI-compatible model provider and a WAHA server with two paired sessions,
  on the runner. The real-side code (`e2e/fixtures/epic-real.ts`) is the same
  in both: the emulated Bot API delivers a user's message to the webhook the
  trigger registered with the secret it was given, and the two emulated WAHA
  sessions message each other, each delivery HMAC-signed over the raw body.
  It needs no credential, so the scheduled rehearsal runs it every time.

| proof | rehearsal (local image, emulated) | real run |
| --- | --- | --- |
| artefacts — image identity | runs | runs: the pulled image's version label, health version and entrypoint agree |
| proof 1 — Telegram through an AI agent | runs | runs with the Telegram and model credentials; skips with the missing names otherwise |
| proof 2 — WAHA chatting template, two tenants | runs | runs with the WAHA credentials; skips with the missing names otherwise |
| proof 3 — datastore on PostgreSQL | runs | runs: full lifecycle and cross-tenant refusal |
| proof 4 — external consumer | runs against a packed tarball | installs the published npm package (`KILASFLOW_CAPSTONE_SDK_SPEC`) |
| corpus fidelity | runs | runs: the per-PR fidelity counts re-measured through the image's own API |

What each real proof shows that a stub cannot:

- **Telegram.** Activation registers the webhook at the real Bot API on the
  tunnel's address, and `getWebhookInfo` is read back from Telegram itself; the
  agent answers through the real model; `sendMessage`'s answer (the Bot API's
  own, with a real `message_id` in the configured chat) is the reply proof; and
  after deactivation Telegram reports no webhook. By default the inbound message
  is posted through the tunnel with the registered secret, because a bot cannot
  message itself — the record lists that as a gap. With
  `KILASFLOW_CAPSTONE_TELEGRAM_INBOUND=operator` the run instead asks the chat
  for a message and waits five minutes for a person to write to the bot, which
  proves Telegram's own delivery leg too.
- **WAHA.** Each tenant's trigger installs its own webhook in its own session
  (`autoRegister`), which is read back from WAHA's session config with the HMAC
  key; session A writes `ping` to session B and B to A, so each tenant's
  delivery is WAHA's own and signed by WAHA; each tenant's `pong` is read back
  from WAHA's chat history; and deactivation removes each webhook from WAHA.
  A forged signature is refused on the public path.
- **The template.** The WAHA templates repository declares no licence, so the
  chatting template is never committed. The run reads it from a materialised
  corpus when there is one and otherwise fetches it at the commit
  `internal/interop/n8n/corpus/MANIFEST.json` pins; either way its sha256 must
  equal the manifest's.

The published job tests the newest release: the image at
`ghcr.io/kilaslab/kilasflow:latest` and `@kilaslab/flow-sdk@latest` on npm. It
proves the artefacts check, proof 3, proof 4 and corpus fidelity against them,
and did so first for `v0.1.0` with SDK `0.1.0`. Proofs 1 and 2 need the
credentials below; until they are set, the report says which variables are
missing rather than passing quietly. A release tag moves the published job onto
the newer image and package with no change here.

## Running it

The rehearsal needs Docker, Node and the `e2e/` dependencies (`pnpm install` in
`e2e/` and in `sdk/`), and nothing else:

```bash
make docker                        # build kilasflow:<describe> and kilasflow:latest
make test-e2e-capstone-rehearsal   # every proof, third parties emulated
```

which is shorthand for:

```bash
KILASFLOW_CAPSTONE_SIDES=emulated \
KILASFLOW_CAPSTONE_IMAGE=kilasflow:latest \
KILASFLOW_CAPSTONE_PULL=0 \
KILASFLOW_CAPSTONE_SDK_SPEC=tarball \
  make test-e2e-capstone e2e-capstone-report
```

The image host starts its own PostgreSQL container
(`pgvector/pgvector:pg17`), mints a fresh database per proof, and removes every
container it created on the way out — each one carries
`kilasflow.capstone.run=<run id>`, so cleanup is a label query and an unrelated
container on the same machine is never touched.

The real run pulls the published image, installs the published package and
talks to the real services. Put `cloudflared` on `PATH` first (Cloudflare's
packages, or `brew install cloudflared`); quick tunnels need no Cloudflare
account:

```bash
export KILASFLOW_CAPSTONE_TELEGRAM_BOT_TOKEN=… KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID=…
export KILASFLOW_CAPSTONE_OPENROUTER_API_KEY=… KILASFLOW_CAPSTONE_MODEL=…
export KILASFLOW_CAPSTONE_WAHA_URL=… KILASFLOW_CAPSTONE_WAHA_API_KEY=…
export KILASFLOW_CAPSTONE_WAHA_SESSION_A=… KILASFLOW_CAPSTONE_WAHA_SESSION_B=…
KILASFLOW_CAPSTONE_IMAGE=ghcr.io/kilaslab/kilasflow:latest \
KILASFLOW_CAPSTONE_SDK_SPEC=@kilaslab/flow-sdk@latest \
  make test-e2e-capstone e2e-capstone-report
```

Any subset works: a proof whose credentials are absent reports `skipped` with
the missing names, and the rest still run. A real run before the release exists
can point at a local image (`KILASFLOW_CAPSTONE_IMAGE=kilasflow:latest
KILASFLOW_CAPSTONE_PULL=0 KILASFLOW_CAPSTONE_SDK_SPEC=tarball`) to prove the
real Telegram and WAHA legs on their own.

`make test-e2e-capstone` deliberately ends with no verdict of its own — it
carries a leading `-` — because Playwright's "skipped" is how the capstone
records an explained non-run. `make e2e-capstone-report` is the verdict, and
`make e2e-capstone-scheduled` is the same verdict with an unavailable third
party not counted as a failure.

The image is named in one place. `KILASFLOW_CAPSTONE_IMAGE` is the whole
coordinate, so a run against a released version names it exactly —
`KILASFLOW_CAPSTONE_IMAGE=ghcr.io/kilaslab/kilasflow:v1.2.3` — and nothing
derives an image tag from the working tree, because
`scripts/docker-tags.sh` never publishes one.

## The credential set

Each row is one thing no agent and no repository can mint: somebody with the
right account has to. The **owner** column is who can produce it, and the
capstone's configuration is the only place these names are read.

| variable | what it is | owner | proves |
| --- | --- | --- | --- |
| `KILASFLOW_CAPSTONE_TELEGRAM_BOT_TOKEN` | a bot token from [@BotFather](https://t.me/BotFather), in `123456:AA…` form | project owner | a real `setWebhook`/`deleteWebhook` and a real message delivery |
| `KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID` | the chat that has started that bot; the reply has to arrive somewhere the run can see it | project owner | the bot answers the operator's own chat |
| `KILASFLOW_CAPSTONE_OPENROUTER_API_KEY` | the OpenRouter key from the roadmap's open items | project owner | the AI agent answers through a hosted model, not only a local one |
| `KILASFLOW_CAPSTONE_MODEL` | the model id that key may call, e.g. `anthropic/claude-sonnet-4` | project owner | the agent's answer is attributable to a named model |
| `KILASFLOW_CAPSTONE_WAHA_URL` | base URL of a **real WAHA server** the operator hosts | project owner | the official chatting template talks to a real WAHA, not a stub |
| `KILASFLOW_CAPSTONE_WAHA_API_KEY` | that server's API key | project owner | activation and the send call are accepted |
| `KILASFLOW_CAPSTONE_WAHA_SESSION_A` | a **paired** WhatsApp session name on that server | project owner | tenant A's trigger receives a real webhook |
| `KILASFLOW_CAPSTONE_WAHA_SESSION_B` | a second, independently paired session | project owner | two tenants are active at once without crossing deliveries |
| npm publish access for `@kilaslab/flow-sdk` | an npm account with publish rights to the `@kilaslab` scope, wired into the release workflow as `NPM_TOKEN` | project owner | `npm install @kilaslab/flow-sdk` resolves outside this repository |
| a published image in `ghcr.io/kilaslab/kilasflow` | the release workflow's `v*` path, no extra credential | release pipeline | proofs run against the shipped artefact, not a local build |

Notes that shape the real proofs:

- `setWebhook` requires a publicly reachable HTTPS URL, so each server under
  test gets its own cloudflared quick tunnel to the loopback port the image
  publishes — the tunnel walkthrough in
  [Webhooks](/concepts/webhooks/#receiving-telegram-updates-on-a-laptop) is the
  approach, automated. The run waits until the tunnel's hostname resolves,
  because Telegram refuses a host it cannot resolve.
- Use a bot that serves nothing else: the proof replaces its webhook. If the bot
  already delivers somewhere other than an earlier run's quick tunnel, the proof
  refuses (`skipped`, with the fix) instead of taking it over; an earlier run's
  stale webhook is cleared, and the run removes its own on the way out, so a
  crash never leaves the bot pointed at a dead tunnel.
  `KILASFLOW_CAPSTONE_TELEGRAM_CHAT_ID` is the numeric chat id (`message.chat.id`
  in `getUpdates`).
- The two WAHA sessions must be different WhatsApp accounts that can message
  each other. The proof writes `ping` from each to the other and the official
  template answers `pong`; nothing else is sent. Registering a webhook restarts
  a WAHA session, so the proof waits (up to two minutes) for both to report
  `WORKING` before it writes. Each `pong` is read back from
  `GET /api/{session}/chats/{chatId}/messages`, which on the NOWEB engine needs
  its message store enabled. Each session's webhook list is restored on the way
  out.
- The server under test runs in a container, so it is the container that must
  reach the WAHA server: a `localhost` or `127.0.0.1` address is handed to the
  server as `host.docker.internal`, and a private address is admitted as a
  private endpoint.
- A real WAHA server delivers `session.status` and `message.ack` events as
  well as messages, which is why the suite waits for an execution whose trigger
  output matches the message it sent rather than for any new execution.

Nothing in the report ever carries a secret: every record (its evidence
included) and both rendered reports pass through a redaction step that strips
the configured values, the Telegram chat id, the WAHA session names, WhatsApp
addresses, bearer values a service echoes, and the webhook routes (a capability
in their own right) before a byte is written or printed.

## Configuration

| variable | default | meaning |
| --- | --- | --- |
| `KILASFLOW_CAPSTONE_IMAGE` | `ghcr.io/kilaslab/kilasflow:latest` | the image under test. It is the whole coordinate, so pinning a release is `KILASFLOW_CAPSTONE_IMAGE=ghcr.io/kilaslab/kilasflow:v1.2.3`; a rehearsal passes the local tag |
| `KILASFLOW_CAPSTONE_PULL` | `1` | `0` uses a local image without pulling — the rehearsal path |
| `KILASFLOW_CAPSTONE_SDK_SPEC` | `@kilaslab/flow-sdk@latest` | the npm spec proof 4 installs; `tarball` packs `sdk/` instead |
| `KILASFLOW_CAPSTONE_NPM_REGISTRY` | npm's default | a private registry for the SDK install |
| `KILASFLOW_CAPSTONE_PG_IMAGE` | `pgvector/pgvector:pg17` | the PostgreSQL image proof 3 runs against |
| `KILASFLOW_CAPSTONE_KEEP` | unset | `1` leaves a failed run's containers in place for inspection; the teardown then says how to remove them |
| `KILASFLOW_CAPSTONE_RUN_ID` | minted per run | the label every container and network of this run carries |
| `KILASFLOW_CAPSTONE_CORPUS_STRICT` | unset | `1` fails the corpus proof on any drift from the scored baseline instead of reporting it |
| `KILASFLOW_CAPSTONE_SIDES` | `real` | `emulated` runs proofs 1 and 2 against `e2e/fixtures/epic-emulators.ts` instead of the real services — the rehearsal path |
| `KILASFLOW_CAPSTONE_TUNNEL` | `cloudflared` | the cloudflared binary that opens each server's public HTTPS address in a real run |
| `KILASFLOW_CAPSTONE_MODEL_BASE_URL` | `https://openrouter.ai/api/v1` | the OpenAI-compatible base URL `KILASFLOW_CAPSTONE_OPENROUTER_API_KEY` belongs to, for another provider |
| `KILASFLOW_CAPSTONE_TELEGRAM_INBOUND` | `signed` | `operator` makes the Telegram proof ask the chat for a message and wait five minutes for a person to write to the bot, proving Telegram's own delivery |
| `KILASFLOW_CAPSTONE_*` credentials | unset | the credentials table above |

Two variables shared with the rest of the suite come from the repository rather
than from the capstone: `KILASFLOW_CORPUS_DIR` points the corpus measurement at
a materialised corpus outside `.corpus`, and `GITHUB_STEP_SUMMARY` makes the
scheduled run append its report to the run's summary page.

## Reading the verdict

Every proof writes its own record to `e2e/capstone-results/records/`, and
`make e2e-capstone-report` is the only thing that aggregates them into
`report.json` and `report.md`. There are four outcomes, and the difference
between the second and the third is the point of the whole design:

| outcome | means | exit code |
| --- | --- | --- |
| `passed` | the proof ran and agreed | — |
| `skipped` | it could not be configured; the report carries the reason and the recovery command | — |
| `unavailable` | a third party or the network was down — an outage, not a regression | **2** |
| `failed` | an assertion disagreed — this is the signal the suite exists for | **1** |

Exit `0` means every proof passed or explained itself. A record that is missing
entirely counts as a failure, because a test that crashed before writing one
must not read as silence.

`make e2e-capstone-scheduled` is the same verdict with one difference: exit `2`
does not fail the run. A schedule that goes red because somebody else's API was
down trains its readers to ignore red, which is worse than no schedule at all.
An assertion failure still fails in both modes.

## The schedule

`.github/workflows/capstone.yml` runs weekly and on `workflow_dispatch`, never
on a pull request, in two jobs:

- **rehearsal** builds the image from the checkout and runs every proof with
  the third parties emulated. It needs no secret, so its verdict is strict: red
  means a regression in the product or the suite.
- **published** pulls the published image and installs the published package,
  and runs the real sides for whichever of the secrets above are set on the
  repository (installing cloudflared from Cloudflare's signed apt repository
  only when one is). If the image or the package it is told to test does not
  exist, its verdict is `failed` with cause `artefact-missing`, naming the tag
  that publishes it; an outage of a third party is reported, not failed.

Both upload the report (`report.md`, `report.json` and every record) as a run
artifact. A dispatch can pick one job, the image, the package spec and the
Telegram inbound mode. When credentials are configured but cloudflared cannot
be run, the real proofs report `unavailable` rather than `skipped`, so a broken
tunnel install never turns them quietly green.

## Where the numbers come from

The corpus half of the report re-measures the per-PR fidelity counts
(`internal/interop/n8n/corpus/baseline.json`) through the image's public API —
import, activate, run — where the Go scorer measures the same fixtures through
`n8n.Import`, `workflow.Compile` and the engine. Different paths over the same
corpus, so a disagreement is a finding rather than something to tune away. The
fixtures run with closed egress: a workflow that wants an outbound side is
recorded as *blocked*, which is the tier being measured, not as a failure.

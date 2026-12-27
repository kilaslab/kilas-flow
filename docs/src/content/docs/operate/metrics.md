---
title: Metrics
description: Watch the queue, the workers and failing runs with Prometheus.
sidebar:
  order: 3.5
---

KilasFlow can publish figures for Prometheus: what is running, what is waiting and what fails.
Turn them on in `config.yaml`, or with `KILASFLOW_METRICS_ENABLED=true` and the other
[variables](/operate/configuration-reference/#metrics):

```yaml
metrics:
  enabled: true
  host: 127.0.0.1   # the default
  port: 9090
  tenant_label: off # off | on | top
  top_tenants: 10   # only read when tenant_label is top
```

Then point Prometheus at `http://<host>:9090/`. Every process has an endpoint of its own,
workers included, so scrape each one.

:::caution[Keep this address private]
The endpoint has no password. It shows how busy the server is and, with a tenant label, which
customers are the busiest. Keep it on loopback, or on an internal address behind a firewall. It
never listens on the address of the public API.
:::

## Series

| Series | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `kilasflow_executions_started_total` | counter | `trigger` | Runs that started |
| `kilasflow_executions_finished_total` | counter | `trigger`, `status` | Runs that ended as `succeeded`, `failed` or `cancelled` |
| `kilasflow_execution_claim_seconds` | histogram | `trigger` | Time a run waited for a worker. Runs that never queue, such as those of a *Fast* [API endpoint](/concepts/api-endpoints/#durable-or-fast), are not in it. |
| `kilasflow_node_run_seconds` | histogram | `node_type` | Time one node took. Look here for the slow step. |
| `kilasflow_webhook_requests_total` | counter | `outcome` | Webhook requests that were `accepted`, `filtered` by the trigger's own filter, or `refused` (unknown address, failed authentication, too large, or not queued) |
| `kilasflow_execution_queue_depth` | gauge | none | Runs waiting for a worker, on the whole server. Missing when the database cannot be read. |
| `kilasflow_executions_running` | gauge | none | Runs in progress in this process. *Fast* endpoint runs and runs that wait for another service count too, so it can pass the capacity. |
| `kilasflow_execution_worker_capacity` | gauge | none | `execution.max_concurrent` of this process |
| `kilasflow_tenant_executions_queued` | gauge | `tenant` | Runs waiting, for each tenant |
| `kilasflow_tenant_executions_in_progress` | gauge | `tenant` | Runs in progress for each tenant, across every process. `limits.maxConcurrentExecutions` limits this number. |
| `kilasflow_event_streams_open` | gauge | none | [Live update](/guides/live-updates/) connections open in this process |
| `kilasflow_event_stream_capacity` | gauge | none | `webhook.max_streams` of this process |
| `kilasflow_tenant_event_streams_open` | gauge | `tenant` | Those connections for each tenant, in this process |
| `kilasflow_event_streams_refused_total` | counter | `reason` | Connections turned away: `tenant_full`, `server_full`, or `disconnected` when this process can't hear the others |
| `kilasflow_event_streams_closed_total` | counter | `reason` | Connections the server ended early: `slow` for a page that stopped reading, or `disconnected` |
| `kilasflow_event_stream_events_total` | counter | none | Events that *Send Event* nodes sent, counted in the process that ran them |

Add up `kilasflow_executions_running`, the event streams, the capacities, the counters and the histograms across
processes. The queue depth and the two `kilasflow_tenant_executions_*` gauges come from the database, so every
process reports the same.

Minor releases can add series and label values. Let your scraper ignore the ones it doesn't know.

## The tenant label

`metrics.tenant_label` adds a `tenant` label to every counter and histogram, and turns on the
`kilasflow_tenant_*` gauges. Every tenant adds to the number of series, so choose by how many you
have:

| Value | Result |
| --- | --- |
| `off` (default) | No label, and no tenant gauges |
| `on` | One label for each tenant. For a small, known number. |
| `top` | A label for the `top_tenants` busiest tenants, and `tenant="other"` for the rest together |

A webhook request to an unknown address has an empty `tenant`.

## Example alerts

The queue grows while the workers are full. Add workers or raise `execution.max_concurrent`:

```promql
# The queue has been deeper than 50 for five minutes and the workers are the reason.
kilasflow_execution_queue_depth > 50
  and on() (sum by (instance) (kilasflow_executions_running) / sum by (instance) (kilasflow_execution_worker_capacity) > 0.9)
```

Runs fail, by trigger:

```promql
# More than 5% of runs have failed for ten minutes.
sum by (trigger) (rate(kilasflow_executions_finished_total{status="failed"}[10m]))
  / sum by (trigger) (rate(kilasflow_executions_finished_total[10m])) > 0.05
```

Webhook callers are turned away:

```promql
# Refusals are the majority of what the surface answers.
sum by (instance) (rate(kilasflow_webhook_requests_total{outcome="refused"}[5m]))
  / sum by (instance) (rate(kilasflow_webhook_requests_total[5m])) > 0.5
```

Live update connections run out, for a tenant or for the server:

```promql
sum by (instance, reason) (rate(kilasflow_event_streams_refused_total[5m])) > 0
```

Runs wait too long for a worker:

```promql
# Half of claims wait longer than five seconds.
histogram_quantile(0.5, sum by (le) (rate(kilasflow_execution_claim_seconds_bucket[10m]))) > 5
```

One tenant's queue grows, for example at its limit of runs at once. This needs the tenant label:

```promql
# A tenant has more than 100 runs waiting (pair with `for: 10m` in the rule).
max by (tenant) (kilasflow_tenant_executions_queued) > 100
```

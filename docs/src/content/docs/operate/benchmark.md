---
title: Engine benchmark
description: How long KilasFlow and n8n take to answer one request, measured on a laptop in September 2026.
---

This benchmark times one webhook request at a time on KilasFlow and on n8n. For runs per
second, memory and a newer n8n, read [Compared with n8n](/operate/capacity/).

## Latest results

<!-- bench:table:start -->
| workflow | KilasFlow p50 (ms) | n8n p50 (ms) | ratio n8n/KilasFlow | 95% CI | verdict |
| --- | ---: | ---: | ---: | --- | --- |
| Webhook → Set → Respond | 3.79 | 40.63 | 10.6109 | [9.1189, 12.0013] | n8n slower than KilasFlow |
| IF branch fan-out | 3.99 | 51.9 | 13.5376 | [10.4076, 16.4273] | inconclusive (n8n variance bound failed (robustCv 0.4087 > 0.3 and MAD 14.89ms > 0.5ms)) |
| Paginated loop (100 items, batch 10) | 30.24 | 65.44 | 2.2324 | [1.6076, 2.8952] | inconclusive (n8n variance bound failed (robustCv 0.5487 > 0.3 and MAD 25.005ms > 0.5ms; drift 0.3028 > 0.2)) |
| HTTP → Merge → shaping | 8.37 | 61.43 | 7.4162 | [6.6271, 9.5186] | inconclusive (n8n variance bound failed (robustCv 0.3172 > 0.3 and MAD 13.345ms > 0.5ms; drift 0.2538 > 0.2)) |
| AI-agent tool-loop (local Ollama) | 7079.08 | 7057.12 | 1.0038 | [0.9825, 1.0235] | no meaningful difference |

KilasFlow 580815b-dirty (580815b7ab605d471b2846bcb8e29fd0cb4d0122), n8n 2.33.7, 30 runs per engine after 5 discarded warm-ups, 2026-09-20T12:01:21.004Z.

#### Supplementary row — divergent by design, not part of the identical-work claim

| workflow | KilasFlow p50 (ms) | n8n p50 (ms) | note |
| --- | ---: | ---: | --- |
| Code node (Go/WASM vs JS) | 73.59 | 102.23 | inconclusive (n8n variance bound failed (robustCv 0.8331 > 0.3 and MAD 58.675ms > 0.5ms; drift 0.465 > 0.2)) |
<!-- bench:table:end -->

**Use only the first row and the AI-agent row.** The laptop was busy with other work, and the
rows marked `inconclusive` varied more than the limits set before the first run. The load
average was 31.95 at the start and 36.82 at the end, where the method asks for 2 or less.
Nobody has repeated it on a quiet machine yet.

Two attempts ran. The table shows the later one, and the raw files of both are in
`e2e/benchmark/`: `bench-2026-09-20T11-37-55.json` and `bench-2026-09-20T12-01-21.json`. Do not
compare with the `bench-2026-09-06*.json` files there, which used an older method.

## What was timed

The time from sending the request to receiving the last byte of the answer, measured the same
way for both. Every call to another service goes to one local stub, so the internet has no part
in it.

- Each workflow ran 30 times on each product, after 5 warm-up runs. The order was KilasFlow,
  n8n, n8n, KilasFlow.
- The limits on variance, the ratio band and the load threshold were fixed before the first n8n
  figure existed.
- KilasFlow against itself, through the same procedure, gave a ratio of `1.0928` with a 95%
  interval of `[0.9973, 1.1737]`. A smaller difference than that says nothing on this machine.
- With 30 runs, the p95 is close to the second-highest sample. The 95% interval is a bootstrap
  and assumes that the machine did not drift.

## What is not alike

- KilasFlow ran directly on macOS, and n8n in a Linux container behind Docker's port proxy. A
  request that does nothing took `0.79 ms` on KilasFlow and `1.19 ms` on n8n. The stub took
  `0.62 ms` from the host and `3.17 ms` from the container.
- The peak memory in the raw files compares one process with a container, so don't use it.
- The Code node row compares KilasFlow's Go Code node with JavaScript on n8n, which is not the
  same work. The other page compares JavaScript with JavaScript.
- KilasFlow checks every outbound address, finds the tenant and redacts the payload on each
  request. n8n does none of this by default in that version.
- n8n runs the branches of a fan-out one after the other.
- The agent row used the same local model on both, over two different protocols. One KilasFlow
  request was repeated because the model answered without calling the tool.
- The Respond node in the measured build was slow with 100 items. `main` has fixed that, so the
  loop row would come out differently today.

Not measured: queue mode, PostgreSQL, many requests at once, cold start, many tenants, the
editor, and nodes that need an account.

## The machine

| | |
| --- | --- |
| Machine | Mac16,13 (Apple M4), 10 CPUs, 24 GiB, macOS 26.5, on AC power |
| KilasFlow | Commit `580815b7ab605d471b2846bcb8e29fd0cb4d0122` |
| n8n | 2.33.7, `docker.n8n.io/n8nio/n8n:2.33.7@sha256:3989d9b8ebb77b4ee8f604519eb73e44f4384bfaa689526e0104eed79a237d30`, `arm64` |
| Docker | OrbStack 29.4.0, with 10 CPUs and 12 GiB, on the same processor |
| Model | Ollama 0.34.2 with `gemma4:12b-mlx` |

## Run it yourself

You need Docker, Node, Ollama and an idle machine on AC power. It takes ten to fifteen minutes:

```bash
ollama pull gemma4:12b-mlx
make bench-test      # tests the method: no engine, no Docker
make bench-compare   # the benchmark itself
```

It starts an n8n container of its own on `127.0.0.1` and removes it afterwards. The result goes
to `e2e/benchmark/bench-<timestamp>.json` and `e2e/benchmark/SUMMARY.md`. Without Docker only
KilasFlow is measured, and the summary says `PRELIMINARY`.

| Variable | Default | Meaning |
| --- | --- | --- |
| `BENCH_RUNS` | `30` | Timed runs for each product and workflow, at least 30 |
| `BENCH_WARMUP` | `5` | Runs before the timing starts |
| `BENCH_SMOKE` | unset | `1` makes a short check that writes nothing into the repository |
| `BENCH_N8N` | `managed` | `external` uses your own n8n (`N8N_URL`, `N8N_EMAIL`, `N8N_PASSWORD`), `off` leaves n8n out |
| `BENCH_SKIP_AGENT` | unset | `1` skips the row with the model |
| `BENCH_CONTROL` | unset | `aa` compares KilasFlow with itself |
| `BENCH_CONTROL_FILE` | unset | Adds the result of that control to the main run |
| `BENCH_BIND_HOST` | `127.0.0.1` | Where the stub listens. The [README](https://github.com/kilaslab/kilas-flow/blob/main/e2e/benchmark/README.md) says when to change it |
| `N8N_IMAGE` | the version above | Another n8n image |

To put a new result in the table above, run
`node e2e/benchmark/summarise.mjs <raw> --docs docs/src/content/docs/operate/benchmark.md`.

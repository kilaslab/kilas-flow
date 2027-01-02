---
title: Python code
description: Write Python in a workflow step, as an experiment. How to switch it on, what the code can use, and what is missing.
---

The **Code (Python)** node (`kilasflow.pyCode`) runs Python that you write, with Python's
standard library.

:::caution[Experiment]
Python is off until you switch it on. Nobody independent has reviewed its security yet, so
switch it on only where you trust everyone who can edit workflows. What it can do may still
change. For a step you depend on, [JavaScript](/guides/code-javascript/) is the safer choice.
:::

This code groups orders by customer:

```python
from collections import defaultdict

totals = defaultdict(float)
for item in _items:
    totals[item["json"]["customer"]] += item["json"]["amount"]

return [{"json": {"customer": name, "total": total}} for name, total in totals.items()]
```

![The settings of a Code (Python) node with that code in it](../../../assets/guides/node-code-python-light.webp)

To work on one item at a time, set **Mode** to *Run once for each item* and return one
item:

```python
return {"json": {**_item["json"], "tax": round(_item["json"]["amount"] * 0.11)}}
```

## Switch it on

Set one key and restart the server:

```yaml
code:
  python_enabled: true # or KILASFLOW_CODE_PYTHON_ENABLED=true
```

- **It is for your own workspace.** No other tenant has the node, and neither has an
  [embed session](/guides/embed-sessions/). No setting changes that.
- **It needs a kernel that can confine it.** That is Linux on amd64 or arm64 with Landlock,
  where the server may create user, PID, network and IPC namespaces. Docker's default seccomp
  profile refuses those: in a container, use a profile that allows `clone` with
  `CLONE_NEWUSER`.
- **If the kernel can't, the server starts without Python.** The log and the node say why. It
  never runs Python less confined.

While it is off, it takes no memory and no time at the start. On or off, the interpreter is
part of the image, and about 14 MB of its download.

## What the code gets and returns

Your code is the body of a function.

| Mode | It reads the input from | It returns |
| --- | --- | --- |
| Run once for all items, the default | `_items` | A list of items, one item, or `None` for no items |
| Run once for each item | `_item` | One item, or `None` to drop it |

An item is a dict, `{"json": {…}}`, and a field is `_item["json"]["name"]`. If you return a
plain dict, it becomes the item's `json`. An item you change and return keeps its [link to the
item it came from](/concepts/items-and-lineage/).

What `print()` writes is in the **Console** tab of the node in the run.

![A run with the Python node selected and its Console tab open, which shows what the code printed](../../../assets/guides/python-run-light.webp)

An uncaught exception fails the node, with its message and line. With **On error** set to
continue, it becomes an item, as in the [JavaScript
node](/guides/code-javascript/#when-the-code-fails).

## What is missing

- **Packages from pip**, such as pandas, numpy and requests. An import from n8n and the editor
  say so before the workflow runs.
- **The network.** Put an HTTP Request node before or after.
- **Files.** An item's `binary` has each file's name and type, not its bytes.
- **Threads, processes and `asyncio`.**
- **These modules:** `zlib`, `gzip`, `bz2`, `lzma`, `ssl`, `sqlite3`, `ctypes`, and the ones for
  terminals and windows.
- **The rest of n8n's names.** Code gets its items and nothing of other nodes, the workflow or
  variables, as in n8n's own Python. Of n8n's older names, `_input`, `_json` and
  `item.json.name` work.

It is CPython 3.14.6, built into the server, without the security fixes of later 3.14
releases. The version changes when the [library](https://github.com/goccy/go-python) we build
on has a newer one.

Most code takes about as long as the same code in the JavaScript node. Long loops over numbers
take several times as long.

## Limits

| Limit | Default | Key |
| --- | --- | --- |
| Running time | 10 s | `code.python_timeout` (at most 5 m) |
| Memory for the code | 512 MiB, or half the container's memory where that is less | `code.python_memory_mb` |
| Scripts at once. The next one waits. | one per CPU, and one per 128 MiB of the container's memory | `code.python_max_concurrent` |

The limits on input, returned items and console output are those of the [JavaScript
node](/guides/code-javascript/#limits-and-configuration). Each script at work has a worker
process of its own. An idle one takes about 20 MiB and ends after five minutes.

[Safety boundaries](/concepts/safety-boundaries/#workers-of-python) says what confines a worker.

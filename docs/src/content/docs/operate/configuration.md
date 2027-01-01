---
title: Configuration
description: Change KilasFlow's settings with environment variables or a file.
sidebar:
  order: 2
---

Every setting has a default, so KilasFlow runs without any configuration. Change one
with an environment variable, or in `config.yaml`:

```sh
KILASFLOW_EXECUTION_MAX_CONCURRENT=20
```

```yaml title="config.yaml"
execution:
  max_concurrent: 20
```

The [settings reference](/operate/configuration-reference/) lists every setting with its
default and its variable.

Set `KILASFLOW_ENCRYPTION_KEY` before you store a credential. Without it, workflows run
but nobody can save a password or an API key.

## Which value wins

1. An environment variable that starts with `KILASFLOW_`.
2. The YAML file. That is `config.yaml`, or the file you name with `--config`. The server
   refuses to start if a file you name does not exist.
3. The default.

To start a file, copy `config.example.yaml` to `config.yaml` and change values there.

## Variable names

The name is `KILASFLOW_<SECTION>_<KEY>` in capitals. The first underscore after the
prefix ends the section, and the others belong to the key:

| Setting | Variable |
| --- | --- |
| `server.port` | `KILASFLOW_SERVER_PORT` |
| `server.read_header_timeout` | `KILASFLOW_SERVER_READ_HEADER_TIMEOUT` |
| `database.max_open_conns` | `KILASFLOW_DATABASE_MAX_OPEN_CONNS` |

Separate the items of a list with commas:

```sh
KILASFLOW_OUTBOUND_ALLOWED_HOSTS=api.example.com,*.example.org
```

A name that matches no setting is ignored, and the log warns about it when the server
starts. If it looks like a typing mistake, the warning suggests the nearest setting.

## Variables in workflows

An expression reads `$env.NAME` from the variable `KILASFLOW_WORKFLOW_ENV_NAME`, and
from no other. A workflow therefore cannot read the database address, the encryption key
or any other secret of the server. Every tenant's workflows can read what you put under
that prefix.

## Keys you may need

These come from the environment and never from the file. Make each one with
`openssl rand -base64 32`.

| Variable | Without it |
| --- | --- |
| `KILASFLOW_ENCRYPTION_KEY` | The server starts with a warning, and credentials cannot be saved or read. |
| `KILASFLOW_EMBED_SIGNING_KEY` | The server starts with a warning, and the editor cannot be embedded. Embedding also needs an entry in `embed.allowed_origins`. |
| `KILASFLOW_NOTIFICATIONS_SIGNING_KEY` | No [notifications](/operate/notifications/) are sent. |
| `KILASFLOW_AUTH_SIGNING_KEY` | Nothing is missing. The server derives the key for dashboard sessions itself. A malformed value stops it from starting. |

:::caution[Never replace the encryption key in one step]
The credentials you stored with the old one could not be read any more. Follow [Key
rotation](/operate/key-rotation/).

If the old key is lost, open each credential and enter all of its secrets again, or connect
it again where it signs in with an account. It keeps its id, so workflows go on with it.
:::

## SQLite credentials

Workflows can open SQLite files below `sql.sqlite_root` (`./data/sqlite`), where each
tenant has a directory of its own. Set `KILASFLOW_SQL_SQLITE_ROOT=""` to switch SQLite
credentials off. `sql.sqlite_unconfined: true` lets every tenant name any file that the
server can open, so use it only on a server with one tenant. See
[Credentials](/concepts/credentials/#sqlite-files).

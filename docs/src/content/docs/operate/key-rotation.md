---
title: Key rotation
description: Replace the key that protects stored credentials without losing them.
sidebar:
  order: 5
---

KilasFlow encrypts every stored credential with `KILASFLOW_ENCRYPTION_KEY`, and the secrets that
other services gave to your triggers.

:::caution[Never replace the key in one step]
A server that has only the new key cannot open anything that the old one encrypted. Nobody can
recover a credential whose key is gone. Keep the old key until step 5 is done, and for as long as
you keep backups from before the rotation: they open with nothing else.
:::

## With one process

1. Back up the database.
2. Make the new key: `openssl rand -base64 32`.
3. Restart the server with both keys:

   ```sh
   KILASFLOW_ENCRYPTION_KEY="<new key>"
   KILASFLOW_ENCRYPTION_KEY_SECONDARY="<old key>"
   ```

4. Encrypt everything again with the new key. Use the server's own configuration and
   environment, so in a container run the server's image with this flag:

   ```sh
   kilasflow -reseal-credentials
   ```

   If your server starts with `-config`, add the same `-config` here.

   It has to report `unopenable=0` on both lines.
5. Run it once more. It has to report `resealed=0`.
6. Remove `KILASFLOW_ENCRYPTION_KEY_SECONDARY` and restart.

The server can keep running during steps 4 and 5.

## With several processes

Processes restart one after the other, so each has to open what any other saves:

1. Restart all with **primary = old key, secondary = new key**. Without this step, a process that
   still has only the old key cannot read what a restarted one saves.
2. Restart all with **primary = new key, secondary = old key**.
3. Run `kilasflow -reseal-credentials` once with the configuration of step 2, until it reports
   `unopenable=0` and then `resealed=0`.
4. Restart all without the secondary key.

## What people notice

- Somebody who is in the middle of a Google or OAuth2 **Connect** has to press it again. Stored
  tokens keep working.
- Everybody signs in to the dashboard again, unless `KILASFLOW_AUTH_SIGNING_KEY` is set.

Workflows and credentials keep working throughout.

## What the command reports

`kilasflow -reseal-credentials` first applies pending migrations, then goes through every tenant
and exits. It logs one line for credentials and one for the secrets of triggers:

| Count | Meaning |
| --- | --- |
| `resealed` | Encrypted again with the primary key |
| `current` | Was already |
| `skipped` | A request changed it at the same moment, so it already has the new key |
| `unopenable` | No configured key opens it. The log names the row, and the command fails. |

If something is `unopenable`, a key is missing. Do not remove the secondary key.

## Settings

| Setting | Default | What it does |
| --- | --- | --- |
| `security.encryption_key_env` | `KILASFLOW_ENCRYPTION_KEY` | Names the variable with the primary key, which encrypts everything new |
| `security.secondary_encryption_key_env` | `KILASFLOW_ENCRYPTION_KEY_SECONDARY` | Names the variable with the secondary key, which only opens what it encrypted. Set it only during a rotation. |
| `security.legacy_seals` | `open` | `refuse` never opens a credential in the format from before 0.1.0 |

A key is base64, hex or 32 characters. The last works, but the log warns about it. A secondary
variable that holds no valid key stops the server from starting. The secondary key always comes
from the environment, even when the primary one comes from [a secrets
manager](/operate/security/#the-key-from-a-secrets-manager).

## After upgrading from before 0.1.0

Since 0.1.0, an encrypted credential opens only in its own row. An older one opens in any row, so
somebody who can write to the database could use a copy of it elsewhere. Close that once every
process runs the new version:

1. Run `kilasflow -reseal-credentials` with the same key, twice. The second run has to report
   `resealed=0` and `unopenable=0` on both lines.
2. Set `KILASFLOW_SECURITY_LEGACY_SEALS=refuse` on every process and restart.
3. If an old dump or backup is in the wrong hands, also rotate the key.

If you later restore an old backup, set `security.legacy_seals` back to `open` for one reseal.
Versions from before 0.1.0 cannot read the new format.

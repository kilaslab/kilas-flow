---
title: Installation
description: Start KilasFlow on your machine with Docker and open the editor. It takes a few minutes.
---

## Start it with Docker

You need Git, Docker and `openssl`, which macOS and most Linux systems already
have.

```sh title="Terminal"
git clone https://github.com/kilaslab/kilas-flow
cd kilas-flow

cp .env.example .env
printf 'KILASFLOW_ENCRYPTION_KEY=%s\n' "$(openssl rand -base64 32)" >> .env

docker compose -f compose.yaml -f compose.build.yaml up -d --build
```

The first build downloads its base images, so give it a few minutes. When it is
done, open **http://localhost:8080/app/workflows**. The editor is there, and it
asks for no sign-in yet.

Go on to [Your first workflow](/start/first-workflow/). The rest of this page is
for later.

:::note[What you just started]
One container with the API, the workers and the editor in it. It keeps its data
in SQLite, in a Docker volume. It is built from the code you cloned, the latest
on `main`, which is also what these pages describe.
:::

### If the editor doesn't open

Ask the server whether it is ready:

```sh
curl http://localhost:8080/api/v1/ready
```

The answer holds `"status":"ok","database":"ok"`. If there is no answer, read the log with `docker compose logs -f`. If something else uses port 8080,
set `KILASFLOW_HOST_PORT` in `.env` and run the last command again.

Use both `-f` flags every time you start this stack. `compose.yaml` alone never
builds.

## Turning authentication on

A fresh install trusts everyone who can reach it, and Docker opens port 8080 to
your whole network. That is fine for a first look on a network you trust. Before
anyone else can reach the server, add an account and a signing key to `.env`,
with your own email and password:

```sh
cat >> .env <<EOF
KILASFLOW_AUTH_ENABLED=true
KILASFLOW_AUTH_SIGNING_KEY=$(openssl rand -base64 32)
KILASFLOW_AUTH_BOOTSTRAP_EMAIL=you@example.com
KILASFLOW_BOOTSTRAP_PASSWORD=a-real-password
# Only on your own machine, over plain http://localhost:
KILASFLOW_AUTH_COOKIE_INSECURE=true
EOF
```

The last line lets the browser stay signed in without HTTPS. Leave it out on a
server others can reach.

Then run the `docker compose` command from the top of this page again. The log
says `created the first account`, and the editor asks you to sign in.

- **The account is made once**, on an install that has none. Take the password
  out of `.env` after your first sign-in.
- **Without a signing key the server refuses to start**, so you cannot lock
  yourself out by forgetting it.

[Security](/operate/security/) covers the rest.

## Running a release

A release is a tag such as `v0.1.0`, with an image of the same name. The
[tags page](https://github.com/kilaslab/kilas-flow/tags) lists the ones that
exist. Check the tag out, so the Compose files match the image, and name the
same version in `.env`.

:::caution[Not on data from `main`]
An older release cannot open a database that a newer build has used. If you have
already run `main`, start the release with empty data: `docker compose down -v`
deletes what is there.
:::

```sh
git checkout v0.1.0     # or a newer tag from the tags page
printf 'KILASFLOW_IMAGE=ghcr.io/kilaslab/kilasflow:v0.1.0\n' >> .env
docker compose up -d
```

Name the full version. `latest` and `v0.1` move to later releases, so a restart
could upgrade you when you didn't mean to.

These pages describe `main`. A release has what the
[changelog](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md) lists
up to its version.

## PostgreSQL instead of SQLite

SQLite is enough for one server. To use PostgreSQL, add one more Compose file:

```sh
docker compose -f compose.yaml -f compose.build.yaml -f compose.postgres.yaml up -d --build
```

It starts a PostgreSQL container, waits for it, and connects KilasFlow to it.
Set your own `KILASFLOW_POSTGRES_PASSWORD` in `.env` first. From then on, name all
three files in every `docker compose` command on this page. Without
`compose.postgres.yaml` you would start an empty SQLite install instead.

Choose before you build anything you want to keep. Data does not move between
the two: the PostgreSQL install starts empty, and what was in SQLite stays there.

### PostgreSQL requirements

A PostgreSQL server of your own needs one thing for vector search, the
`vector` extension from [pgvector](https://github.com/pgvector/pgvector). The
container above already has it. On a managed database, have its owner run this
once:

```sql
CREATE EXTENSION IF NOT EXISTS vector;
```

Without it KilasFlow still starts, logs a warning, and runs everything except
the vector nodes. A later start sets them up once the extension is there. See
[Vector search](/guides/vector-search/).

## Upgrading

These commands are for SQLite. For PostgreSQL, see [Backups and
upgrades](/operate/upgrades/).

Copy your data first. An upgrade changes the database and there is no way back
but that copy:

```sh
docker compose stop
docker run --rm -v kilasflow_kilasflow-data:/data -v "$PWD":/backup alpine \
  tar czf /backup/kilasflow-data.tar.gz -C /data .
```

Then get the new code and build it:

```sh
git pull
docker compose -f compose.yaml -f compose.build.yaml up -d --build
```

If you run a release, check out the new tag, change the version in
`KILASFLOW_IMAGE`, and run `docker compose pull` and `docker compose up -d`.
`http://localhost:8080/api/v1/health` says which version is running.

## Stopping and removing

```sh
docker compose down      # stop, keep the data
docker compose down -v   # stop and delete the data too
```

There is no undo for `down -v`.

## Building from source

You need this to work on KilasFlow itself, or for the pages here that start from
a built binary. Install Go 1.27, Node 24 and pnpm 10, or let
[Devbox](https://www.jetify.com/devbox) install the versions pinned in
`devbox.json`.

```sh
make setup       # Go modules, pnpm packages, hot reload
make build-all   # the editor and the server, as one binary
./bin/kilasflow
```

The binary runs with no configuration. It writes `./data/kilasflow.db` and
serves the editor on http://localhost:8080/app/workflows.

To change the code, run `make dev` instead. It reloads both halves as you edit.
Open **http://localhost:5173/app/workflows**, the Vite port, and not 8080. If
5173 is taken, use `make dev KILASFLOW_WEB_PORT=5180`. To try a hosted chat that
allows only some origins, start it with
`KILASFLOW_SERVER_PUBLIC_URL=http://localhost:5173 make dev`, because the proxy
hides the page's own address from the server.

## Warnings in the log

A first start prints a few warnings. None of these means that something broke:

| Warning | What it means |
| --- | --- |
| `the API is unauthenticated` | Anyone who can reach the port can do anything. See [Turning authentication on](#turning-authentication-on). |
| `embed signing key is not set` | The editor cannot be embedded in another app yet. The [Embed quickstart](/guides/embed-quickstart/) sets it. |
| `credential encryption key is not set` | You skipped the `printf` line above. Workflows cannot store passwords or API keys until it is set. |
| `configuration key matches nothing and was ignored` | A name in `.env` that the server doesn't know, usually a typing mistake. `v0.1.0` also says it about `KILASFLOW_IMAGE` and `KILASFLOW_HOST_PORT`, which are for Docker Compose. That is harmless. |

Keep a copy of `KILASFLOW_ENCRYPTION_KEY` somewhere other than `.env`. If you
lose or replace it, the credentials it protected cannot be read again. To change
it, follow [Key rotation](/operate/key-rotation/).

## Changing settings

Every setting has an environment variable, so with Docker `.env` is the place to
change one. The [settings reference](/operate/configuration-reference/) lists
them all, and [Configuration](/operate/configuration/) explains how files and
variables combine.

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
done, open **http://localhost:8080** and create the owner account: an email
address and a password of at least 8 characters. That signs you in, and from then
on the server asks everybody to sign in.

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

## On a server

The settings you copied publish KilasFlow on `127.0.0.1`, so only the computer it
runs on can open it. To let people in, put a proxy with HTTPS in front of it, such
as Caddy, nginx or Traefik, and tell KilasFlow the address they use:

```sh
echo 'KILASFLOW_SERVER_PUBLIC_URL=https://flows.example.com' >> .env
```

Then run the `docker compose` command from the top of this page again, and point the
proxy at port 8080. In a Caddyfile that takes this, and Caddy gets the certificate
itself:

```text title="Caddyfile"
flows.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

nginx needs its headers spelled out, and a certificate you already have:

```nginx title="nginx"
server {
	listen 443 ssl;
	server_name flows.example.com;
	ssl_certificate /etc/ssl/flows.example.com.pem;
	ssl_certificate_key /etc/ssl/flows.example.com.key;

	client_max_body_size 100m;

	location / {
		proxy_pass http://127.0.0.1:8080;
		proxy_http_version 1.1;
		proxy_set_header Connection "";
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_read_timeout 10m;
	}
}
```

**Create the owner account first thing**, at the new address. It asks for the
[setup code](#the-setup-code), so nobody who finds the server before you can take
it.

On a network you trust you can do without a proxy. Set
`KILASFLOW_HOST_ADDRESS=0.0.0.0` in `.env`, and other computers reach port 8080
directly. Passwords then travel over that network unencrypted.

### The setup code

A new server that others can reach asks for a one-time code when you create the
owner account, and so does one that has waited for you longer than an hour. The
server prints a link that has it filled in:

```sh
docker compose logs kilasflow | grep 'setup#'
```

If the link says `localhost` and you are on another computer, put the server's
address in its place. The code is gone once there is an owner.

### Without a browser

The server's own program creates the owner too. It asks for the password:

```sh
docker compose exec kilasflow /app/kilasflow -create-owner you@example.com
```

For a setup made by a script, set `KILASFLOW_AUTH_BOOTSTRAP_EMAIL` and
`KILASFLOW_BOOTSTRAP_PASSWORD` in `.env` before the first start instead. They do
nothing once the server has an account, so take the password out again.

### A lost password

Whoever runs the server can set a new one:

```sh
docker compose exec kilasflow /app/kilasflow -reset-password you@example.com
```

[Security](/operate/security/) covers what else to look at before you let others
in.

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

If your server never asked for a sign-in, it goes on without one after the
upgrade and invites you to [create the owner
account](/operate/upgrades/#a-server-that-ran-without-a-sign-in).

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
serves the editor on http://localhost:8080.

To change the code, run `make dev` instead. It reloads both halves as you edit.
Open **http://localhost:5173**, the Vite port, and not 8080. With a new database,
open the setup link from the terminal first, which creates your account. If
5173 is taken, use `make dev KILASFLOW_WEB_PORT=5180`. To try a hosted chat that
allows only some origins, start it with
`KILASFLOW_SERVER_PUBLIC_URL=http://localhost:5173 make dev`, because the proxy
hides the page's own address from the server.

## Warnings in the log

A first start prints a few warnings. None of these means that something broke:

| Warning | What it means |
| --- | --- |
| `this server has no owner yet` | Open the link beside it, or just open the server in a browser, and [create the owner account](#start-it-with-docker). |
| `this server asks nobody to sign in` | It ran without a sign-in before you upgraded it, and still does. [Create the owner account](/operate/upgrades/#a-server-that-ran-without-a-sign-in). |
| `the API is unauthenticated` | `KILASFLOW_AUTH_ENABLED` is `false`, so anyone who can reach the port can do anything. |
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

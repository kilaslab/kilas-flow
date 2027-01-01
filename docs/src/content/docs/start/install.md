---
title: Installation
description: Start KilasFlow on your machine with Docker and open the editor. It takes a few minutes.
---

## Start it with Docker

You need Git, Docker and `openssl`.

```sh title="Terminal"
git clone https://github.com/kilaslab/kilas-flow
cd kilas-flow

cp .env.example .env
printf 'KILASFLOW_ENCRYPTION_KEY=%s\n' "$(openssl rand -base64 32)" >> .env

docker compose -f compose.yaml -f compose.build.yaml up -d --build
```

The first build takes a few minutes. Then open **http://localhost:8080** and create
the owner account with an email address and a password of at least 8 characters. From
then on the server asks everybody to sign in.

![The page that creates the owner account: an email address, a password, and the Create account button marked](../../../assets/guides/owner-account-light.webp)

Now [build your first workflow](/start/first-workflow/). The rest of this page is for
later.

You are running the latest code from `main`, which is what these pages describe. The
data is in SQLite, in a Docker volume. Keep a copy of `KILASFLOW_ENCRYPTION_KEY`
outside `.env`: without it, nobody can read the credentials you store. To change it,
follow [Key rotation](/operate/key-rotation/).

### If the editor doesn't open

Read the log with `docker compose logs -f`. `curl http://localhost:8080/api/v1/ready`
answers `"status":"ok","database":"ok"` once the server is up.

If something else uses port 8080, set `KILASFLOW_HOST_PORT` in `.env` and run the last
command again. Give it both `-f` flags each time: `compose.yaml` alone never builds.

## On a server

Only the computer KilasFlow runs on can open it at first. To let people in, put a
proxy with HTTPS in front of it, such as Caddy, nginx or Traefik. Tell KilasFlow the
address they use:

```sh
echo 'KILASFLOW_SERVER_PUBLIC_URL=https://flows.example.com' >> .env
```

Run the `docker compose` command from the top of this page again, and point the proxy
at port 8080. Caddy gets the certificate itself:

```text title="Caddyfile"
flows.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

nginx needs a certificate you already have, and these headers:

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

On a network you trust, you can skip the proxy. Set `KILASFLOW_HOST_ADDRESS=0.0.0.0` in
`.env`, and other computers reach port 8080 directly. Passwords then cross that network
unencrypted.

### The setup code

A new server asks for a one-time code if others can reach it, or if it has waited longer
than an hour for its owner. Its log has a link with the code filled in:

```sh
docker compose logs kilasflow | grep 'setup#'
```

If the link says `localhost` and you are on another computer, put the server's
address in its place. The code is gone once there is an owner.

### Without a browser

Create the owner from the command line. It asks for the password:

```sh
docker compose exec kilasflow /app/kilasflow -create-owner you@example.com
```

In a script, set `KILASFLOW_AUTH_BOOTSTRAP_EMAIL` and `KILASFLOW_BOOTSTRAP_PASSWORD` in
`.env` before the first start. The password needs at least 8 characters. They do nothing
once the server has an account, so take the password out again.

### A lost password

Set a new one on the server:

```sh
docker compose exec kilasflow /app/kilasflow -reset-password you@example.com
```

Read [Security](/operate/security/) before you let others in.

## Running a release

Check out a tag from the [tags page](https://github.com/kilaslab/kilas-flow/tags), and
name the same version in `.env`.

:::caution[Not on data from `main`]
A release cannot open a database that a newer build has used. If you have run `main`,
start with empty data. `docker compose down -v` deletes what is there.
:::

```sh
git checkout v0.1.0     # or a newer tag from the tags page
printf 'KILASFLOW_IMAGE=ghcr.io/kilaslab/kilasflow:v0.1.0\n' >> .env
docker compose up -d
```

Name the full version. `latest` and `v0.1` move to later releases, so a restart could
upgrade you by surprise. The
[changelog](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md) says what
each release has.

## PostgreSQL instead of SQLite

SQLite is enough for one server. To use PostgreSQL, set your own
`KILASFLOW_POSTGRES_PASSWORD` in `.env`. Then add one more Compose file:

```sh
docker compose -f compose.yaml -f compose.build.yaml -f compose.postgres.yaml up -d --build
```

From then on, name all three files in every `docker compose` command on this page.
Without `compose.postgres.yaml` you start an empty SQLite install.

Choose before you build anything you want to keep, because data does not move between the
two.

### PostgreSQL requirements

For [vector search](/guides/vector-search/), PostgreSQL needs the `vector` extension from
[pgvector](https://github.com/pgvector/pgvector). The container above has it. On a
managed database, have its owner run this once:

```sql
CREATE EXTENSION IF NOT EXISTS vector;
```

Without it, everything except the vector nodes works. They start to work when you restart
the server with the extension in place.

## Upgrading

These commands are for SQLite. For PostgreSQL, see [Backups and
upgrades](/operate/upgrades/).

Copy your data first. An upgrade changes the database, and that copy is the only way
back:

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

A server that never asked for a sign-in goes on without one, and invites you to [create
the owner account](/operate/upgrades/#a-server-that-ran-without-a-sign-in).

## Stopping and removing

```sh
docker compose down      # stop, keep the data
docker compose down -v   # stop and delete the data too
```

## Building from source

Install Go 1.27, Node 24 and pnpm 10, or let [Devbox](https://www.jetify.com/devbox)
install the versions in `devbox.json`.

```sh
make setup       # Go modules, pnpm packages, hot reload
make build-all   # the editor and the server, as one binary
./bin/kilasflow
```

The binary needs no configuration. It writes `./data/kilasflow.db` and serves the editor
on http://localhost:8080.

To change the code, run `make dev`, which reloads as you edit. With a new database, open
the setup link from the terminal first. Then use **http://localhost:5173**, not 8080. If
5173 is taken, run `make dev KILASFLOW_WEB_PORT=5180`. To try a hosted chat that allows
only some origins, run `KILASFLOW_SERVER_PUBLIC_URL=http://localhost:5173 make dev`.

## Warnings in the log

None of these means that something broke:

| Warning | What it means |
| --- | --- |
| `this server has no owner yet` | Open the link beside it and [create the owner account](#start-it-with-docker). |
| `this server asks nobody to sign in` | It ran without a sign-in before you upgraded it. [Create the owner account](/operate/upgrades/#a-server-that-ran-without-a-sign-in). |
| `the API is unauthenticated` | `KILASFLOW_AUTH_ENABLED` is `false`, so anyone who can reach the port can do anything. |
| `embed signing key is not set` | The editor cannot be embedded in another app yet. The [Embed quickstart](/guides/embed-quickstart/) sets it. |
| `credential encryption key is not set` | You skipped the `printf` line above. Nobody can store a password or an API key until it is set. |
| `configuration key matches nothing and was ignored` | The server doesn't know a name in `.env`. Look for a typing mistake. `v0.1.0` also says it about `KILASFLOW_IMAGE` and `KILASFLOW_HOST_PORT`, which is harmless. |

## Changing settings

With Docker, change settings in `.env`. The [settings
reference](/operate/configuration-reference/) lists every one, and
[Configuration](/operate/configuration/) says how files and variables combine.

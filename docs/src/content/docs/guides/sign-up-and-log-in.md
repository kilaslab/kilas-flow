---
title: Sign up and log in
description: Accounts for an API built from workflows. Hash a password, check it, hand out a token, and let the other endpoints ask for it.
---

Three endpoints cover accounts for an API: one that creates a user, one that
checks a password and hands out a token, and any other one, which asks for that
token. Each is a workflow of a few nodes. You need a PostgreSQL credential and a
**JWT Auth** credential with *Key Type* Passphrase, *Algorithm* HS256 and a
secret of at least 32 random characters.

```sql
CREATE TABLE users (
  id bigserial PRIMARY KEY,
  email text NOT NULL UNIQUE,
  password_hash text NOT NULL
);
```

The `UNIQUE` matters: when two requests sign up with one address at once, the
database lets one of them in.

## Sign up

**API Endpoint** `POST /v1/signup` → **Crypto** → **PostgreSQL** → **Respond to
Webhook**

1. Give the endpoint a *Body Schema*, so a request without a proper address or
   password is answered `400` before anything runs:

   ```json
   {
     "type": "object",
     "required": ["email", "password"],
     "properties": {
       "email": { "type": "string", "format": "email", "maxLength": 200 },
       "password": { "type": "string", "minLength": 10, "maxLength": 200 }
     }
   }
   ```

2. Crypto, *Action* **Hash Password**, *Password* `{{ $json.body.password }}`,
   *Property Name* `password_hash`.
3. PostgreSQL, *Execute Query*:

   ```sql
   INSERT INTO users (email, password_hash) VALUES (lower($1), $2)
   ON CONFLICT (email) DO NOTHING RETURNING id
   ```

   with the parameters `{{ $json.body.email }}` and `{{ $json.password_hash }}`,
   and *Always Output Data* on in the node's settings.
4. An **IF** on `{{ $json.id }}` answers `201`, or `409` when the address is
   taken.

Give this endpoint a rate limit too: hashing a password is slow on purpose, and
costs your server the same for a stranger as for a customer.

## Log in

**API Endpoint** `POST /v1/login` → **PostgreSQL** → **Crypto** → **IF** →
**JWT** → **Respond to Webhook**

1. PostgreSQL reads the user. This form always returns one row, with nothing in
   it for an address that has no account:

   ```sql
   SELECT u.id, u.password_hash FROM (SELECT lower($1) AS email) AS asked
   LEFT JOIN users u USING (email)
   ```

2. Crypto, *Action* **Verify Password**, *Password*
   `{{ $('API Endpoint').item.json.body.password }}`, *Password Hash*
   `{{ $json.password_hash }}`, *Property Name* `matches`. An empty hash is
   false and takes as long as checking a hash that Crypto made, so the time of an
   answer does not tell who has an account. If your users came from another system
   with bcrypt hashes, let the query answer with a bcrypt hash of the same cost for
   an unknown address instead of nothing, made from a long random password.
3. IF `{{ $json.matches }}` is true, else answer `401`, with the same words for
   an unknown address and a wrong password.
4. JWT, *Operation* **Sign**, *Claims* `{{ { sub: String($json.id) } }}`,
   *Expires In* `3600`, with the JWT Auth credential. Build the claims as an
   object like this rather than as text with values between quotes: a name that
   holds a quote could otherwise add a claim of its own.
5. Respond with `{{ JSON.stringify({ token: $json.token }) }}`.

Set the endpoint's rate limit low, for instance 10 requests a minute, so nobody
can try passwords in bulk. It is counted for each network address that connects to
KilasFlow. Behind a reverse proxy that is the proxy's, and all your users share the
one limit: limit there by the caller's address instead.

## Ask for the token

Set *Authentication* of every other endpoint to **JWT auth** with the same
credential. A request without a valid token is answered `401` before a run
starts, and the workflow reads who is calling from `{{ $json.jwtPayload.sub }}`.
Use that, and never an id from the request, to choose the rows a query may touch.

A token cannot be taken back before it expires. Keep it short, and when you need
to end sessions at once, keep a `session_version` on the user, put it in the
claims, and compare the two in the query that reads the user.

Every endpoint that uses the credential accepts every token signed with it. Sign a
token that is for something else, such as a password reset or a longer one to log in
again with, with a JWT Auth credential of its own.

## Keep the token in a cookie

For a web page on the same site as KilasFlow (both behind one domain, for
example through your reverse proxy), the browser can hold the token in a cookie
that scripts cannot read.

In the log in workflow, let the last Respond to Webhook node send **No data** with
this header under *Headers*:

| Name | Value |
| --- | --- |
| `Set-Cookie` | `session={{ $json.token }}; Path=/; Max-Age=3600; HttpOnly; Secure; SameSite=Lax` |

**JWT auth** reads the `Authorization` header only. So an endpoint that takes the
cookie has *Authentication* **None** and checks it as its first step:

1. JWT, *Operation* **Verify**, with the JWT Auth credential and *Token*

   ```
   {{ ($json.headers.cookie ?? '').split('; ').find(c => c.startsWith('session='))?.slice(8) }}
   ```

   and *On Error* set to continue on the error output. A missing, changed or
   expired token goes there; answer it `401`.
2. The next nodes read who is calling from `{{ $json.claims.sub }}`.

To log out, answer with the same cookie, empty and with `Max-Age=0`. `SameSite=Lax`
keeps other sites from sending the cookie with a `POST`, so let no `GET` endpoint
change anything. An endpoint does not allow credentials across origins (CORS), so a
page on another site has to send the token in the `Authorization` header instead.
With [`webhook.require_auth`](/concepts/webhooks/#requiring-authentication-on-every-trigger)
on, an endpoint set to None is refused, and the header is the only way.

### Stay logged in with a second cookie

A session that lasts 15 minutes limits what a stolen cookie is good for, but nobody
wants to log in every 15 minutes. So the log in sets two cookies: a short session,
and a longer *refresh* cookie that the browser sends to one address only, where it
is exchanged for a new session.

Make a second **JWT Auth** credential with a secret of its own for the refresh
token. With the same secret, the longer token would also pass as a session.

In the log in workflow, after the check of the password:

1. JWT, **Sign**, *Claims* `{{ { sub: String($json.id) } }}`, *Expires In* `900`,
   with the first credential.
2. JWT, **Sign**, the same claims, *Expires In* `2592000` (30 days), *Property Name*
   `refreshToken`, with the second credential.
3. Respond to Webhook, **No data**, with a row for each cookie under *Headers*:

   | Name | Value |
   | --- | --- |
   | `Set-Cookie` | `session={{ $json.token }}; Path=/; Max-Age=900; HttpOnly; Secure; SameSite=Lax` |
   | `Set-Cookie` | `refresh={{ $json.refreshToken }}; Path=/endpoints/<handle>/v1/refresh; Max-Age=2592000; HttpOnly; Secure; SameSite=Strict` |

   *Path* is the address of the next endpoint as the browser sees it. If your
   reverse proxy publishes it under another one, use that.

Then add **API Endpoint** `POST /v1/refresh` → **JWT** → **JWT** → **Respond to
Webhook**, with *Authentication* **None**:

1. JWT, **Verify**, with the second credential and *Token*

   ```
   {{ ($json.headers.cookie ?? '').split('; ').find(c => c.startsWith('refresh='))?.slice(8) }}
   ```

   *On Error* continues on the error output, which answers `401`.
2. JWT, **Sign**, *Claims* `{{ { sub: $json.claims.sub } }}`, *Expires In* `900`, with
   the first credential.
3. Respond with **No data** and the `session` cookie from above.

The page calls this address when a request is answered `401`, and sends the request
again. To log out, answer with both cookies, each empty, with `Max-Age=0` and the
*Path* it was set with. This is also the place to check that a user may still come
in: put the `session_version` into the claims of the refresh token as well, and
compare it with the one in the database before the second step.

## What the runs keep

Whoever opens a run sees `[redacted]` for a field named `password` or `token`, so
keep those names. The database holds what the caller sent, the password included,
for as long as the run is kept. In the settings of the sign up and log in
workflows, save neither successful nor failed runs.

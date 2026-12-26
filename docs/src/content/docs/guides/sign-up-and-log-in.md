---
title: Sign up and log in
description: Add accounts to an API built from workflows. Hash a password, check it, hand out a token, and ask for it on the other endpoints.
---

You build two endpoints, one that creates a user and one that checks a password and
hands out a token. Your other endpoints then ask for that token.

You need a PostgreSQL credential and a **JWT Auth** credential with *Key type*
Passphrase, *Algorithm* HS256 and a secret of at least 32 random characters. Create the
table:

```sql
CREATE TABLE users (
  id bigserial PRIMARY KEY,
  email text NOT NULL UNIQUE,
  password_hash text NOT NULL
);
```

`UNIQUE` lets only one in when two requests sign up with one address at once.

## Sign up

**API Endpoint** `POST /v1/signup` → **Crypto** → **PostgreSQL** → **IF** → **Respond to
Webhook**

1. Give the endpoint this *Body schema*. A request without a proper address or password
   gets `400`:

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

2. Crypto: *Action* **Hash password**, *Password* `{{ $json.body.password }}`, *Property
   name* `password_hash`.
3. PostgreSQL: *Execute query*, with the parameters `{{ $json.body.email }}` and
   `{{ $json.password_hash }}`:

   ```sql
   INSERT INTO users (email, password_hash) VALUES (lower($1), $2)
   ON CONFLICT (email) DO NOTHING RETURNING id
   ```

4. IF there is an `{{ $json.id }}`, answer `201`. For an address that is taken, the node
   puts out `{"rowsAffected": 0}` without an `id`, so answer `409`.

Give this endpoint a rate limit, because hashing a password takes the server a lot of
work.

## Log in

**API Endpoint** `POST /v1/login` → **PostgreSQL** → **Crypto** → **IF** → **JWT** →
**Respond to Webhook**

1. PostgreSQL reads the user, with the parameter `{{ $json.body.email }}`. This query
   always returns one row, which is empty for an unknown address:

   ```sql
   SELECT u.id, u.password_hash FROM (SELECT lower($1) AS email) AS asked
   LEFT JOIN users u USING (email)
   ```

2. Crypto: *Action* **Verify password**, *Password*
   `{{ $('API Endpoint').item.json.body.password }}`, *Password hash*
   `{{ $json.password_hash }}`, *Property name* `matches`. An empty hash gives false.
3. IF `{{ $json.matches }}` is true, go on. Otherwise answer `401`, with the same words
   for an unknown address and a wrong password.
4. JWT: *Operation* **Sign**, *Claims* `{{ { sub: String($json.id) } }}`, *Expires in*
   `3600`, with the JWT Auth credential. Build the claims as an object, as here. In
   claims written as text, a name with a quote in it could add a claim of its own.
5. Respond with `{{ JSON.stringify({ token: $json.token }) }}`.

Two things to get right:

- **Rate limit.** Set it low, for instance 10 requests a minute, so nobody can try
  passwords in bulk. It counts by network address. Behind a reverse proxy, all your
  users share the proxy's address, so set the limit in the proxy instead.
- **bcrypt hashes from another system.** An empty hash takes as long to check as one
  that Crypto made, so the time of an answer does not tell who has an account. With
  bcrypt hashes it would. Let the query answer an unknown address with a bcrypt hash of
  the same cost, made from a long random password.

## Ask for the token

Set *Authentication* of every other endpoint to **JWT auth** with the same credential. A
request without a valid token gets `401`, and no run starts. The workflow reads who is
calling from `{{ $json.jwtPayload.sub }}`. Choose rows by that, never by an id from the
request.

- **A token works until it expires**, so keep its time short. To end sessions at once,
  keep a `session_version` on the user, put it in the claims, and compare the two when
  you read the user.
- **An endpoint accepts every token signed with its credential.** For a password reset
  or a token to log in again with, use another JWT Auth credential.

## Keep the token in a cookie

If your web page and KilasFlow are behind one domain, the browser can hold the token in
a cookie that scripts cannot read. Let the last node of the log in workflow send **No
data** with this header:

| Name | Value |
| --- | --- |
| `Set-Cookie` | `session={{ $json.token }}; Path=/; Max-Age=3600; HttpOnly; Secure; SameSite=Lax` |

**JWT auth** reads only the `Authorization` header. So set *Authentication* of an
endpoint that takes the cookie to **None**, and check the cookie in its first step:

1. JWT: *Operation* **Verify**, with the JWT Auth credential, *On error* set to continue
   on the error output, and this *Token*:

   ```
   {{ ($json.headers.cookie ?? '').split('; ').find(c => c.startsWith('session='))?.slice(8) }}
   ```

   A missing, changed or expired token goes to the error output. Answer it `401`.
2. The next nodes read who is calling from `{{ $json.claims.sub }}`.

To log out, send the same cookie, empty and with `Max-Age=0`.

- `SameSite=Lax` stops other sites from sending the cookie with a `POST`, but not with a
  `GET`. Let no `GET` endpoint change anything.
- A page on another site has to send the token in the `Authorization` header.
- With
  [`webhook.require_auth`](/concepts/webhooks/#requiring-authentication-on-every-trigger)
  on, an endpoint set to None is refused, so use the header.

### Stay logged in with a second cookie

Give the session cookie 15 minutes, and add a refresh cookie that lasts 30 days. The browser
sends the refresh cookie to one address only, which answers with a new session.

Make a second **JWT Auth** credential with another secret for the refresh token. With the same
secret, a refresh token would also pass as a session.

Change the end of the log in workflow to **JWT** → **JWT** → **Respond to Webhook**:

1. JWT: **Sign** as before, with *Expires in* `900` and the first credential.
2. JWT: **Sign** the same claims, with *Expires in* `2592000`, *Property name* `refreshToken`
   and the second credential.
3. Respond with **No data** and a row for each cookie under *Headers*:

   | Name | Value |
   | --- | --- |
   | `Set-Cookie` | `session={{ $json.token }}; Path=/; Max-Age=900; HttpOnly; Secure; SameSite=Lax` |
   | `Set-Cookie` | `refresh={{ $json.refreshToken }}; Path=/endpoints/<handle>/v1/refresh; Max-Age=2592000; HttpOnly; Secure; SameSite=Strict` |

   *Path* is the address of the next endpoint as the browser sees it. If your proxy changes that
   address, use the changed one.

Then build **API Endpoint** `POST /v1/refresh` → **JWT** → **JWT** → **Respond to Webhook**, with
*Authentication* **None**:

1. JWT: **Verify** with the second credential, and answer its error output with `401`. The *Token*
   is:

   ```
   {{ ($json.headers.cookie ?? '').split('; ').find(c => c.startsWith('refresh='))?.slice(8) }}
   ```

2. JWT: **Sign**, with *Claims* `{{ { sub: $json.claims.sub } }}`, *Expires in* `900` and the first
   credential. If you keep a `session_version`, check it before this step.
3. Respond with **No data** and the `session` cookie from above.

When a request gets a `401`, your page calls this address and sends the request again. To log out,
send both cookies empty, each with `Max-Age=0` and the *Path* it was set with.

## Keep passwords out of the runs

A stored run holds what the caller sent, the password included. In the settings of the
sign up and log in workflows, save neither successful nor failed runs. The editor shows
`[redacted]` for fields named `password` or `token`, so keep those names, but the
database has the value.

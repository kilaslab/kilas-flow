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
   false and takes as long as a wrong password, so the time of an answer does
   not tell who has an account.
3. IF `{{ $json.matches }}` is true, else answer `401`, with the same words for
   an unknown address and a wrong password.
4. JWT, *Operation* **Sign**, *Claims* `{"sub": "{{ $json.id }}"}`, *Expires In*
   `3600`, with the JWT Auth credential.
5. Respond with `{{ JSON.stringify({ token: $json.token }) }}`.

Set the endpoint's rate limit low, for instance 10 requests a minute for each
address, so nobody can try passwords in bulk.

## Ask for the token

Set *Authentication* of every other endpoint to **JWT auth** with the same
credential. A request without a valid token is answered `401` before a run
starts, and the workflow reads who is calling from `{{ $json.jwtPayload.sub }}`.
Use that, and never an id from the request, to choose the rows a query may touch.

A token cannot be taken back before it expires. Keep it short, and when you need
to end sessions at once, keep a `session_version` on the user, put it in the
claims, and compare the two in the query that reads the user.

A stored run shows a password and a token as `[redacted]` where the field is
named after what it holds, as `password` and `token` are. Keep those names.

---
id: FEAT-m7sqlp
title: 'MySQL and MariaDB connections stay open between node runs'
status: done
priority: medium
labels:
    - nodes
    - performance
created: "2026-12-23T17:00:00Z"
updated: "2026-12-23T17:00:00Z"
---

# Description

The pool kept PostgreSQL connections and left MySQL out, because go-sql-driver has no call that resets a session. The server has a command for it, COM_RESET_CONNECTION. The pool writes that packet itself between two of the driver's commands.

Measured on MySQL 8 and MariaDB 11: the reset clears everything but the chosen database, the active role and the connection's character set, which goes back to the server's own. The character set is asked for again; the rest is compared with the session as it was opened, and a session that differs is closed. `sql_mode` is part of that, because the statement guard reads backslashes by it.

The driver keeps its socket in an unexported field, and TLS begins inside the driver, so the socket is found by reflection. If an update moves the field, nothing is kept and `TestTheMySQLDriversSocketIsFound` fails. A fork of the driver was the other way, and would have to follow every release of it.

# Acceptance Criteria
- [x] A run gets the connection of the one before it, in the clear and through TLS, on MySQL 8 and MariaDB 11
- [x] After a reset every session variable, user variable, lock, temporary table and prepared statement is as in a new session
- [x] A session with another database or role, or a server whose `sql_mode` changed or that has `init_connect`, is not reused
- [x] A server that says it reset and did not (Vitess) is found out on the first reset
- [x] A server without the command is asked once, and connected to for every run
- [x] One short query, opened and closed: MySQL 3.1 to 0.57 ms, with TLS 8.6 to 0.72 ms; MariaDB 2.1 to 0.51 ms, with TLS 10.7 to 0.49 ms

# Resilience: upgrades, failures and long load

A Go program that puts a real server through what happens to an installation:
an upgrade from the last release, a restored backup, processes and databases
that die in the middle of their work, and hours of load. It starts the
binaries itself, talks to them over HTTP and SQL like any client, and prints a
line per check. A run that finds something exits with 1.

`.github/workflows/resilience.yml` runs the upgrades on every pull request that
changes Go code, the failures as well on `main`, and all of it with a two-hour
soak once a week.

## Run it

```sh
make resilience-upgrade                        # 0.1.0 to this checkout, on SQLite
make resilience-faults RESILIENCE_ARGS='-pg-bin /usr/lib/postgresql/17/bin'   # twenty-two ways to break it
make resilience-soak RESILIENCE_ARGS='-duration 30m'
```

`resilience-upgrade` takes the 0.1.0 binary out of the published image, which
needs Docker. `RESILIENCE_ARGS` are the program's flags, and `-h` lists them:

- `-driver postgres` upgrades or soaks on PostgreSQL. It needs a throwaway
  server on which it may create databases, in `KILASFLOW_RESILIENCE_ADMIN_DSN`,
  and `pg_dump` and `psql` of the same major version (`-pg-bin` names their
  directory).
- `-split` runs an API process beside two workers.
- `-kill` ends 0.1.0 with SIGKILL instead of a stop.
- `-only clock` runs the failure scenarios whose name contains the word. The
  ones on PostgreSQL start a server of their own from `-pg-bin`, and
  `full-disk` mounts a small tmpfs, so it needs root and is skipped without it.

The results go to `e2e/resilience/results`: a JSON file with every check, and
for a soak a CSV with a sample every 15 seconds. The installations and their
logs are in the directory the first line names.

## What is checked

**Upgrade.** An installation of two workspaces is filled through 0.1.0's own
API: users, keys, credentials, variables, data tables, about twenty workflows
with their history, finished runs with files, and work that is queued, waiting
or executing at the moment 0.1.0 stops. Then the new binary starts on it.

- Everything the API and the tables showed before reads the same after.
- Queued and waiting runs finish, each once, also those that wait for a
  person's approval, answered after the upgrade or left until their limit.
- Old webhook addresses, forms, chats, embed tokens, sessions, API keys,
  idempotency keys and schedules still work, and so does `flow-sdk` 0.1.0.
- `-reseal-credentials` and `security.legacy_seals: refuse` work.
- 0.1.0 refuses the migrated database without changing it, and works on the
  restored backup.

**Failures.** Clients send runs, jobs, waits and rows all the time, and retry
as the documentation tells them to: the same request with the same
`Idempotency-Key` or delivery id, a second later, until it is accepted. When the dust settles every
accepted run must have reached its last step, a retried request must have
started one run, and a step may have happened twice only in a run whose worker
died and another one took over, which is the documented promise. API endpoints
are called without a retry, but for the one with a key. A successful answer has to be the caller's own, and
what it says was written has to be there. What an endpoint began in another
system it has to finish, and so what is left to do after it has answered. One
that only reads may lose a request with its server, and so may one that was told
to be fast; neither runs one twice by itself.

The clock scenarios build the server with `time.Now` moved
(`go build -overlay`), because the machine's own clock is not ours to change.

An endpoint that goes on when a step fails, or catches the error in code, never
answers as if all were well about a call that was not made.

The panic scenarios build the server with a No Operation node that panics, for
a node with a bug. That run fails, once, and nothing else notices.
The scenario `long-expressions` has the server check, store and run expressions
past the limits: too long, nested too deep, or short ones that ask for more
memory or calls than there is. Their runs fail and the server goes on.

The memory scenarios give the server little memory for runs with much data
(`execution.run_memory_mb`), and then more of those at once than fit: callers
who ask for a large answer and never read it, runs that all hand much data to a
script, callers who all send a large body, and 30 large runs that start at the
same moment. The server keeps to its memory, a
run that finds none says so, nobody is told that a run failed that did not, and
small runs are answered all the while. How long one may take depends on the
machine: 5 seconds, and what the machine needs for as many large runs as the
server takes at once, but never more than 25, or 15 beside scripts. For the 30 runs only the server is judged,
without its scripts: it has the settings of a 512 MB container there, but doesn't
know of one, and so holds back no script. They read what
the processes take from `/proc`, so they need Linux, and `memory-bodies` alone
writes about 4 GB under `-work-dir`, which stay there.

`lose-database` and `read-only-database` keep PostgreSQL away, or refusing
writes, for longer than a lease lasts, with workers full of long runs. Nobody
may take a run from a worker that could not renew its lease because the database
was gone, so none of their steps happens twice.

The scenarios `kill-waiting-runs` and `kill-waiting-runs-on-workers` start 150
runs that call a service which takes ten seconds, and kill a server while more
of them wait at once than there are places for runs that work. Each of them goes
on after the kill and ends, and the other runs go on beside them.

An agent's tool behind a Human Review waits for its answer through all of this:
it runs after a yes, and only then.

A request with an `Idempotency-Key` to an endpoint gets one run and one answer,
the same however often it is sent. On PostgreSQL an order takes a piece out of a
customer's own database, writes the order and its line, all in one Database
Transaction: the three agree whatever is killed, an order that was answered as
saved is there, and one that was refused is not, unless the connection was lost
during the commit or the run was started again. `salesInterrupted` in the
report tells how many were cut off in the middle.

A file sent to an endpoint is read from storage by the run, also by the process
that begins the run again after a kill. It has to be that request's file. The
same holds for a hosted form with a file field.

Runs that pause twice with much data go on with all of it, and
`kill-big-pauses` and `kill-big-pauses-on-workers` send more of them while
processes are killed. The upgrade holds runs with much data that wait through it.

Ways that part at an IF meet again in a Merge, also in every batch of a loop and
with a wait in each. The steps behind the Merge run, and the loop hands over all
of its batches, whatever was killed on the way.

**Soak.** A mix of webhooks, API endpoints, chats, forms, waits, files, loops, reports
made by expressions and data table writes at a steady rate, with execution pruning on. It samples memory, open
files, connections, table sizes, WAL, queue age and latencies, and compares the
last quarter of the run with the second one, so that a slow leak shows and the
warm-up does not count. The sizes of what is pruned are compared from minute 35,
when old runs have begun to go, and not at all in a soak too short for that.
Short soaks only prove that the harness works: an hour
is the least that says anything. Its log gets a line every ten minutes, which
is what is left when the machine it ran on disappears.

It also runs Execute Command. Each command has to run once, and none of the programs
they start in the background may be left at the end. `KILASFLOW_RESILIENCE_CUSTOMER_COMMANDS=1` adds commands of customers, which
the kernel confines: for Linux 6.12 or newer, and not as root. Transactions in a customer's database are part of the soaks on PostgreSQL.

## When a new release is out

Point `RESILIENCE_OLD_IMAGE` in the Makefile and in the workflow at it, delete
`bin/kilasflow-0.1.0`, install that release's SDK, and correct the number of
migrations it knows in `checkRefusal`. Then seed in `seed.go` what the release
added: the seed writes what the *old* release's API accepts.

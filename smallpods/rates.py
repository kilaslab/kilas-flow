"""rates.py IMAGE PORT split|both: answered webhooks a second by size of the body, runs done, PostgreSQL, 256 MB, half a CPU each"""
import sys, os, time
img, port, how = sys.argv[1:4]
os.environ["PORT"] = port; sys.argv = ["day.py", img, "256", "0.5", "pg", "webhooks"]
src = open(os.environ.get("DAY", "/tmp/day/day.py")).read(); src = src[:src.rindex("main()")]; __file__ = os.environ.get("DAY", "/tmp/day/day.py"); exec(src)
pod = Docker(f"day-{PORT}"); pg.start(); base = ["KILASFLOW_AUTH_ENABLED=false", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=1000000", "KILASFLOW_DATABASE_DRIVER=postgres", f"KILASFLOW_DATABASE_DSN=postgres://bench@{HOST}:{PG}/bench?sslmode=disable", "KILASFLOW_ENCRYPTION_KEY=" + "A" * 43 + "="]
plain = sh; ROLE = None
def sh(*a, **o): return plain(*a, *(("-role", ROLE) if ROLE and a[:3] == ("docker", "run", "-d") else ()), **o)
def role(r):
    global ROLE; ROLE = r if how == "split" else None; return []
pod.start(base + role("api") + [f"KILASFLOW_SERVER_PORT={PORT}"]); ROLE = None; ready(); others = []
if how == "split":
    for i in (1, 2): o = Docker(f"{pod.name}-w{i}"); o.start(base + role("worker") + [f"KILASFLOW_SERVER_PORT={PORT + 10 + i}"]); others.append(o)
_, last = save(doc("last", [hook("l"), sets("a", x=1)])); _, now = save(doc("now", [hook("n", "immediate"), sets("a", x=1)])); out = []
for size in (1000, 100_000, 300_000, 800_000):
    text = json.dumps({"rows": [{"i": i, "note": "x" * 300} for i in range(size // 325)]}).encode()
    for name, path in (("answer", last), ("queue", now)):
        t = time.time(); l = Load().go(path, 8, 6, body=lambda k: text).join(); left = settle(60); a = l.line()["answers"]; out.append(f"{size // 1000}KB {name} {a.get('200', 0) / (time.time() - t):.1f}/s" + (f" ({sum(a.values()) - a.get('200', 0)} other)" if len(a) > 1 else ""))
print(img, how, "; ".join(out), "peaks", pod.top, [o.top for o in others], "ends", pod.restarts(), flush=True)
for o in others: o.end()
pod.end(); pg.end()

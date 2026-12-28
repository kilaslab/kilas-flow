"""What a small server goes through in real use. One scenario per fresh server, a line of JSON for each.

usage: day.py IMAGE MB CPUS sqlite|pg [SCENARIO,...]     BACKEND=docker (default) or kind
Every accepted request carries a key that its run hands to a counting service: a key that never arrives is lost work, one that
arrives twice without a kill is work done twice."""
import collections, http.client, json, os, random, re, subprocess, sys, threading, time, traceback, urllib.request

IMAGE, MB, CPUS, DB = sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4]
WANTED = [x for x in (sys.argv[5] if len(sys.argv) > 5 else "").split(",") if x]
HERE = os.path.dirname(os.path.abspath(__file__))
PORT = int(os.environ.get("PORT", "18800")); STUB = PORT + 1; PG = PORT + 2
OLD = os.environ.get("OLD", "ghcr.io/kilaslab/kilasflow:v0.1.0")
KIND = os.environ.get("BACKEND") == "kind"; HOST = "127.0.0.1"; SERVER = "127.0.0.1"


def sh(*a, check=False, **k):
    r = subprocess.run([str(x) for x in a], capture_output=True, text=True, **k)
    if check and r.returncode: raise RuntimeError(f"{a[:4]}: {r.stderr[-500:]}")
    return (r.stdout + r.stderr).strip()


if KIND:  # the machine as the pods see it, and the node as we do
    HOST = sh("docker", "network", "inspect", "kind", "-f", "{{range .IPAM.Config}}{{.Gateway}} {{end}}"); HOST = next(x for x in HOST.split() if "." in x)
    SERVER = sh("docker", "inspect", "-f", "{{.NetworkSettings.Networks.kind.IPAddress}}", "kind-control-plane"); PORT = 30080
STUBURL = f"http://{HOST}:{STUB}"


def read(path):
    try:
        with open(path) as f: return f.read()
    except OSError: return ""


class Docker:
    """A container with a pod's limits: read-only root, no swap, not root, started again when it ends by itself."""
    def __init__(self, name): self.name, self.top, self.kills, self.last, self.stop_watch = name, 0, 0, 0, False

    def start(self, env=(), run=(), data=None, mb=None, image=None):
        mb = mb or MB
        sh("docker", "rm", "-fv", self.name)
        self.env = env; self.id = sh("docker", "run", "-d", "--name", self.name, "--network", "host", "--restart", "on-failure:50", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                     "-m", f"{mb}m", "--memory-swap", f"{mb}m", "--cpus", CPUS, "--read-only", "-v", "/tmp", "-v", data or "/app/data",
                     "-e", "KILASFLOW_SERVER_HOST=127.0.0.1", *[y for x in env for y in ("-e", x)], *run, image or IMAGE, check=True)[:64]
        threading.Thread(target=self.watch, daemon=True).start()

    def watch(self):
        v2 = f"/sys/fs/cgroup/system.slice/docker-{self.id}.scope/"; v1 = f"/sys/fs/cgroup/memory/docker/{self.id}/"
        while not self.stop_watch:
            if os.path.exists("/sys/fs/cgroup/cgroup.controllers"): stat, events, word = read(v2 + "memory.stat"), read(v2 + "memory.events"), r"^anon (\d+)"
            else: stat, events, word = read(v1 + "memory.stat"), read(v1 + "memory.oom_control"), r"^total_rss (\d+)"
            m = re.search(word, stat, re.M)
            if m: self.top = max(self.top, int(m[1]) >> 20)
            m = re.search(r"^oom_kill (\d+)", events, re.M)
            if m:
                n = int(m[1])
                self.kills += n - self.last if n >= self.last else n
                self.last = n
            time.sleep(.05)

    before = 0
    def now(self): return int(sh("docker", "inspect", "-f", "{{.RestartCount}}", self.name).split()[-1] or 0)
    def restarts(self): return self.before + self.now()
    def kill(self): self.before += self.now(); sh("docker", "kill", self.name); sh("docker", "start", self.name)
    def move(self): self.before += self.now(); sh("docker", "stop", "-t", "30", self.name); sh("docker", "start", self.name)
    def freeze(self, on): sh("docker", "pause" if on else "unpause", self.name)
    def alive(self): return sh("docker", "inspect", "-f", "{{.State.Running}}", self.name) == "true"
    def logs(self): return sh("docker", "logs", self.name)
    def end(self): self.stop_watch = True; sh("docker", "rm", "-fv", self.name)


class Kube:
    """The same in Kubernetes, with the values from the page Small pods."""
    kills, top, sockets, parts = 0, 0, 0, None

    def __init__(self, name): self.name, self.mine, self.ends, self.stop_watch = "day", 0, {}, False
    def k(self, *a, **o): return sh("kubectl", *a, **o)

    def start(self, env=(), run=(), data=None, mb=None):
        cpu = f"{int(float(CPUS) * 1000)}m"; volume = DB == "sqlite"; self.replicas = int(os.environ.get("REPLICAS", "1")) if not volume else 1
        lines = "\n".join(f"        - {{ name: {n}, value: '{v}' }}" for n, v in (x.split("=", 1) for x in env if "SERVER_PORT" not in x))
        self.k("delete", "deployment,service,pvc", "day", "--ignore-not-found", "--wait=true")
        claim = "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata: { name: day }\nspec: { accessModes: [ReadWriteOnce], resources: { requests: { storage: 2Gi } } }\n---\n" if volume else ""
        self.k("apply", "-f", "-", check=True, input=f"""{claim}apiVersion: v1
kind: Service
metadata: {{ name: day }}
spec: {{ type: NodePort, selector: {{ app: day }}, ports: [{{ port: 8080, nodePort: 30080 }}] }}
---
apiVersion: apps/v1
kind: Deployment
metadata: {{ name: day }}
spec:
  replicas: {self.replicas}
  strategy: {{ type: {"Recreate" if volume else "RollingUpdate"} }}
  selector: {{ matchLabels: {{ app: day }} }}
  template:
    metadata: {{ labels: {{ app: day }} }}
    spec:
      securityContext: {{ fsGroup: 65532 }}
      volumes:
        - {{ name: data, {"persistentVolumeClaim: { claimName: day }" if volume else "emptyDir: {}"} }}
        - {{ name: tmp, emptyDir: {{}} }}
      containers:
      - name: kilasflow
        image: {IMAGE}
        imagePullPolicy: Never
        env:
{lines}
        resources: {{ requests: {{ cpu: 100m, memory: {MB}Mi }}, limits: {{ cpu: {cpu}, memory: {MB}Mi }} }}
        securityContext: {{ runAsNonRoot: true, runAsUser: 65532, readOnlyRootFilesystem: true, allowPrivilegeEscalation: false, capabilities: {{ drop: [ALL] }} }}
        startupProbe: {{ httpGet: {{ path: /api/v1/health, port: 8080 }}, periodSeconds: 2, failureThreshold: 60 }}
        livenessProbe: {{ httpGet: {{ path: /api/v1/health, port: 8080 }}, timeoutSeconds: 10 }}
        readinessProbe: {{ httpGet: {{ path: /api/v1/ready, port: 8080 }}, timeoutSeconds: 10 }}
        volumeMounts:
          - {{ name: data, mountPath: /app/data }}
          - {{ name: tmp, mountPath: /tmp }}
""")
        self.k("rollout", "status", "deployment/day", "--timeout=120s"); threading.Thread(target=self.watch, daemon=True).start(); threading.Thread(target=self.meter, daemon=True).start()

    def meter(self):
        """the most memory that the pod can't give back, and what of it are its sockets"""
        look = r"""while :; do for p in $(pgrep -f '^/app/kilasflow|^/kilasflow|^kilasflow'); do f=/sys/fs/cgroup$(cut -d: -f3 /proc/$p/cgroup)/memory.stat; awk '$1=="anon"||$1=="sock"||$1=="kernel"||$1=="shmem"{v[$1]=$2} END{print v["anon"]+0,v["sock"]+0,v["kernel"]+0,v["shmem"]+0}' $f; break; done 2>/dev/null; sleep .05; done"""
        self.meters = subprocess.Popen(["docker", "exec", "kind-control-plane", "bash", "-c", look], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
        for l in self.meters.stdout:
            v = [int(x) >> 20 for x in l.split()]
            if len(v) == 4 and sum(v) > self.top: self.top, self.parts = sum(v), dict(zip(("go_and_scripts", "sockets", "kernel", "tmp"), v))
            if len(v) == 4: self.sockets = max(self.sockets, v[1])

    def watch(self):
        while not self.stop_watch:
            try:
                for p in json.loads(self.k("get", "pods", "-l", "app=day", "-o", "json"))["items"]:
                    for c in p["status"].get("containerStatuses", []):
                        e = c.get("lastState", {}).get("terminated")
                        if c["restartCount"]: self.ends[p["metadata"]["name"], c["restartCount"]] = (e or {}).get("reason", "?")
            except Exception: pass
            time.sleep(1)

    def restarts(self): time.sleep(2); return max(0, len(self.ends) - self.mine)
    def kill(self): self.mine += 1; sh("docker", "exec", "kind-control-plane", "bash", "-c", "kill -9 $(pgrep -o -f '^/app/kilasflow|^/kilasflow|^kilasflow')")
    def move(self): self.k("rollout", "restart", "deployment/day"); self.k("rollout", "status", "deployment/day", "--timeout=120s")
    def logs(self): return self.k("get", "events") + self.k("logs", "-l", "app=day", "--tail=-1", "--prefix") + self.k("logs", "-l", "app=day", "--tail=-1", "-p")
    def end(self): self.stop_watch = True; self.meters.kill(); sh("docker", "exec", "kind-control-plane", "pkill", "-f", "memory.stat"); print(self.k("get", "pods"), self.ends, file=sys.stderr); self.k("delete", "deployment,service,pvc", "day", "--ignore-not-found")


class Client:
    """One caller with a connection of its own."""
    def __init__(self, port=None, timeout=60): self.port, self.timeout, self.c = port or PORT, timeout, None

    def __call__(self, method, path, body=None, headers=None, raw=False):
        data = body if isinstance(body, (bytes, type(None))) else json.dumps(body).encode()
        for again in (True, False):
            fresh = self.c is None
            if fresh: self.c = http.client.HTTPConnection(SERVER, self.port, timeout=self.timeout)
            try:
                self.c.request(method, path, data, {"content-type": "application/json", **(headers or {})})
                r = self.c.getresponse(); out = r.read()
                return r.status, out if raw else out.decode(errors="replace")
            except (http.client.RemoteDisconnected, BrokenPipeError, ConnectionResetError):
                self.c = None
                if fresh or method != "GET": raise
            except Exception:
                self.c = None; raise


AGAIN = []
def api(method, path, body=None, timeout=60, ok=True):
    for again in range(6):  # a 503 says to try again in a moment: other runs hold the memory
        s, t = Client(timeout=timeout)(method, "/api/v1" + path, body)
        if s != 503 or method != "GET" or not ok: break
        AGAIN.append(path); time.sleep(5)
    if ok and s // 100 != 2: raise RuntimeError(f"{method} {path}: {s} {t[:300]}")
    return json.loads(t or "{}")


# workflows
def n(i, t, p, **k): return {"id": i, "name": i, "type": "kilasflow." + t, "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": p, **k}
def ex(v): return {"mode": "expression", "value": "{{ " + v + " }}"}
def link(a, port, b, to="main", kind="main"): return {"id": f"{a}-{port}-{b}-{to}", "kind": kind, "source": {"nodeId": a, "port": port}, "target": {"nodeId": b, "port": to}}
def doc(name, nodes, links=None):
    return {"name": name, "schemaVersion": 1, "settings": {}, "nodes": nodes, "connections": links if links is not None else [link(a["id"], "main", b["id"]) for a, b in zip(nodes, nodes[1:])]}
def hook(path, mode="lastNode"): return n("in", "webhook", {"path": path, "httpMethod": "POST", "authentication": "none", "responseMode": mode})
def tell(name, key="$('in').first().json.body.key", ms=0, i="tell"): return n(i, "httpRequest", {"method": "POST", "url": ex(f"'{STUBURL}/call?name={name}&ms={ms}&key=' + {key}"), "requestTimeoutSeconds": 100})
def sets(i, **v): return n(i, "set", {"include": "all", "assignments": v})
def js(i, code): return n(i, "jsCode", {"jsCode": code})
def wait(s): return n("wait", "wait", {"resume": "timeInterval", "amount": s, "unit": "seconds"})
ROWS = "return Array.from({length: %d}, (_, i) => ({json: {i, name: 'customer ' + i, mail: 'c' + i + '@example.com', city: 'Bandung', note: 'x'.repeat(100)}}))"


def save(document, on=True):
    w = api("POST", "/workflows", document); w = w.get("id") or w["workflow"]["id"]
    if not on: return w, None
    api("POST", f"/workflows/{w}/activate", {})
    m = re.search(r'"((?:https?://[^/"]+)?/(?:webhook|chat|form|endpoints)[^"\\]*)"', json.dumps(api("GET", f"/workflows/{w}/webhooks")))
    return w, re.sub(r"^https?://[^/]+", "", m[1]) if m else None


def heard(name):
    with urllib.request.urlopen(f"http://127.0.0.1:{STUB}/calls?name={name}", timeout=30) as f: return json.loads(f.read())


class Load:
    """callers that send one request after another (rate: that many a second together), and what came back"""
    ports = [None]

    def __init__(self): self.status, self.took, self.accepted, self.example, self.lock, self.last_ok, self.gap, self.at = collections.Counter(), [], set(), {}, threading.Lock(), None, 0, {}

    def go(self, path, callers=10, seconds=10, total=None, body=None, rate=None, timeout=60, prefix="k", method="POST", check=None):
        end, count = time.time() + seconds, iter(range(10 ** 9))
        ports = iter(self.ports * callers)
        def one():
            c = Client(next(ports), timeout=timeout)
            while time.time() < end:
                with self.lock:
                    i = next(count)
                if total is not None and i >= total: return
                key = f"{prefix}-{i}"; b = body(key) if body else {"key": key}
                t = time.time()
                try:
                    s, text = c(method, path, b if method != "GET" else None)
                    if s // 100 == 2 and check and not check(text, key): s = "wrong answer"
                except Exception as e: s, text = type(e).__name__, str(e)
                done = time.time()
                with self.lock:
                    self.status[s] += 1
                    if isinstance(s, int) and s // 100 == 2:
                        self.accepted.add(key); self.at[key] = done; self.took.append(done - t)
                        if self.last_ok: self.gap = max(self.gap, done - self.last_ok)
                        self.last_ok = done
                    else: self.example.setdefault(str(s), str(text)[:200])
                if s != 200: time.sleep(.2)
                if rate: time.sleep(max(0, callers / rate - (time.time() - t)))
        self.threads = [threading.Thread(target=one, daemon=True) for _ in range(callers)]
        for t in self.threads: t.start()
        return self

    def join(self):
        for t in self.threads: t.join(200)
        return self

    def line(self):
        v = sorted(self.took); q = lambda p: round(v[min(len(v) - 1, int(p * len(v)))] * 1000) if v else None
        out = {"answers": {str(k): c for k, c in self.status.items()}, "p50": q(.5), "p99": q(.99), "max": q(1), "gap_s": round(self.gap, 1)}
        if self.example: out["example"] = self.example
        return out


def statuses():
    out, cursor = collections.Counter(), ""
    for s in ("queued", "running", "waiting"):
        out[s] = len(api("GET", f"/executions?limit=100&status={s}")["items"])
    return out


def settle(limit=120, waiting=True):
    """Until nothing is queued, running or waiting. The seconds it took, or None."""
    t = time.time()
    while time.time() - t < limit:
        try:
            s = statuses()
            if not s["queued"] and not s["running"] and not (waiting and s["waiting"]): return round(time.time() - t, 1)
        except Exception: pass
        time.sleep(.5)
    return None


def failed(limit=1000):
    out, cursor, first = 0, "", None
    while out < limit:
        p = api("GET", f"/executions?limit=100&status=failed{'&cursor=' + cursor if cursor else ''}")
        out += len(p["items"]); first = first or (p["items"] and p["items"][0]["id"]); cursor = p.get("nextCursor")
        if not cursor: break
    why = ""
    if first:
        m = re.search(r'"message":\s*"((?:[^"\\]|\\.)*)"', json.dumps(api("GET", f"/executions/{first}")))
        why = m[1][:200] if m else "?"
    return out, why


def ledger(name, accepted, killed=False):
    """What each accepted request led to."""
    got = heard(name)
    lost = [k for k in accepted if k not in got]; twice = {k: v for k, v in got.items() if len(v) > 1}
    out = {"accepted": len(accepted), "done": len([k for k in accepted if k in got]), "lost": len(lost), "twice": len(twice)}
    if lost:  # a run that the server shows as failed, with its reason, is not lost
        told, why = failed(); out.update(not_done=len(lost), shown_as_failed=told, why=why, lost=max(0, len(lost) - told), lost_example=lost[:3])
    if twice: out["twice_example"] = dict(list(twice.items())[:2])
    if out["lost"] or (twice and not killed): out["bad"] = True
    return out


def late(name, load, seconds):
    """How much later than asked the runs went on: the middle one, the 99th of 100, the last."""
    got = heard(name); v = sorted(got[k][0] - at - seconds for k, at in load.at.items() if k in got)
    return [round(v[min(len(v) - 1, int(q * len(v)))], 1) for q in (.5, .99, 1)] if v else None


# scenarios: each gets a started pod and returns what it saw. "bad" anywhere in it is a finding.
S = {}
def scenario(f): S[f.__name__] = f; return f


@scenario
def webhooks(pod):
    """many small webhooks at once, answered right away, whose runs call a service"""
    _, p = save(doc("small", [hook("s", "immediate"), sets("a", x=ex("$json.body.key")), tell("webhooks")]))
    l = Load().go(p, 30, 20, body=lambda k: {"key": k, "order": list(range(50))}).join()
    left = settle(240)
    return {**l.line(), "rate": round(len(l.accepted) / 20), "drained_s": left, "runs": ledger("webhooks", l.accepted), "bad": left is None}


@scenario
def schedules(pod):
    """150 schedules that fire in the same minute, three times"""
    ids = [save(doc(f"clock {i}", [n("clock", "schedule", {"cron": "* * * * *"}), sets("a", x=1), js("c", "return [{json: {n: items.length}}]"), tell("schedules", f"'{i}'")]))[0] for i in range(150)]
    t0 = time.time(); first = int(t0 // 60 + 1) * 60
    _, p = save(doc("ping", [hook("ping"), sets("a", x=1)])); l = Load().go(p, 2, first + 175 - time.time(), rate=10)
    l.join(); settle(60); got = heard("schedules"); late, wrong = [], {}
    for i in range(150):
        minutes = collections.Counter(int(t // 60) for t in got.get(str(i), []))
        for k in range(3):
            c = minutes.get(first // 60 + k, 0)
            if c != 1: wrong[f"{i} minute {k}"] = c
        late += [t % 60 for t in got.get(str(i), [])]
    return {"fired": len(late), "of": 450, "latest_s": round(max(late, default=0), 1), "wrong": dict(list(wrong.items())[:5]), "bad": bool(wrong), "webhook_meanwhile": l.line()}


@scenario
def waits(pod):
    """1,000 runs that wait at the same time, with the server moved to another pod meanwhile"""
    _, p = save(doc("w", [hook("w", "immediate"), sets("a", x=ex("$json.body.key"), text="y" * 2000), wait(45), tell("waits")]))
    l = Load().go(p, 20, 120, total=1000).join()
    time.sleep(3); pod.move(); ready()
    left = settle(240)
    return {**l.line(), "late_s": late("waits", l, 45), "runs": ledger("waits", l.accepted), "failed": failed(), "bad": left is None}


@scenario
def waits_here(pod):
    """1,000 runs that wait at the same time on a server that stays, and small webhooks beside them"""
    _, p = save(doc("w", [hook("w", "immediate"), sets("a", x=ex("$json.body.key"), text="y" * 2000), wait(30), tell("waits_here")]))
    _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    l = Load().go(p, 20, 120, total=int(os.environ.get('COUNT', '1000'))).join(); b = Load().go(s, 3, 60, rate=10).join()
    left = settle(240)
    return {**l.line(), "late_s": late("waits_here", l, 30), "small": b.line(), "runs": ledger("waits_here", l.accepted), "failed": failed(), "bad": left is None}


@scenario
def waits_killed(pod):
    """500 runs whose waits end together, and the server is killed twice while they go on"""
    _, p = save(doc("w", [hook("w", "immediate"), sets("a", x=ex("$json.body.key"), text="y" * 2000), wait(30), tell("waits_killed")]))
    l = Load().go(p, 20, 120, total=500).join(); at = sorted(l.at.values())
    time.sleep(max(0, at[len(at) // 2] + 30.5 - time.time())); pod.kill(); ready(); time.sleep(2); pod.kill(); ready()
    left = settle(280)
    return {**l.line(), "late_s": late("waits_killed", l, 30), "runs": ledger("waits_killed", l.accepted, True), "failed": failed(), "bad": left is None}


@scenario
def waits_large(pod):
    """60 runs with 1,500 rows each whose waits end together"""
    _, p = save(doc("w", [hook("w", "immediate"), js("rows", ROWS % 1500), wait(60), js("n", "return [{json: {n: items.length}}]"), tell("waits_large", "$('in').first().json.body.key + '-' + $json.n")]))
    l = Load().go(p, 10, 120, total=60).join(); left = settle(280); l.at = {k + "-1500": v for k, v in l.at.items()}
    return {**l.line(), "late_s": late("waits_large", l, 60), "runs": ledger("waits_large", set(l.at)), "failed": failed(), "bad": left is None}


@scenario
def waits_many(pod):
    """400 runs with 300 rows each that wait 90 seconds at the same time and then go on for two more steps, beside small webhooks"""
    _, p = save(doc("w", [hook("w", "immediate"), js("rows", ROWS % 300), wait(90), sets("b", y=1), js("n", "return [{json: {n: items.length}}]"), tell("waits_many", "$('in').first().json.body.key + '-' + $json.n")]))
    _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    l = Load().go(p, 10, 120, total=400).join(); pause = settle(60, waiting=False); held = pod.top; b = Load().go(s, 3, 60, rate=10).join()
    left = settle(280); l.at = {k + "-300": v for k, v in l.at.items()}
    return {**l.line(), "late_s": late("waits_many", l, 90), "peak_before_the_waits_end": held, "small": b.line(), "runs": ledger("waits_many", set(l.at)), "failed": failed(), "bad": left is None}


@scenario
def waits_mixed(pod):
    """15 runs a second that wait 1 to 40 seconds, each its own time, beside 20 webhooks a second"""
    _, p = save(doc("w", [hook("w", "immediate"), sets("a", s=ex("$json.body.s")), n("wait", "wait", {"resume": "timeInterval", "amount": ex("$json.s"), "unit": "seconds"}), tell("waits_mixed")]))
    _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    a, b = Load().go(p, 4, 80, rate=15, body=lambda k: {"key": k, "s": 1 + int(k.split("-")[1]) * 7 % 40}), Load().go(s, 5, 90, rate=20)
    a.join(); b.join(); left = settle(240)
    for k in a.at: a.at[k] += 1 + int(k.split("-")[1]) * 7 % 40
    return {**a.line(), "late_s": late("waits_mixed", a, 0), "small": b.line(), "runs": ledger("waits_mixed", a.accepted), "failed": failed(), "bad": left is None}


@scenario
def loops(pod):
    """20 runs at once that go round a loop 200 times, with a call in each"""
    nodes = [hook("l", "immediate"), js("make", "return Array.from({length: 200}, (_, i) => ({json: {i}}))"), n("loop", "loop", {"batchSize": 1, "maxIterations": 1000}), sets("b", seen=ex("$json.i * 2")),
             n("call", "httpRequest", {"method": "POST", "url": f"{STUBURL}/x"}), js("sum", "return [{json: {count: items.length}}]"), tell("loops", "$('in').first().json.body.key + '-' + $json.count")]
    links = [link("in", "main", "make"), link("make", "main", "loop"), link("loop", "loop", "b"), link("b", "main", "call"), link("call", "main", "loop"), link("loop", "done", "sum"), link("sum", "main", "tell")]
    _, p = save(doc("loop", nodes, links))
    l = Load().go(p, 20, 60, total=20).join(); left = settle(280)
    return {**l.line(), "done_after_s": left, "runs": ledger("loops", {k + "-200" for k in l.accepted}), "failed": failed(), "bad": left is None}


def stored(pod):
    if KIND: return None
    return int(sh("sudo", "du", "-sm", sh("docker", "inspect", "-f", "{{range .Mounts}}{{if eq .Destination \"/app/data\"}}{{.Source}}{{end}}{{end}}", pod.name)).split()[0] if DB == "sqlite" else sh("docker", "exec", pg.name, "psql", "-h", "127.0.0.1", "-p", PG, "-U", "bench", "-Atc", "select pg_database_size('bench')>>20"))


def wait_loops(pod, act=None):
    """10 runs of 100 KB that go round a loop 60 times, with a wait of a second in each"""
    nodes = [hook("l", "immediate"), js("make", "return Array.from({length: 60}, (_, i) => ({json: {i}}))"), n("loop", "loop", {"batchSize": 1, "maxIterations": 1000}), sets("b", seen=ex("$json.i * 2")), wait(1),
             js("sum", "return [{json: {count: items.length}}]"), tell("wait_loops", "$('in').first().json.body.key + '-' + $json.count")]
    links = [link("in", "main", "make"), link("make", "main", "loop"), link("loop", "loop", "b"), link("b", "main", "wait"), link("wait", "main", "loop"), link("loop", "done", "sum"), link("sum", "main", "tell")]
    _, p = save(doc("wloop", nodes, links))
    l = Load().go(p, 10, 60, total=10, body=lambda k: {"key": k, "text": "x" * 100_000}).join()
    if act:
        for _ in range(3): time.sleep(15); act()
        ready()
    left = settle(290)
    return {**l.line(), "done_after_s": left, "stored_mb": stored(pod), "runs": ledger("wait_loops", {k + "-60" for k in l.accepted}, act == pod.kill), "failed": failed(), "bad": left is None}


@scenario
def wait_loops_here(pod):
    """10 runs of 100 KB that go round a loop 60 times, with a wait in each"""
    return wait_loops(pod)


@scenario
def wait_loops_killed(pod):
    """the same, and the server is killed three times"""
    return wait_loops(pod, pod.kill)


@scenario
def wait_loops_moved(pod):
    """the same, and the server is stopped and started three times"""
    return wait_loops(pod, pod.move)


@scenario
def scripts(pod):
    """40 callers of a Code step beside a heavy script and small webhooks"""
    _, p = save(doc("code", [hook("c"), js("rows", ROWS % 200), js("work", "return [{json: {key: $('in').first().json.body.key, n: items.map(i => i.json.name.toUpperCase()).sort().length}}]")]))
    _, h = save(doc("heavy", [hook("h"), js("p", "let c = 0; for (let n = 2; n < 60000; n++) { let p = true; for (let d = 2; d * d <= n; d++) if (n % d === 0) { p = false; break } if (p) c++ } return [{json: {c}}]")]))
    _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    a, b, c = Load().go(p, 40, 25, check=lambda t, k: k in t, timeout=120), Load().go(h, 2, 25, timeout=120), Load().go(s, 5, 25, rate=20)
    for x in (a, b, c): x.join()
    wrong = {k: v for x in (a, b, c) for k, v in x.status.items() if k != 200}
    return {"code": a.line(), "heavy": b.line(), "small": c.line(), "bad": bool(wrong)}


@scenario
def files(pod):
    """files of 5 MB sent in, a CSV of 5,000 rows made and read, a file of 20 MB fetched, all side by side"""
    _, up = save(doc("up", [n("in", "apiEndpoint", {"method": "POST", "version": "v1", "path": "/up", "authentication": "none", "responseMode": "lastNode", "options": {}}), sets("a", got=True)]))
    _, csv = save(doc("csv", [hook("csv"), js("rows", ROWS % 5000), n("w", "convertToFile", {"operation": "csv"}), n("r", "extractFromFile", {"operation": "csv"}), n("l", "limit", {"maxItems": 1})]))
    _, get = save(doc("get", [hook("get"), n("g", "httpRequest", {"method": "GET", "url": f"{STUBURL}/file?mb=20", "responseFormat": "file", "requestTimeoutSeconds": 100}), sets("a", x=1)]))
    blob = os.urandom(5 << 20)
    def upload(l):
        c = Client(timeout=120)
        for _ in range(5):
            try: s, t = c("POST", up, blob, {"content-type": "application/octet-stream"})
            except Exception as e: s, t = type(e).__name__, str(e)
            with l.lock:
                l.status[s] += 1
                if s != 200: l.example.setdefault(str(s), t[:300])
    u = Load(); T = [threading.Thread(target=upload, args=(u,)) for _ in range(6)]
    for t in T: t.start()
    a, b = Load().go(csv, 4, 25, timeout=120), Load().go(get, 3, 25, timeout=120)
    for t in T: t.join()
    a.join(); b.join()
    return {"upload": u.line(), "csv": a.line(), "fetch": b.line(), "failed": failed()}


@scenario
def uploads(pod):
    """files of 5 MB sent in, six at once, at the default limits"""
    _, up = save(doc("up", [n("in", "apiEndpoint", {"method": "POST", "version": "v1", "path": "/up", "authentication": "none", "responseMode": "lastNode", "options": {}}), sets("a", got=True)]))
    blob, l = os.urandom(5 << 20), Load(); end = time.time() + 25
    def upload():
        c = Client(timeout=120)
        while time.time() < end:
            t = time.time()
            try: s, x = c("POST", up, blob, {"content-type": "application/octet-stream"})
            except Exception as e: s, x = type(e).__name__, str(e)
            with l.lock:
                l.status[s] += 1; l.took.append(time.time() - t)
                if s != 200: l.example.setdefault(str(s), x[:300])
    T = [threading.Thread(target=upload) for _ in range(6)]
    for t in T: t.start()
    for t in T: t.join()
    return {"upload": l.line(), "failed": failed(), "bad": set(l.status) != {200}}


def sent_in(pod, files, nodes, callers, seconds=25):
    """a file sent to an endpoint again and again by so many callers, and worked on by the nodes"""
    _, up = save(doc("in", [n("in", "apiEndpoint", {"method": "POST", "version": "v1", "path": "/in" + str(time.time_ns()), "authentication": "none", "responseMode": "lastNode", "options": {}}), *nodes, sets("a", got=True)]))
    out = {}
    for name, blob in files.items():
        for many in callers:
            l, top = Load(), None; end = time.time() + seconds; pod.top = 0; had = pod.restarts()
            def send():
                c = Client(timeout=120)
                while time.time() < end:
                    t = time.time()
                    try: st, x = c("POST", up, blob, {"content-type": "application/octet-stream"})
                    except Exception as e: st, x = type(e).__name__, str(e); time.sleep(0.3)
                    with l.lock:
                        l.status[st] += 1; l.took.append(time.time() - t)
                        if st != 200: l.example.setdefault(str(st), x[:300])
            T = [threading.Thread(target=send) for _ in range(many)]
            for t in T: t.start()
            for t in T: t.join()
            ready(); out[f"{name} x{many}"] = {**{k: v for k, v in l.line().items() if k in ("answers", "p50", "max", "example")}, "peak": pod.top, "ended": pod.restarts() - had, "why": failed()[1][:200]}
    return out


class Mail(__import__("socketserver").StreamRequestHandler):
    """a mail server that keeps nothing"""
    def handle(self):
        say = lambda x: self.wfile.write(x.encode() + b"\r\n"); say("220 mail")
        while line := self.rfile.readline():
            c = line[:4].upper()
            if c == b"DATA":
                say("354 go on")
                while self.rfile.readline() not in (b".\r\n", b""): pass
                say("250 ok")
            elif c == b"QUIT": say("221 bye"); return
            else: say("250 ok")


@scenario
def files_out(pod):
    """files of 10 and 24 MB written, mailed, transcribed, and pictures for a model, one after another and four at once"""
    import socketserver
    class Mails(socketserver.ThreadingTCPServer): allow_reuse_address = daemon_threads = True
    mail = Mails(("0.0.0.0", PORT + 7), Mail); threading.Thread(target=mail.serve_forever, daemon=True).start()
    def cred(kind, fields): return {kind: api("POST", "/credentials", {"name": kind, "type": kind, "fields": fields, "allowedDomains": [HOST]})["id"]}
    key = cred("openAiApi", {"apiKey": "none"}); out = {}
    steps = {"write": ("application/octet-stream", (10, 24, 40), n("w", "readWriteFile", {"operation": "write", "fileName": "/f.bin", "dataPropertyName": "data"})),
             "email": ("application/pdf", (5, 10), n("m", "emailSend", {"fromEmail": "a@x.test", "toEmail": "b@x.test", "subject": "s", "text": "t", "options": {"fileAttachments": "data"}}, credentials=cred("smtp", {"host": HOST, "port": str(PORT + 7), "secure": "false"}))),
             "audio": ("audio/mpeg", (10, 24), n("t", "openAi", {"resource": "audio", "operation": "transcribe", "modelId": "whisper-1", "baseUrl": f"{STUBURL}/x"}, credentials=key)),
             "picture": ("image/jpeg", (5,), n("p", "openAi", {"resource": "image", "operation": "analyze", "text": "x", "modelId": "m", "baseUrl": f"{STUBURL}/model"}, credentials=key))}
    for name, (kind, sizes, step) in steps.items():
        _, up = save(doc("in", [n("in", "apiEndpoint", {"method": "POST", "version": "v1", "path": "/in" + str(time.time_ns()), "authentication": "none", "responseMode": "lastNode", "options": {}}), step, sets("got", got=True)]))
        for mb in sizes:
            blob = os.urandom((mb << 20) - 1000)
            for many, each in ((1, 3), (4, 3)):
                l = Load(); pod.top = 0; had = pod.restarts()
                def send():
                    c = Client(timeout=60)
                    for _ in range(each):
                        t = time.time()
                        try: st, x = c("POST", up, blob, {"content-type": kind})
                        except Exception as e: st, x = type(e).__name__, str(e); time.sleep(0.3)
                        with l.lock:
                            l.status[st] += 1; l.took.append(time.time() - t)
                            if st != 200: l.example.setdefault(str(st), x[:300])
                T = [threading.Thread(target=send) for _ in range(many)]
                for t in T: t.start()
                for t in T: t.join()
                ready(); out[f"{name} {mb} MB x{many}"] = {**{k: v for k, v in l.line().items() if k in ("answers", "p50", "max", "example")}, "peak": pod.top, "ended": pod.restarts() - had, "why": failed()[1][:200]}
    mail.shutdown(); mail.server_close()
    return out


@scenario
def pictures(pod):
    """photos of a phone and a screenshot made smaller, one after another and four at once"""
    import io; from PIL import Image
    def photo(w, h, f):
        small = Image.effect_noise((w // 16, h // 16), 60).convert("RGB").resize((w, h)); b = io.BytesIO(); small.save(b, f, quality=85); return b.getvalue()
    files = {"2 megapixels": photo(1600, 1200, "JPEG"), "12 megapixels": photo(4032, 3024, "JPEG")}
    return sent_in(pod, files, [n("e", "editImage", {"operation": "resize", "width": 800, "height": 800})], (1, 4), 15)


@scenario
def archives(pod):
    """a ZIP archive with three files of 15 MB, unpacked, one after another and four at once"""
    import io, zipfile
    b = io.BytesIO(); z = zipfile.ZipFile(b, "w", zipfile.ZIP_DEFLATED)
    for i in range(3): z.writestr(f"f{i}.csv", (f"{i},name,some text\n" * 850000)[:15 << 20])
    z.close(); return sent_in(pod, {"zip": b.getvalue()}, [n("e", "compression", {"operation": "decompress"})], (1, 4), 15)


@scenario
def spreadsheets(pod):
    """an Excel file with 5,000 and one with 30,000 rows, read, one after another and four at once"""
    import io, openpyxl
    def book(rows):
        w = openpyxl.Workbook(write_only=True); s = w.create_sheet("a"); s.append(["sku", "qty", "name", "note"])
        for i in range(rows): s.append([f"sku-{i}", i, f"product {i}", "x" * 40])
        b = io.BytesIO(); w.save(b); return b.getvalue()
    return sent_in(pod, {"5,000 rows": book(5000), "30,000 rows": book(30000)}, [n("e", "extractFromFile", {"operation": "xlsx"}), n("l", "limit", {"maxItems": 1})], (1, 4), 15)


@scenario
def book30(pod):
    import io, openpyxl
    w = openpyxl.Workbook(write_only=True); s = w.create_sheet("a"); s.append(["sku", "qty", "name", "note"])
    for i in range(30000): s.append([f"sku-{i}", i, f"product {i}", "x" * 40])
    b = io.BytesIO(); w.save(b)
    return sent_in(pod, {"30,000 rows": b.getvalue()}, [n("e", "extractFromFile", {"operation": "xlsx"}), n("l", "limit", {"maxItems": 1})], (4,), 120)


@scenario
def csv30(pod):
    text = "sku,qty,name,note\n" + "".join(f"sku-{i},{i},product {i},{'x' * 40}\n" for i in range(30000))
    return sent_in(pod, {"30,000 rows csv": text.encode()}, [n("e", "extractFromFile", {"operation": "csv"}), n("l", "limit", {"maxItems": 1})], (4,), 120)


@scenario
def csv_set(pod):
    """CSV files of 30,000 rows whose rows go through Set with an expression on the file, from one caller and from four"""
    text = "id,name,email,amount\n" + "".join(f"{i},Customer {i},c{i}@example.com,{i * 7 % 1000}\n" for i in range(30000))
    return sent_in(pod, {"30,000 rows": text.encode()}, [n("e", "extractFromFile", {"operation": "csv"}), n("s", "set", {"include": "all", "assignments": {"f": ex("$('e').item.binary.data.fileName")}}), n("l", "limit", {"maxItems": 1})], (1, 4), 40)


@scenario
def csv_steps(pod):
    """CSV files of 10,000 rows that go through Set, a Code step, Set, a Wait and Set again, from one caller and from four"""
    text = "id,name,email,amount\n" + "".join(f"{i},Customer {i},c{i}@example.com,{i * 7 % 1000}\n" for i in range(10000))
    return sent_in(pod, {"10,000 rows": text.encode()}, [n("e", "extractFromFile", {"operation": "csv"}), sets("s1", total=ex("$json.amount * 2")), js("c", "return items.filter(i => i.json.total > 100)"), sets("s2", label=ex("$json.name + ' ' + $json.total")), wait(2), sets("s3", done=True), n("l", "limit", {"maxItems": 1})], (1, 4), 40)


@scenario
def summaries(pod):
    """a PDF of 8 MB with little text summarized by four callers with a model that takes 20 seconds, beside small runs and runs with 1,500 rows"""
    def pdf(mb):
        stream = b"BT /F1 12 Tf 72 720 Td (" + b"Quarterly revenue grew. " * 40 + b") Tj ET"
        objects = [b"<< /Type /Catalog /Pages 2 0 R >>", b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>", b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources<< /Font<< /F1 5 0 R >> >> >>",
                   b"<< /Length %d >>stream\n%s\nendstream" % (len(stream), stream), b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", b"<< /Length %d >>stream\n%s\nendstream" % ((mb << 20) - 2000, os.urandom((mb << 20) - 2000))]
        body, at = b"%PDF-1.4\n", []
        for i, o in enumerate(objects): at.append(len(body)); body += b"%d 0 obj%sendobj\n" % (i + 1, o)
        return body + b"xref\n0 7\n0000000000 65535 f \n" + b"".join(b"%010d 00000 n \n" % x for x in at) + b"trailer<< /Size 7 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % len(body)
    _, up = save(doc("sum", [n("in", "apiEndpoint", {"method": "POST", "version": "v1", "path": "/in" + str(time.time_ns()), "authentication": "none", "responseMode": "lastNode", "options": {}}),
                             n("s", "chainSummarization", {"operationMode": "nodeInputBinary", "summarizationMethod": "stuff"}) | {"typeVersion": 2}, n("model", "chatModel", {"model": "m", "baseUrl": f"{STUBURL}/model20", "stream": False})],
                      [link("in", "main", "s"), link("model", "model", "s", "model", "ai_languageModel")]))
    _, small = save(doc("small", [hook("small"), sets("a", x=1)]))
    _, rows = save(doc("rows", [hook("rows"), js("r", "return Array.from({length: 1500}, (_, i) => ({json: {i, a: 'x'.repeat(400)}}))"), sets("a", x=1), n("l", "limit", {"maxItems": 1})]))
    blob, s = pdf(8), Load(); end = time.time() + 75
    def send():
        c = Client(timeout=200)
        while time.time() < end:
            t = time.time()
            try: st, x = c("POST", up, blob, {"content-type": "application/pdf"})
            except Exception as e: st, x = type(e).__name__, str(e); time.sleep(0.3)
            with s.lock:
                s.status[st] += 1; s.took.append(time.time() - t)
                if st != 200: s.example.setdefault(str(st), x[:300])
    T = [threading.Thread(target=send) for _ in range(4)]
    for t in T: t.start()
    a, b = Load().go(small, 2, 75, rate=5, timeout=150), Load().go(rows, 2, 75, rate=1, timeout=150)
    for t in T: t.join()
    return {"summaries": s.line(), "small": a.join().line(), "rows": b.join().line(), "failed": failed()}


@scenario
def after_peak(pod):
    """four CSV imports of 10,000 rows with a Code step at once, then runs with 3,000 rows and a script 1, 10 and 60 seconds later"""
    text = "id,name,email,amount\n" + "".join(f"{i},Customer {i},c{i}@example.com,{i * 7 % 1000}\n" for i in range(10000))
    _, up = save(doc("in", [hook("big"), js("r", "return Array.from({length: %d}, (_, i) => ({json: {i, a: 'x'.repeat(300)}}))" % (4000 if MB < 256 else 10000)), sets("s1", b=1), js("c", "return items.filter(i => i.json.i > 5)"), n("l", "limit", {"maxItems": 1})]))
    _, mid = save(doc("mid", [hook("mid"), js("r", "return Array.from({length: 3000}, (_, i) => ({json: {i, a: 'x'.repeat(300)}}))"), sets("s1", b=1), js("c", "return items.filter(i => i.json.i > 5)"), n("l", "limit", {"maxItems": 1})]))
    idle = [Client()("POST", mid, {"key": f"i{i}"})[0] for i in range(5)]
    a = Load().go(up, 4, 20).join(); out = {"idle": idle, "peak_load": a.line()}
    for after in (1, 9, 50):
        time.sleep(after); t = time.time(); out[f"{after} s later"] = [Client()("POST", mid, {"key": f"{after}-{i}"})[0] for i in range(5)] + [round(time.time() - t, 1)]
    return {**out, "failed": failed()}


@scenario
def agent_pictures(pod):
    """an agent that is sent a photo of 3 MB, calls a tool and answers, for one caller, four and ten at once; the model takes 5 seconds each time"""
    _, up = save(doc("see", [n("in", "apiEndpoint", {"method": "POST", "version": "v1", "path": "/in" + str(time.time_ns()), "authentication": "none", "responseMode": "lastNode", "options": {}}),
                             n("agent", "agent", {"prompt": "What is it?"}), n("model", "chatModel", {"model": "m", "baseUrl": f"{STUBURL}/model5", "stream": False}),
                             n("work", "httpTool", {"toolName": "work", "toolDescription": "does the work", "method": "GET", "url": f"{STUBURL}/x"}), sets("got", got=True)],
                      [link("in", "main", "agent"), link("model", "model", "agent", "model", "ai_languageModel"), link("work", "tool", "agent", "tools", "ai_tool"), link("agent", "main", "got")]))
    blob, out = os.urandom((3 << 20) - 1000), {}
    for many in (1, 4, 10):
        l = Load(); pod.top = 0; had = pod.restarts()
        def send():
            c = Client(timeout=100)
            for _ in range(2):
                t = time.time()
                try: st, x = c("POST", up, blob, {"content-type": "image/jpeg"})
                except Exception as e: st, x = type(e).__name__, str(e); time.sleep(0.3)
                with l.lock:
                    l.status[st] += 1; l.took.append(time.time() - t)
                    if st != 200: l.example.setdefault(str(st), x[:300])
        T = [threading.Thread(target=send) for _ in range(many)]
        for t in T: t.start()
        for t in T: t.join()
        ready(); settle(120); out[f"x{many}"] = {**{k: v for k, v in l.line().items() if k in ("answers", "p50", "max", "example")}, "peak": pod.top, "ended": pod.restarts() - had, "why": failed()[1][:200]}
    return out


@scenario
def two_pods(pod):
    """two pods on one PostgreSQL with a shop's traffic to both, 300 runs that wait, and each pod killed once meanwhile"""
    other = Docker(pod.name + "-b"); other.start([e for e in pod.env if "SERVER_PORT" not in e] + [f"KILASFLOW_SERVER_PORT={PORT + 5}"])
    for _ in range(100):
        try:
            if Client(PORT + 5, 2)("GET", "/api/v1/ready")[0] == 200: break
        except Exception: pass
        time.sleep(.2)
    try:
        _, w = save(doc("later", [hook("later", "immediate"), wait(30), tell("later")])); go = mixed(60, "m"); time.sleep(3)  # the other pod hears of new workflows
        Load.ports = [PORT, PORT + 5]; waiting = Load().go(w, 10, 30, total=300, prefix="w").join(); loads = go()
        time.sleep(12); pod.kill(); time.sleep(18); other.kill()
        for l in loads.values(): l.join()
        ready(); left = settle(300); out = {k: {**l.line(), "runs": ledger(k, l.accepted, True)} for k, l in {**loads, "later": waiting}.items()}; f = failed()
        return {**out, "drained_s": left, "failed": f, "other_ended": other.restarts(), "other_kills": other.kills, "other_peak": other.top, "bad": left is None or bool(f[0]) or other.restarts() > 0}
    finally: Load.ports = [None]; other.end()


@scenario
def joined(pod):
    """two lists of 5,000 rows (2,000 below 256 MB) from a service joined by their id, sorted and put into one item, for one caller and four, beside small webhooks"""
    rows = 2000 if MB < 256 else 5000; get = lambda i: n(i, "httpRequest", {"method": "GET", "url": f"{STUBURL}/rows?n={rows}"})
    _, p = save(doc("join", [hook("join"), get("a"), get("b"), n("sa", "splitOut", {"fieldToSplitOut": "rows"}), n("sb", "splitOut", {"fieldToSplitOut": "rows"}), n("m", "merge", {"mode": "combineByFields", "fieldsToMatch": "id"}),
                              n("g", "aggregate", {"aggregate": "aggregateAllItemData", "destinationFieldName": "all"}), js("c", "return [{json: {n: items[0].json.all.length}}]")],
                      [link("in", "main", "a"), link("in", "main", "b"), link("a", "main", "sa"), link("b", "main", "sb"), link("sa", "main", "m", "input1"), link("sb", "main", "m", "input2"), link("m", "main", "g"), link("g", "main", "c")]))
    _, small = save(doc("small", [hook("small"), sets("a", x=1)])); out = {}
    for many in (1, 4):
        pod.top = 0; had = pod.restarts(); s = Load().go(small, 2, 25, rate=5, timeout=60); l = Load().go(p, many, 25, timeout=60, check=lambda t, k: str(rows) in t).join(); s.join()
        out[f"x{many}"] = {**l.line(), "peak": pod.top, "ended": pod.restarts() - had, "why": failed()[1][:200]}; out[f"small beside x{many}"] = s.line()
    return out


@scenario
def sql_rows(pod):
    """20,000 rows (6,000 below 256 MB) read from a customer's PostgreSQL, changed and counted, for one caller and three, beside single rows written"""
    key = {"postgres": api("POST", "/credentials", {"name": "db", "type": "postgres", "fields": {"host": HOST, "port": str(PG), "database": "postgres", "user": "bench", "password": "x", "sslMode": "disable"}, "allowedDomains": [HOST]})["id"]}
    rows = 6000 if MB < 256 else 20000; query = lambda i, q: n(i, "postgres", {"operation": "executeQuery", "query": q, "maxRows": rows}, credentials=key) | {"typeVersion": 2}
    _, make = save(doc("make", [hook("make"), query("q", "CREATE TABLE IF NOT EXISTS notes (id serial primary key, body text)")])); st, x = Client()("POST", make, {"key": "a"})
    if st != 200: return {"bad": True, "make": [st, x[:300]], "why": failed()}
    _, p = save(doc("read", [hook("read"), query("q", f"SELECT g AS id, 'customer ' || g AS name, repeat('x', 100) AS note FROM generate_series(1, {rows}) g"), sets("s", y=ex("$json.id * 2")), js("c", "return [{json: {n: items.length}}]")]))
    _, w = save(doc("write", [hook("write"), query("q", "INSERT INTO notes (body) VALUES ('hello') RETURNING id")])); out = {}
    for many in (1, 3):
        pod.top = 0; had = pod.restarts(); s = Load().go(w, 2, 25, rate=5, timeout=60); l = Load().go(p, many, 25, timeout=60, check=lambda t, k: str(rows) in t).join(); s.join()
        out[f"x{many}"] = {**l.line(), "peak": pod.top, "ended": pod.restarts() - had, "why": failed()[1][:200]}; out[f"writes beside x{many}"] = s.line()
    return out


@scenario
def commits(pod):
    """a file of 15 MB committed to GitHub by six callers at once"""
    key = {"githubApi": api("POST", "/credentials", {"name": "g", "type": "githubApi", "fields": {"accessToken": "none", "server": STUBURL}, "allowedDomains": [HOST]})["id"]}
    step = n("g", "github", {"resource": "file", "operation": "create", "owner": "o", "repository": "r", "filePath": "a.bin", "binaryData": True, "binaryPropertyName": "data", "commitMessage": "m"}, credentials=key)
    return sent_in(pod, {"15 MB": os.urandom((15 << 20) - 1000)}, [step], (1, 6), 20)


@scenario
def csvs(pod):
    """a CSV of 5,000 rows made by a script, written and read again, four at once"""
    _, csv = save(doc("csv", [hook("csv"), js("rows", ROWS % 5000), n("w", "convertToFile", {"operation": "csv"}), n("r", "extractFromFile", {"operation": "csv"}), n("l", "limit", {"maxItems": 1})]))
    a = Load().go(csv, 4, 25, timeout=120).join(); return {"csv": a.line(), "failed": failed()}


@scenario
def fetches(pod):
    """a file of 7 MB fetched from a service, three at once, at the default limits"""
    _, get = save(doc("get", [hook("get"), n("g", "httpRequest", {"method": "GET", "url": f"{STUBURL}/file?mb=7", "responseFormat": "file", "requestTimeoutSeconds": 100}), sets("a", x=1)]))
    a = Load().go(get, 3, 25, timeout=120).join(); return {"fetch": a.line(), "failed": failed()}


@scenario
def files_default(pod):
    """uploads, CSVs and fetches side by side, at the default limits"""
    out = {}; T = [threading.Thread(target=lambda f=f: out.update(f(pod))) for f in (uploads, csvs, fetches)]
    for t in T: t.start()
    for t in T: t.join()
    return out


@scenario
def agents(pod):
    """25 chats at once with an agent that has a memory and a tool, on a model that takes a second"""
    nodes = [hook("chat"),
             n("agent", "agent", {"prompt": ex("$json.body.chatInput"), "systemMessage": "You help."}), n("model", "chatModel", {"model": "scripted", "baseUrl": f"{STUBURL}/model", "stream": False}),
             n("memory", "memoryBuffer", {"sessionIdType": "customKey", "sessionKey": ex("$json.body.sessionId")}), n("work", "httpTool", {"toolName": "work", "toolDescription": "does the work", "method": "GET", "url": f"{STUBURL}/x"})]
    links = [link("in", "main", "agent"), link("model", "model", "agent", "model", "ai_languageModel"), link("memory", "memory", "agent", "memory", "ai_memory"),
             link("work", "tool", "agent", "tools", "ai_tool")]
    _, p = save(doc("chat", nodes, links))
    l = Load().go(p, 25, 40, body=lambda k: {"sessionId": "s" + str(int(k.split("-")[1]) % 25), "chatInput": "halo " * 50}, check=lambda t, k: "Halo" in t, timeout=120).join()
    return {**l.line(), "failed": failed(), "bad": set(l.status) != {200}}


@scenario
def editor(pod):
    """five open editors that read lists, large runs and event streams while webhooks come in"""
    big, _ = save(doc("big", [n("m", "manual", {}), js("rows", ROWS % 3000), *(sets(f"s{i}", **{f"c{i}": 1}) for i in range(4))]), False)
    for i in range(30): save(doc(f"wf {i}", [hook(f"e{i}"), *(sets(f"a{j}", x="z" * 500) for j in range(20))]))
    for _ in range(3): api("POST", f"/workflows/{big}/run", {}, timeout=120)
    settle(60); runs = [r["id"] for r in api("GET", f"/executions?limit=3&workflowId={big}")["items"]]
    _, s = save(doc("small", [hook("s"), sets("a", x=1)])); l = Load().go(s, 5, 30, rate=50)
    paths = ["/", "/api/v1/workflows?limit=50", "/api/v1/executions?limit=50", f"/api/v1/workflows/{big}", "/api/v1/node-types", "/api/v1/overview", *(f"/api/v1/executions/{r}" for r in runs), *(f"/api/v1/executions/{r}/document" for r in runs)]
    e, end = Load(), time.time() + 30
    def look(k):
        c = Client(timeout=60); i = k
        while time.time() < end:
            p = paths[i % len(paths)]; i += 1; t = time.time()
            try: st, x = c("GET", p, raw=True)
            except Exception as err: st, x = type(err).__name__, b""
            with e.lock:
                e.status[st] += 1; e.took.append(time.time() - t)
                if st != 200: e.example.setdefault(f"{st} {p[:60]}", x[:200].decode(errors="replace"))
            time.sleep(.2)
    T = [threading.Thread(target=look, args=(k * 3,)) for k in range(5)]
    for t in T: t.start()
    for t in T: t.join()
    l.join()
    return {"editor": e.line(), "webhook": l.line(), "bad": set(l.status) != {200} or set(e.status) != {200}}


def mixed(seconds, prefix, scale=1):
    """a shop's traffic: orders, slow calls, short waits, scripts"""
    paths = {}
    paths["order"] = save(doc("order", [hook("order", "immediate"), sets("a", x=ex("$json.body.key")), tell("order")]))[1]
    paths["slow"] = save(doc("slow", [hook("slow", "immediate"), tell("slow", ms=1500)]))[1]
    paths["pause"] = save(doc("pause", [hook("pause", "immediate"), wait(8), tell("pause")]))[1]
    paths["script"] = save(doc("script", [hook("script", "immediate"), js("r", ROWS % 300), js("s", "return [{json: {n: items.length}}]"), tell("script")]))[1]
    def go(): return {k: Load().go(p, max(1, int(c * scale)), seconds, rate=r * scale, prefix=prefix, timeout=30) for (k, p), c, r in zip(paths.items(), (4, 2, 2, 2), (20, 2, 3, 3))}
    return go


def judge(loads, killed):
    left = settle(200); out = {k: {**l.line(), "runs": ledger(k, l.accepted, killed)} for k, l in loads.items()}
    f = failed()
    return {**out, "drained_s": left, "failed": f, "bad": left is None or bool(f[0])}


@scenario
def killed(pod):
    """the server is killed three times in the middle of a shop's traffic"""
    loads = mixed(45, "k")()
    for _ in range(3): time.sleep(12); pod.kill()
    for l in loads.values(): l.join()
    ready(); return judge(loads, True)


@scenario
def moved(pod):
    """the pod is stopped and started again twice, as in an update, in the middle of traffic"""
    loads = mixed(45, "m")(); times = []
    for _ in range(2): time.sleep(13); t = time.time(); pod.move(); ready(); times.append(round(time.time() - t, 1))
    for l in loads.values(): l.join()
    return {"away_s": times, **judge(loads, False)}


@scenario
def slow_service(pod):
    """60 runs that wait 20 seconds for a service, while small ones come in"""
    _, p = save(doc("slow", [hook("slow", "immediate"), tell("slow", ms=20000)])); _, s = save(doc("small", [hook("s"), sets("a", x=1)])); _, q = save(doc("queued", [hook("q", "immediate"), tell("queued")]))
    a = Load().go(p, 20, 60, total=60).join(); b, c = Load().go(s, 5, 30, rate=20), Load().go(q, 2, 30, rate=5); t = time.time()
    b.join(); c.join(); left = settle(200); got = heard("queued")
    return {"small": b.line(), "all_done_s": round(time.time() - t) if left is not None else None, "slow": ledger("slow", a.accepted), "queued": ledger("queued", c.accepted), "bad": left is None}


@scenario
def slow_many(pod):
    """400 runs with a small body and 60 with one of 5 MB that all wait 15 seconds for a service, beside small webhooks"""
    _, p = save(doc("slow", [hook("slow", "immediate"), tell("slow_many", ms=15000)])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    big = lambda k: {"key": k, "rows": [{"i": i, "name": f"customer {i}", "note": "x" * 300} for i in range(int(os.environ.get("ROWS5", "14500")))]}
    b = Load().go(s, 5, 60, rate=20); t = time.time()
    a = Load().go(p, 20, 60, total=int(os.environ.get("SMALL", "400"))).join(); top = pod.top; c = Load().go(p, 10, 120, total=60, prefix="b", body=big, timeout=100).join(); b.join(); left = settle(1500)
    return {"small_ones": a.line(), "peak_with_small_ones": top, "of_5_mb": c.line(), "webhook": b.line(), "all_done_s": round(time.time() - t) if left is not None else None, "runs": ledger("slow_many", a.accepted | c.accepted), "failed": failed(), "bad": left is None}


@scenario
def bodies(pod):
    """requests of 8 MB, ten at once"""
    _, p = save(doc("body", [hook("b"), js("n", "return [{json: {n: items[0].json.body.rows.length}}]")]))
    rows = json.dumps({"rows": [{"i": i, "name": f"customer {i}", "note": "x" * 100} for i in range(55000)]}).encode()
    l = Load().go(p, 10, 40, body=lambda k: rows, check=lambda t, k: "55000" in t, timeout=120).join()
    return {"body_mb": round(len(rows) / 1e6, 1), **l.line(), "failed": failed()}


@scenario
def raised_bodies(pod):
    """ten callers that send bodies of 2 MB for a minute, then of 5 MB, beside small webhooks"""
    out = {}; _, p = save(doc("body", [hook("b", "immediate"), sets("a", x=1)])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    for name, rows in (("2_mb", 5600), ("5_mb", 14500)):
        text = json.dumps({"rows": [{"i": i, "name": f"customer {i}", "note": "x" * 300} for i in range(rows)]}).encode(); was = pod.restarts()
        small = Load().go(s, 5, 60, rate=20); l = Load().go(p, 10, 60, body=lambda k: text).join(); small.join(); left = settle(200)
        out[name] = {**l.line(), "small": small.line()["answers"], "peak": pod.top, "ended": pod.restarts() - was, "settled": left is not None}
    return {**out, "failed": failed()}


@scenario
def steady_senders(pod):
    """8 callers that send webhooks of 1, 60, 100 and 300 KB without a pause, to a workflow that answers at once"""
    _, p = save(doc("now", [hook("n", "immediate"), sets("a", x=1)])); out = {}
    for size in (1, 60, 100, 300):
        text = json.dumps({"rows": [{"i": i, "note": "x" * 300} for i in range(size * 1000 // 325)]}).encode()
        was, pod.top = pod.restarts(), 0; l = Load().go(p, 8, 10, body=lambda k: text).join(); left = settle(200)
        out[f"{size}_kb"] = {**l.line(), "peak": pod.top, "ended": pod.restarts() - was, "drained_s": left}
    return {**out, "failed": failed()}


def senders(pod, during=None, killed=False, seconds=25):
    """8 callers that send webhooks of 100 KB without a pause, to a workflow that answers at once, calls another one and tells the outside; small answered webhooks beside them"""
    child, _ = save(doc("child", [n("start", "executeWorkflowTrigger", {}), sets("a", x=1)]))
    _, p = save(doc("large", [hook("large", "immediate"), n("call", "executeWorkflow", {"workflowId": {"__rl": True, "mode": "id", "value": child}}), tell("senders")])); _, q = save(doc("small", [hook("small"), sets("a", x=1)]))
    rows = [{"i": i, "note": "x" * 300} for i in range(300)]
    l = Load().go(p, 8, seconds, body=lambda k: {"key": k, "rows": rows}, timeout=30); b = Load().go(q, 2, seconds, rate=10, timeout=30)
    if during: time.sleep(8); during()
    l.join(); b.join(); ready(); left = settle(200)
    return {**l.line(), "small": b.line(), "drained_s": left, "runs": ledger("senders", l.accepted, killed), "failed": failed(), "bad": left is None}


@scenario
def senders_sub(pod):
    """nothing happens to the server while they send"""
    return senders(pod)


@scenario
def senders_one(pod):
    """the same with one run at once"""
    return senders(pod, seconds=6)


@scenario
def senders_away(pod):
    """PostgreSQL stands still for 10 seconds while they send"""
    def away(): sh("docker", "pause", pg.name); time.sleep(10); sh("docker", "unpause", pg.name)
    return senders(pod, away, seconds=35)


@scenario
def senders_killed(pod):
    """the server is killed while they send"""
    return senders(pod, pod.kill, True)


@scenario
def senders_moved(pod):
    """the server is stopped and started while they send"""
    return senders(pod, pod.move)


@scenario
def many_senders(pod):
    """bodies just below the default limit from 20, 50 and 100 callers, beside small webhooks"""
    out = {}; _, p = save(doc("body", [hook("b", "immediate"), sets("a", x=1)])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    text = json.dumps({"rows": [{"i": i, "name": f"customer {i}", "note": "x" * 300} for i in range(2700)]}).encode()
    for callers in (20, 50, 100):
        was = pod.restarts(); pod.top = pod.sockets = 0
        small = Load().go(s, 5, 25, rate=20); l = Load().go(p, callers, 25, body=lambda k: text).join(); small.join(); left = settle(200)
        out[f"x{callers}"] = {**l.line(), "small": small.line()["answers"], "peak": pod.top, "parts": getattr(pod, "parts", None), "sockets": getattr(pod, "sockets", None), "ended": pod.restarts() - was, "settled": left is not None}
    return {**out, "failed": failed()}


@scenario
def burst(pod):
    """30 large runs at once (12,000 rows, or 5,000 below 256 MB) after ordinary traffic"""
    _, s = save(doc("small", [hook("s"), sets("a", x=1)])); Load().go(s, 20, 8).join()
    w, _ = save(doc("big", [n("m", "manual", {}), js("rows", ROWS % (12000 if MB >= 256 else 5000)), *(sets(f"s{i}", **{f"c{i}": ex("$json.i")}) for i in range(3))]), False)
    said = collections.Counter()
    def go():
        try: said[Client(timeout=300)("POST", f"/api/v1/workflows/{w}/run", {})[0]] += 1
        except Exception as e: said[type(e).__name__] += 1
    T = [threading.Thread(target=go, daemon=True) for _ in range(30)]; t = time.time()
    for x in T: x.start()
    time.sleep(3); left = settle(400); c = collections.Counter()
    for st in ("succeeded", "failed", "cancelled"): c[st] = len(api("GET", f"/executions?limit=100&status={st}&workflowId={w}")["items"])
    return {"after_s": round(time.time() - t), "ends": dict(c), "said": {str(k): v for k, v in said.items()}, "why": failed()[1], "bad": left is None}


@scenario
def full_disk(pod):
    """the volume runs full in the middle of traffic and gets room again"""
    go = mixed(50, "f"); loads = go(); time.sleep(10)
    filler = pod.disk + "/filler"; subprocess.run(["sudo", "dd", "if=/dev/zero", "of=" + filler, "bs=1M"], capture_output=True); full = time.time(); time.sleep(15)
    answers = {k: dict(l.status) for k, l in loads.items()}
    subprocess.run(["sudo", "rm", "-f", filler]); time.sleep(1)
    for l in loads.values(): l.join()
    ready(); return {"while_full": {k: {str(a): b for a, b in v.items()} for k, v in answers.items()}, **judge(loads, False)}


@scenario
def slow_disk(pod):
    """a disk that writes 100 times a second"""
    loads = mixed(40, "d")()
    for l in loads.values(): l.join()
    return judge(loads, False)


@scenario
def database_away(pod):
    """PostgreSQL stands still for 40 seconds, then is stopped for 40"""
    loads = mixed(130, "b")(); time.sleep(10)
    sh("docker", "pause", pg.name); time.sleep(40); sh("docker", "unpause", pg.name); time.sleep(12)
    sh("docker", "stop", pg.name); time.sleep(40); sh("docker", "start", pg.name)
    for l in loads.values(): l.join()
    ready(); return judge(loads, False)


def away(pod, begin, finish, seconds):
    """steady traffic over a long outage: the memory before, in each minute of it, and after"""
    loads = mixed(seconds + 90, "o")(); time.sleep(15); before, pod.top = pod.top, 0; seen = []
    begin(); end = time.time() + seconds
    while time.time() < end: time.sleep(min(60, max(.1, end - time.time()))); seen.append(pod.top); pod.top = 0
    finish(); t = time.time()
    for l in loads.values(): l.join()
    after = pod.top; ready(); out = {"peak_before": before, "peak_each_minute": seen, "peak_after": after, **judge(loads, False)}
    pod.top = max(before, after, *seen); return out


@scenario
def long_away(pod):
    """PostgreSQL is gone for four minutes, or the SQLite volume is full for four"""
    if DB == "pg": return away(pod, lambda: sh("docker", "stop", pg.name), lambda: sh("docker", "start", pg.name), 240)
    filler = pod.disk + "/filler"
    return away(pod, lambda: subprocess.run(["sudo", "dd", "if=/dev/zero", "of=" + filler, "bs=1M"], capture_output=True), lambda: sh("sudo", "rm", "-f", filler), 240)


@scenario
def history(pod):
    """20,000 runs in the history: reading it, and a restart with it"""
    _, p = save(doc("h", [hook("h"), sets("a", x=1, text="t" * 1000)])); t = time.time()
    l = Load().go(p, 20, 240, total=20000).join(); made = round(time.time() - t)
    took = {}
    for path in ("/executions?limit=100", "/executions?limit=100&status=failed", "/overview", "/workflows?limit=50"):
        t = time.time(); api("GET", path, timeout=120); took[path] = round((time.time() - t) * 1000)
    t = time.time(); pod.move(); ready()
    return {"runs": len(l.accepted), "made_in_s": made, "read_ms": took, "restart_s": round(time.time() - t, 1), **l.line(), "bad": set(l.status) != {200}}


@scenario
def many_workflows(pod):
    """300 active workflows of 25 steps: saving them, using them all, a restart with them"""
    t = time.time(); paths = [save(doc(f"w{i}", [hook(f"m{i}"), *(sets(f"a{j}", x="z" * 200, y=ex("$json.x")) for j in range(24)), sets("end", key=ex("$('in').first().json.body.key"))]))[1] for i in range(300)]
    made = round(time.time() - t); l = Load(); end = time.time() + 20
    def one(k):
        c = Client(); r = random.Random(k); i = 0
        while time.time() < end:
            t = time.time(); key = f"{k}-{i}"; i += 1
            try: s, x = c("POST", r.choice(paths), {"key": key}); s = s if key in x else f"{s} wrong"
            except Exception as e: s, x = type(e).__name__, ""
            with l.lock:
                l.status[s] += 1; l.took.append(time.time() - t)
                if s != 200: l.example.setdefault(str(s), x[:200])
    T = [threading.Thread(target=one, args=(k,)) for k in range(10)]
    for t in T: t.start()
    for t in T: t.join()
    t = time.time(); pod.move(); ready()
    return {"saved_in_s": made, **l.line(), "restart_s": round(time.time() - t, 1), "bad": set(l.status) != {200}}


@scenario
def many_large_workflows(pod):
    """300 active workflows whose steps hold 100 KB of text each workflow, used at the same time"""
    paths = [save(doc(f"w{i}", [hook(f"m{i}"), *(sets(f"a{j}", x="z" * 4096, y=ex("$json.x.length")) for j in range(24)), sets("end", key=ex("$('in').first().json.body.key"))]))[1] for i in range(300)]
    l = Load(); end = time.time() + 20
    def one(k):
        c = Client(); r = random.Random(k); i = 0
        while time.time() < end:
            t = time.time(); key = f"{k}-{i}"; i += 1
            try: s, x = c("POST", r.choice(paths), {"key": key}); s = s if key in x else f"{s} wrong"
            except Exception as e: s, x = type(e).__name__, ""
            with l.lock: l.status[s] += 1; l.took.append(time.time() - t)
    T = [threading.Thread(target=one, args=(k,)) for k in range(10)]
    for t in T: t.start()
    for t in T: t.join()
    return {**l.line(), "bad": set(l.status) != {200}}


@scenario
def huge_workflows(pod):
    """100 active workflows of 1 MB each, called in turn, then by ten callers at once"""
    paths = [save(doc(f"w{i}", [hook(f"m{i}"), *(sets(f"a{j}", x=f"{i}" + "z" * 43000, y=ex("$json.x.length")) for j in range(24)), sets("end", key=ex("$('in').first().json.body.key"))]))[1] for i in range(100)]
    saved = pod.top; out = {"saved_peak": saved}
    for part, callers in (("in_turn", 1), ("ten_at_once", 10)):
        l = Load(); end = time.time() + 25; pod.top = 0
        def one(k):
            c = Client(); i = k * 10
            while time.time() < end:
                t = time.time(); key = f"{k}-{i}"; i += 1
                try: s, x = c("POST", paths[i % 100], {"key": key}); s = s if key in x else f"{s} wrong"
                except Exception as e: s, x = type(e).__name__, ""
                with l.lock:
                    l.status[s] += 1; l.took.append(time.time() - t)
                    if s != 200: l.example.setdefault(str(s), x[:200])
        T = [threading.Thread(target=one, args=(k,)) for k in range(callers)]
        for t in T: t.start()
        for t in T: t.join()
        out[part] = {"peak": pod.top, "ended": pod.restarts(), **l.line(), "bad": set(l.status) != {200}}
    pod.top = max(pod.top, saved, out["in_turn"]["peak"])
    return out


@scenario
def huge_settings(pod):
    """100 active workflows with 1 MB in the settings of their steps, called in turn"""
    def one(i):
        d = doc(f"w{i}", [hook(f"m{i}"), *(sets(f"a{j}", y=1) for j in range(24)), sets("end", key=ex("$('in').first().json.body.key"))])
        for x in d["nodes"][1:]: x["settings"] = {**x.get("settings", {}), "notes": f"{i}" + "z" * 41000}
        return d
    paths = [save(one(i))[1] for i in range(100)]; l = Load(); end = time.time() + 25; c = Client(); i = 0
    while time.time() < end:
        t = time.time(); key = str(i); i += 1
        try: s, x = c("POST", paths[i % 100], {"key": key}); s = s if key in x else f"{s} wrong"
        except Exception as e: s, x = type(e).__name__, ""
        l.status[s] += 1; l.took.append(time.time() - t)
    return {**l.line(), "bad": set(l.status) != {200}}


@scenario
def children(pod):
    """a workflow called for each of 100 items, ten such runs at once, and one that fails with an error workflow"""
    child, _ = save(doc("child", [n("start", "executeWorkflowTrigger", {}), sets("a", double=ex("$json.i * 2"))]))
    errors, _ = save(doc("errors", [n("t", "errorTrigger", {}), tell("errors", "$execution.id")]))
    _, p = save(doc("parent", [hook("p", "immediate"), js("make", "return Array.from({length: 100}, (_, i) => ({json: {i}}))"), n("call", "executeWorkflow", {"workflowId": {"__rl": True, "mode": "id", "value": child}, "mode": "each"}),
                               js("n", "return [{json: {n: items.length}}]"), tell("children", "$('in').first().json.body.key + '-' + $json.n")]))
    bad = doc("bad", [hook("x", "immediate"), n("stop", "stopAndError", {"errorMessage": "on purpose"})]); bad["settings"] = {"errorWorkflow": errors}; _, x = save(bad)
    l, f = Load().go(p, 10, 60, total=30), Load().go(x, 4, 20, total=100); l.join(); f.join(); left = settle(240)
    told = heard("errors")
    return {**l.line(), "done_after_s": left, "runs": ledger("children", {k + "-100" for k in l.accepted}), "error_runs": len(told), "of": len(f.accepted), "bad": left is None or len(told) != len(f.accepted)}


@scenario
def dense_bodies(pod):
    """webhooks of just under 1 MB made of very many small values, ten at once, at the default limits"""
    _, p = save(doc("dense", [hook("d"), sets("a", key=ex("$json.body.key")), js("n", "return [{json: {n: items[0].json.body.v.length}}]")])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    b = Load().go(s, 2, 30, rate=10); out = {}
    for name, v, k in (("numbers", [1] * 330000, 330000), ("objects", [{"a": i % 10} for i in range(95000)], 95000)):
        rows = json.dumps({"key": "k", "v": v}, separators=(",", ":")).encode(); pod.top = 0
        out[name] = {"mb": round(len(rows) / 1e6, 2), **Load().go(p, 10, 14, body=lambda _: rows, check=lambda t, _: str(k) in t, timeout=120).join().line(), "peak": pod.top}
    b.join(); return {**out, "small": b.line(), "failed": failed(), "bad": set(b.status) != {200}}


@scenario
def big_answers(pod):
    """a service that answers with 5 MB of JSON, 20,000 rows, read by three runs at once, at the default limits"""
    _, p = save(doc("get", [hook("g"), n("call", "httpRequest", {"method": "GET", "url": f"{STUBURL}/rows?n=20000", "requestTimeoutSeconds": 100}), js("n", "return [{json: {n: items.length, r: (items[0].json.rows || []).length}}]")])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    b = Load().go(s, 2, 35, rate=10); a = Load().go(p, 3, 25, check=lambda t, k: "20000" in t, timeout=120).join(); b.join()
    return {"big": a.line(), "small": b.line(), "failed": failed(), "bad": set(b.status) != {200}}


@scenario
def connections(pod):
    """1,500 open connections that send nothing, 200 that send one byte a second, and ordinary webhooks beside them"""
    import socket
    _, p = save(doc("small", [hook("s"), sets("a", x=1)])); idle, slow, refused, before = [], [], 0, pod.top
    for i in range(1700):
        try:
            c = socket.create_connection((SERVER, PORT), 10)
            if i < 1500: c.sendall(b"GET /api/v1/health HTTP/1.1\r\nHost: x\r\n\r\n"); idle.append(c)
            else: c.sendall(f"POST {p} HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 500000\r\n\r\n{{".encode()); slow.append(c)
        except OSError: refused += 1
    l = Load().go(p, 5, 45, rate=50); end = time.time() + 45; shut = 0
    while time.time() < end:
        for c in list(slow):
            try: c.sendall(b" ")
            except OSError: slow.remove(c); shut += 1
        time.sleep(1)
    l.join()
    for c in idle + slow: c.close()
    return {**l.line(), "peak_before": before, "peak_after": pod.top, "refused": refused, "slow_ones_shut": shut, "bad": set(l.status) != {200}}


@scenario
def backlog(pod):
    """4,000 runs are queued when the server is killed: does it start with them, and are they all done?"""
    _, p = save(doc("q", [hook("q", "immediate"), js("a", "return [{json: {t: 'x'.repeat(3000)}}]"), tell("backlog", ms=300)]))
    l = Load().go(p, 40, 60, total=4000).join(); q = statuses(); t = time.time(); pod.kill(); up = ready(); s = Load().go("/api/v1/health", 1, 10, method="GET").join(); left = settle(600)
    return {**l.line(), "queued_at_kill": q, "up_after_s": up, "health": s.line(), "all_done_s": round(time.time() - t) if left is not None else None, "runs": ledger("backlog", l.accepted, True), "failed": failed(), "bad": left is None}


@scenario
def health(pod):
    """how long the health and ready checks take while the server is as busy as it can be (Kubernetes gives up after 1 s by default)"""
    _, c = save(doc("code", [hook("c"), js("rows", ROWS % 1000), js("work", "return [{json: {n: items.map(i => i.json.name.toUpperCase()).sort().length}}]")])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    _, h = save(doc("heavy", [hook("h"), js("p", "let c = 0; for (let n = 2; n < 60000; n++) { let p = true; for (let d = 2; d * d <= n; d++) if (n % d === 0) { p = false; break } if (p) c++ } return [{json: {c}}]")]))
    a, b, z = Load().go(c, 20, 40, timeout=120), Load().go(s, 20, 40), Load().go(h, 3, 40, timeout=120); out = {}
    probes = {k: Load().go("/api/v1/" + k, 1, 40, rate=2, method="GET", timeout=30) for k in ("health", "ready")}
    for x in (a, b, z, *probes.values()): x.join()
    for k, x in probes.items(): out[k] = {**x.line(), "over_1_s": len([v for v in x.took if v > 1])}
    return {**out, "code": a.line(), "small": b.line(), "heavy": z.line(), "bad": any(set(x.status) != {200} for x in probes.values()) or any(v["over_1_s"] for v in out.values())}


@scenario
def cleaning_up(pod):
    """16 minutes of runs of 20 KB with old runs deleted after a minute: the server deletes 20,000 of them at once, a quarter of an hour after its start"""
    _, p = save(doc("p", [hook("p", "immediate"), sets("a", t="y" * 20000), tell("cleaning_up")])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    first = (Load().go(p, 5, 780, rate=25, prefix="a"), Load().go(s, 2, 780, rate=10))
    for x in first: x.join()
    before, pod.top = pod.top, 0; then = (Load().go(p, 5, 190, rate=25, prefix="b"), Load().go(s, 2, 190, rate=10))
    for x in then: x.join()
    left = settle(120); n, cursor = 0, ""
    while n < 40000:
        page = api("GET", f"/executions?limit=100{'&cursor=' + cursor if cursor else ''}"); n += len(page["items"]); cursor = page.get("nextCursor")
        if not cursor: break
    accepted = first[0].accepted | then[0].accepted
    return {"before": first[0].line(), "small_before": first[1].line(), "peak_before": before, "while_deleting": then[0].line(), "small_while_deleting": then[1].line(), "runs": ledger("cleaning_up", accepted), "left_after": n, "failed": failed(), "bad": left is None or n > 8000 or any(set(x.status) != {200} for x in first + then)}


@scenario
def clearing_large(pod):
    """13 minutes of runs of nearly 1 MB with old runs deleted after a minute: the server deletes about 400 of them at once, a quarter of an hour after its start"""
    _, p = save(doc("p", [hook("p", "immediate"), sets("a", x=1), sets("b", y=2), tell("clearing_large")])); _, s = save(doc("small", [hook("s"), sets("a", x=1)]))
    text = "x" * 900_000; first = (Load().go(p, 2, 780, rate=.5, prefix="a", body=lambda k: {"key": k, "text": text}), Load().go(s, 2, 780, rate=10))
    for x in first: x.join()
    before, pod.top = pod.top, 0; then = (Load().go(p, 2, 190, rate=.5, prefix="b", body=lambda k: {"key": k, "text": text}), Load().go(s, 2, 190, rate=10))
    for x in then: x.join()
    left = settle(120); n, cursor = 0, ""
    while n < 40000:
        page = api("GET", f"/executions?limit=100{'&cursor=' + cursor if cursor else ''}"); n += len(page["items"]); cursor = page.get("nextCursor")
        if not cursor: break
    accepted = first[0].accepted | then[0].accepted
    return {"before": first[0].line(), "small_before": first[1].line(), "peak_before": before, "while_deleting": then[0].line(), "small_while_deleting": then[1].line(), "runs": ledger("clearing_large", accepted), "left_after": n, "failed": failed(), "bad": left is None or n > 4000 or any(set(x.status) != {200} for x in first + then)}


@scenario
def far_database(pod):
    """PostgreSQL 10 ms away, as in another data center: a shop's traffic"""
    loads = mixed(45, "r")()
    for l in loads.values(): l.join()
    _, p = save(doc("small", [hook("s"), sets("a", x=1)])); l = Load().go(p, 10, 10).join()
    return {"webhooks_10_callers": l.line(), **judge(loads, False)}


@scenario
def few_connections(pod):
    """a PostgreSQL that allows 15 connections, fewer than the server's 19: a shop's traffic"""
    loads = mixed(45, "c")()
    for l in loads.values(): l.join()
    return judge(loads, False)


@scenario
def tiny_cpu(pod):
    """a shop's traffic at a quarter of it, for a pod with very little CPU"""
    loads = mixed(60, "t", .25)()
    probe = Load().go("/api/v1/health", 1, 60, rate=1, method="GET").join()
    for l in loads.values(): l.join()
    return {"health": probe.line(), **judge(loads, False)}


@scenario
def tables(pod):
    """three CSV files of 15 MB (95,000 rows; FILES, FILE_MB) put into data tables at once, then the tables' own API, whole tables read by workflows, and exports"""
    text = "sku,qty,note\n" + "".join(f"sku-{i},{i % 100},{'x' * 145}\n" for i in range(95000)); blob = text.encode()[:int(os.environ.get("FILE_MB", "15")) << 20]; F = int(os.environ.get("FILES", "3")); blob = blob[:blob.rindex(b"\n") + 1]; rows = blob.count(b"\n") - 1
    ids = [api("POST", "/datastores", {"name": f"stock {i}", "columns": [{"name": "sku", "type": "string"}, {"name": "qty", "type": "number"}, {"name": "note", "type": "string"}]})["id"] for i in range(3)]
    _, s = save(doc("small", [hook("s"), sets("a", x=1)])); b = Load().go(s, 2, 60, rate=20); said = {}; t = time.time()
    def bring(i):
        try:
            for again in range(40):
                code, x = Client(timeout=200)("POST", f"/api/v1/datastores/{ids[i]}/rows/import?async=true", blob, {"content-type": "text/csv"})
                if code not in (429, 503): break
                time.sleep(3)
            if code != 202: said[i] = f"{code} {x[:200]}"; return
            job = json.loads(x)["id"]
            while time.time() - t < 280:
                j = api("GET", f"/datastores/{ids[i]}/rows/import/{job}")
                if j["state"] in ("succeeded", "failed"): said[i] = [j["state"], round(time.time() - t), again] + ([json.dumps(j)[:300]] if j["state"] == "failed" else []); return
                time.sleep(1)
            said[i] = "never done"
        except Exception as e: said[i] = f"{type(e).__name__} {e}"[:200]
    T = [threading.Thread(target=bring, args=(i,)) for i in range(F)]
    for x in T: x.start()
    for x in T: x.join()
    b.join(); top, pod.top = pod.top, 0; out = {"rows": rows, "imports": said, "small": b.line(), "peak_import": top}
    for i in ids[:F]: said[i[-4:]] = api("GET", f"/datastores/{i}/rows/count")["count"]
    d = api("GET", f"/datastores/{ids[0]}/endpoint-workflow?resource=stock&version=v1&authentication=none")["document"]; w = api("POST", "/workflows", d); w = w.get("id") or w["workflow"]["id"]; api("POST", f"/workflows/{w}/activate", {})
    base = re.search(r'/(?:endpoints|webhook|api)[^"\\]*?/v1/stock', json.dumps(api("GET", f"/workflows/{w}/webhooks")))[0]
    l, m = Load().go(base + "?limit=50", 8, 20, method="GET"), Load().go(base, 2, 20, body=lambda k: {"sku": k, "qty": 1, "note": "new"}); l.join(); m.join()
    out.update(lists=l.line(), inserts=m.line(), peak_api=pod.top); pod.top = 0
    _, a = save(doc("all", [hook("all"), n("get", "datastore", {"resource": "row", "operation": "get", "dataTableId": {"__rl": True, "mode": "id", "value": ids[0]}, "returnAll": True}), js("n", "return [{json: {n: items.length}}]")]))
    e = Load().go(f"/api/v1/datastores/{ids[min(1, F - 1)]}/rows/export", 2, 20, method="GET", check=lambda t, k: t.count("\n") > 1000, timeout=120); g = Load().go(a, 3, 20, timeout=120); s2 = Load().go(s, 2, 20, rate=20)
    for x in (e, g, s2): x.join()
    out.update(exports=e.line(), whole_table=g.line(), small_then=s2.line(), peak_whole=pod.top, failed=failed()); pod.top = max(top, pod.top, out["peak_api"])
    return {**out, "bad": set(b.status) != {200} or set(l.status) != {200} or set(e.status) != {200} or any(str(v).startswith("never") for v in said.values())}


@scenario
def drift(pod):
    """hours (LIGHT minutes) of light use, with a large import and a run with a script every two minutes: does the server turn away more over time?"""
    minutes = float(os.environ.get("LIGHT", "30")); loads = mixed(minutes * 60, "u", float(os.environ.get("RATE", ".25")))()
    text = "id,name,email,amount\n" + "".join(f"{i},Customer {i},c{i}@example.com,{i * 7 % 1000}\n" for i in range(3000 if MB < 256 else 8000))
    _, up = save(doc("import", [n("in", "apiEndpoint", {"method": "POST", "version": "v1", "path": "/in" + str(time.time_ns()), "authentication": "none", "responseMode": "lastNode", "options": {}}), n("e", "extractFromFile", {"operation": "csv"}), sets("s1", total=ex("$json.amount * 2")), wait(2), sets("s3", done=True), n("l", "limit", {"maxItems": 1})]))
    _, mid = save(doc("mid", [hook("mid"), js("r", "return Array.from({length: 3000}, (_, i) => ({json: {i, a: 'x'.repeat(300)}}))"), sets("s1", b=1), js("c", "return items.filter(i => i.json.i > 5)"), n("l", "limit", {"maxItems": 1})]))
    end, parts = time.time() + minutes * 60, []
    while time.time() < end:
        pod.top, c, part = 0, collections.Counter(), []
        for _ in range(5):
            t = time.time()
            for name, path, body, h in (("import", up, text.encode(), {"content-type": "application/octet-stream"}), ("script", mid, {"key": "a"}, None)):
                began = time.time()
                try: st = Client(timeout=100)("POST", path, body, h)[0]
                except Exception as e: st = type(e).__name__
                c[f"{name} {st}"] += 1; part.append(round(time.time() - began, 1))
            time.sleep(max(0, float(os.environ.get("GAP", "120")) - (time.time() - t)))
        parts.append({**c, "slowest": max(part), "peak": pod.top, "ended": pod.restarts()}); print("PART", json.dumps(parts[-1]), flush=True)
    for l in loads.values(): l.join()
    return {"parts": parts, **judge(loads, False)}


@scenario
def light_use(pod):
    """hours of light use (LIGHT minutes): does it grow?"""
    minutes = float(os.environ.get("LIGHT", "30")); loads = mixed(minutes * 60, "u", float(os.environ.get("RATE", ".25")))(); seen = []
    clock, _ = save(doc("clock", [n("c", "schedule", {"cron": "* * * * *"}), tell("clock", "$execution.id")]))
    end = time.time() + minutes * 60; pod.top = 0
    while time.time() < end: time.sleep(min(minutes * 6, 600)); seen.append(pod.top); pod.top = 0
    for l in loads.values(): l.join()
    pod.top = max(seen); return {"peak_by_part": seen, "clock": len(heard("clock")), **judge(loads, False)}


@scenario
def upgrade(pod):
    """0.1.0 with a large history (HISTORY runs of 60 KB) replaced by the new version, with the size's memory"""
    _, p = save(doc("h", [hook("h"), sets("a", x=1), sets("b", y=2), sets("c", z=3)])); _, w = save(doc("w", [hook("w", "immediate"), wait(200), tell("upgrade")]))
    l = Load().go(p, 20, 400, total=int(os.environ.get("HISTORY", "20000")), body=lambda k: {"key": k, "text": "x" * 15000}).join()
    v = Load().go(w, 5, 60, total=50).join(); settle(60, waiting=False)
    size = sh("du", "-sm", pod.data).split()[0] if DB == "sqlite" else sh("docker", "exec", pg.name, "psql", "-h", "127.0.0.1", "-p", PG, "-U", "bench", "-Atc", "select pg_database_size('bench')>>20")
    sh("docker", "stop", "-t", "30", pod.name); pod.stop_watch = True; time.sleep(.2); pod.stop_watch, pod.top, pod.kills, pod.last = False, 0, 0, 0
    pod.start(pod.env, (), pod.data + ":/app/data" if DB == "sqlite" else None); up = ready(600); top = pod.top
    a = Load().go(p, 5, 10, rate=20).join(); t = time.time(); api("GET", "/executions?limit=100"); listed = round((time.time() - t) * 1000); left = settle(280)
    return {"history": len(l.accepted), "made": l.line(), "database_mb": int(size), "ready_after_s": up, "peak_while_starting": top, "after": a.line(), "list_ms": listed, "waits": ledger("upgrade", v.accepted), "bad": left is None or set(a.status) != {200}}


def ready(limit=90):
    t = time.time()
    while time.time() - t < limit:
        try:
            if Client(timeout=2)("GET", "/api/v1/ready")[0] == 200: return round(time.time() - t, 1)
        except Exception: pass
        time.sleep(.05)
    raise RuntimeError("never ready")


class Postgres:
    name = f"day-pg-{PORT}"

    most = 200
    def start(self):
        sh("docker", "rm", "-fv", self.name)
        sh("docker", "run", "-d", "--name", self.name, "--network", "host", "-e", "POSTGRES_USER=bench", "-e", "POSTGRES_HOST_AUTH_METHOD=trust", "postgres:17-alpine", "-c", f"port={PG}", "-c", f"max_connections={self.most}", "-c", "listen_addresses=*", check=True)
        for _ in range(100):
            if "1 row" in sh("docker", "exec", self.name, "psql", "-h", "127.0.0.1", "-p", PG, "-U", "bench", "-c", "select 1"): return
            time.sleep(.3)
        raise RuntimeError("postgres")

    def end(self): sh("docker", "rm", "-fv", self.name)


def main():
    names = WANTED or [k for k in S if k not in ("light_use", "upgrade", *os.environ.get("SKIP", "").split(","))]
    for name in names:
        if name in ("database_away", "far_database", "few_connections", "two_pods", "sql_rows", "senders_away") and DB != "pg" or name == "two_pods" and KIND or name == "upgrade" and KIND or name == "long_away" and KIND or name in ("full_disk", "slow_disk") and (DB != "sqlite" or KIND): continue
        with __import__("socket").socket() as free:  # one that an ended round left would remember its runs
            free.setsockopt(1, 2, 1); free.bind(("", STUB))
        stub = subprocess.Popen([sys.executable, HERE + "/stub.py", str(STUB)]); pod = (Kube if KIND else Docker)(f"day-{PORT}"); out = {}; far = None
        t = time.time(); AGAIN.clear()
        try:
            env = ["KILASFLOW_AUTH_ENABLED=false", f"KILASFLOW_SERVER_PORT={PORT}", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=1000000", f"KILASFLOW_OUTBOUND_ALLOWED_HOSTS={HOST}", f"KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS={HOST}:{STUB}", *os.environ.get("PODENV", "").split()]
            run, data = [], None
            pg.most = 18 if name == "few_connections" else 200; far = subprocess.Popen([sys.executable, HERE + "/far.py", str(PORT + 3), str(PG), "5"]) if name == "far_database" else None
            if DB == "pg": pg.start(); env += ["KILASFLOW_DATABASE_DRIVER=postgres", f"KILASFLOW_DATABASE_DSN=postgres://bench@{HOST}:{PORT + 3 if far else PG}/bench?sslmode=disable"]
            if name == "full_disk" or name == "long_away" and DB == "sqlite":
                pod.disk = f"/tmp/day-disk-{PORT}"; sh("sudo", "umount", pod.disk); os.makedirs(pod.disk, exist_ok=True)
                if name == "long_away":  # room for all its runs, and not in the container's memory
                    image = pod.disk + ".img"; sh("truncate", "-s", "400M", image); sh("mkfs.ext4", "-q", "-F", "-m", "0", image, check=True)
                    sh("sudo", "mount", "-o", "loop", image, pod.disk, check=True); sh("sudo", "chmod", "0777", pod.disk)
                else: sh("sudo", "mount", "-t", "tmpfs", "-o", "size=60m,mode=0777", "tmpfs", pod.disk, check=True)
                data = pod.disk + ":/app/data"
            if name == "slow_disk":
                src = sh("findmnt", "-no", "SOURCE", "-T", "/var/lib/docker").split("[")[0]; dev = (sh("lsblk", "-no", "PKNAME", src).split() or [os.path.basename(src)])[0]
                if not os.path.exists("/dev/" + dev): dev = "mapper/" + os.path.basename(src)
                run = ["--device-write-iops", f"/dev/{dev}:100", "--device-read-iops", f"/dev/{dev}:200"]
            if name == "files": env += ["KILASFLOW_OUTBOUND_MAX_RESPONSE_BYTES=33554432", "KILASFLOW_BINARY_MAX_BYTES=33554432"]
            if name == "files_out": env = [e for e in env if "PRIVATE_ENDPOINTS" not in e] + [f"KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS={HOST}:{STUB},{HOST}:{PORT + 7}", "KILASFLOW_BINARY_MAX_BYTES=67108864", "KILASFLOW_WEBHOOK_MAX_BODY_BYTES=67108864", "KILASFLOW_FILES_ROOT=/app/data/files", "KILASFLOW_ENCRYPTION_KEY=" + __import__("base64").b64encode(os.urandom(32)).decode()]
            if name in ("commits", "summaries"): env = [*env, "KILASFLOW_BINARY_MAX_BYTES=67108864", "KILASFLOW_WEBHOOK_MAX_BODY_BYTES=67108864", "KILASFLOW_ENCRYPTION_KEY=" + __import__("base64").b64encode(os.urandom(32)).decode()]
            if name == "sql_rows": env = [e for e in env if "PRIVATE_ENDPOINTS" not in e] + [f"KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS={HOST}:{STUB},{HOST}:{PG}", "KILASFLOW_ENCRYPTION_KEY=" + __import__("base64").b64encode(os.urandom(32)).decode()]
            if name in ("bodies", "slow_many", "raised_bodies"): env += ["KILASFLOW_WEBHOOK_MAX_BODY_BYTES=16777216"]
            if name == "senders_one": env += ["KILASFLOW_EXECUTION_MAX_CONCURRENT=1"]
            if name in ("cleaning_up", "clearing_large"): env += ["KILASFLOW_EXECUTION_RETENTION=1m"]
            if name == "upgrade":
                pod.env, pod.data = env, f"/var/tmp/day-data-{PORT}"; sh("sudo", "rm", "-rf", pod.data); os.makedirs(pod.data); os.chmod(pod.data, 0o777)
                pod.start(env, (), pod.data + ":/app/data", 2048, OLD)
            else: pod.start(env, run, data)
            started = ready()
            out = {"start_s": started, **S[name](pod)}
        except Exception as e: out = {**out, "bad": True, "error": f"{type(e).__name__}: {e}", "trace": traceback.format_exc()[-600:]}
        try: r = pod.restarts()
        except Exception: r = -1
        bad = '"bad": true' in json.dumps(out) or r or pod.kills
        print(json.dumps({"scenario": name, "where": "kubernetes" if KIND else "docker", "mb": MB, "cpus": CPUS, "db": DB, "finding": bool(bad), "server_ended": r, "kernel_kills": pod.kills, "peak_mb": pod.top, "read_again": len(AGAIN), **({"peak_parts": pod.parts, "sockets_mb": pod.sockets} if KIND else {}), "took_s": round(time.time() - t), **out}), flush=True)
        try:
            if bad: open(f"/tmp/day-{PORT}-{name}-{MB}-{CPUS}-{DB}.log", "w").write(pod.logs())
        except OSError as e: print("no log:", e, flush=True)
        pod.end(); stub.kill(); stub.wait(); far and far.kill()
        if DB == "pg": pg.end()
        if name == "full_disk" or name == "long_away" and DB == "sqlite": sh("sudo", "umount", pod.disk)


pg = Postgres()
main()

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
        self.id = sh("docker", "run", "-d", "--name", self.name, "--network", "host", "--restart", "on-failure:50", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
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
    kills, top = 0, 0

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
        self.k("rollout", "status", "deployment/day", "--timeout=120s"); threading.Thread(target=self.watch, daemon=True).start()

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
    def end(self): self.stop_watch = True; print(self.k("get", "pods"), self.ends, file=sys.stderr); self.k("delete", "deployment,service,pvc", "day", "--ignore-not-found")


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


def api(method, path, body=None, timeout=60, ok=True):
    s, t = Client(timeout=timeout)(method, "/api/v1" + path, body)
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
    def __init__(self): self.status, self.took, self.accepted, self.example, self.lock, self.last_ok, self.gap, self.at = collections.Counter(), [], set(), {}, threading.Lock(), None, 0, {}

    def go(self, path, callers=10, seconds=10, total=None, body=None, rate=None, timeout=60, prefix="k", method="POST", check=None):
        end, count = time.time() + seconds, iter(range(10 ** 9))
        def one():
            c = Client(timeout=timeout)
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
    if lost: out["lost_example"] = lost[:3]
    if twice: out["twice_example"] = dict(list(twice.items())[:2])
    if lost or (twice and not killed): out["bad"] = True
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
    a = Load().go(p, 20, 60, total=int(os.environ.get("SMALL", "400"))).join(); top = pod.top; c = Load().go(p, 10, 120, total=60, prefix="b", body=big, timeout=100).join(); b.join(); left = settle(900)
    return {"small_ones": a.line(), "peak_with_small_ones": top, "of_5_mb": c.line(), "webhook": b.line(), "all_done_s": round(time.time() - t) if left is not None else None, "runs": ledger("slow_many", a.accepted | c.accepted), "failed": failed(), "bad": left is None}


@scenario
def bodies(pod):
    """requests of 8 MB, ten at once"""
    _, p = save(doc("body", [hook("b"), js("n", "return [{json: {n: items[0].json.body.rows.length}}]")]))
    rows = json.dumps({"rows": [{"i": i, "name": f"customer {i}", "note": "x" * 100} for i in range(55000)]}).encode()
    l = Load().go(p, 10, 40, body=lambda k: rows, check=lambda t, k: "55000" in t, timeout=120).join()
    return {"body_mb": round(len(rows) / 1e6, 1), **l.line(), "failed": failed()}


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
def light_use(pod):
    """hours of light use (LIGHT minutes): does it grow?"""
    minutes = float(os.environ.get("LIGHT", "30")); loads = mixed(minutes * 60, "u", .25)(); seen = []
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

    def start(self):
        sh("docker", "rm", "-fv", self.name)
        sh("docker", "run", "-d", "--name", self.name, "--network", "host", "-e", "POSTGRES_USER=bench", "-e", "POSTGRES_HOST_AUTH_METHOD=trust", "postgres:17-alpine", "-c", f"port={PG}", "-c", "max_connections=200", "-c", "listen_addresses=*", check=True)
        for _ in range(100):
            if "1 row" in sh("docker", "exec", self.name, "psql", "-h", "127.0.0.1", "-p", PG, "-U", "bench", "-c", "select 1"): return
            time.sleep(.3)
        raise RuntimeError("postgres")

    def end(self): sh("docker", "rm", "-fv", self.name)


def main():
    names = WANTED or [k for k in S if k not in ("light_use", "upgrade", *os.environ.get("SKIP", "").split(","))]
    for name in names:
        if name == "database_away" and DB != "pg" or name == "upgrade" and KIND or name == "long_away" and KIND or name in ("full_disk", "slow_disk") and (DB != "sqlite" or KIND): continue
        stub = subprocess.Popen([sys.executable, HERE + "/stub.py", str(STUB)]); pod = (Kube if KIND else Docker)(f"day-{PORT}"); out = {}
        t = time.time()
        try:
            env = ["KILASFLOW_AUTH_ENABLED=false", f"KILASFLOW_SERVER_PORT={PORT}", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=1000000", f"KILASFLOW_OUTBOUND_ALLOWED_HOSTS={HOST}", f"KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS={HOST}:{STUB}", *os.environ.get("PODENV", "").split()]
            run, data = [], None
            if DB == "pg": pg.start(); env += ["KILASFLOW_DATABASE_DRIVER=postgres", f"KILASFLOW_DATABASE_DSN=postgres://bench@{HOST}:{PG}/bench?sslmode=disable"]
            if name == "full_disk" or name == "long_away" and DB == "sqlite":
                pod.disk = f"/tmp/day-disk-{PORT}"; sh("sudo", "umount", pod.disk); os.makedirs(pod.disk, exist_ok=True)
                if name == "long_away":  # room for all its runs, and not in the container's memory
                    image = pod.disk + ".img"; sh("truncate", "-s", "400M", image); sh("mkfs.ext4", "-q", "-F", "-m", "0", image, check=True)
                    sh("sudo", "mount", "-o", "loop", image, pod.disk, check=True); sh("sudo", "chmod", "0777", pod.disk)
                else: sh("sudo", "mount", "-t", "tmpfs", "-o", "size=60m,mode=0777", "tmpfs", pod.disk, check=True)
                data = pod.disk + ":/app/data"
            if name == "slow_disk":
                src = sh("findmnt", "-no", "SOURCE", "-T", "/var/lib/docker").split("[")[0]; dev = (sh("lsblk", "-no", "PKNAME", src).split() or [os.path.basename(src)])[0]
                run = ["--device-write-iops", f"/dev/{dev}:100", "--device-read-iops", f"/dev/{dev}:200"]
            if name == "files": env += ["KILASFLOW_OUTBOUND_MAX_RESPONSE_BYTES=33554432", "KILASFLOW_BINARY_MAX_BYTES=33554432"]
            if name in ("bodies", "slow_many"): env += ["KILASFLOW_WEBHOOK_MAX_BODY_BYTES=16777216"]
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
        print(json.dumps({"scenario": name, "where": "kubernetes" if KIND else "docker", "mb": MB, "cpus": CPUS, "db": DB, "finding": bool(bad), "server_ended": r, "kernel_kills": pod.kills, "peak_mb": pod.top, "took_s": round(time.time() - t), **out}), flush=True)
        if bad: open(f"/tmp/day-{PORT}-{name}-{MB}-{CPUS}-{DB}.log", "w").write(pod.logs())
        pod.end(); stub.kill()
        if DB == "pg": pg.end()
        if name == "full_disk" or name == "long_away" and DB == "sqlite": sh("sudo", "umount", pod.disk)


pg = Postgres()
main()

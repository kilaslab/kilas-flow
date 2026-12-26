"""Runs the "Small pods" values of the deployment page in a kind cluster. Test branch only."""
import collections, json, os, re, statistics, subprocess, sys, threading, time, urllib.error, urllib.request

SIZES = sys.argv[1:] or ["256Mi/500m", "128Mi/500m", "128Mi/none", "64Mi/250m"]
page = open("docs/src/content/docs/operate/deployment.md").read()
VALUES = re.search(r"## Small pods.*?```yaml\n(.*?)```", page, re.S)[1]


def sh(*a, stdin=None, ok=True):
    r = subprocess.run(a, input=stdin, capture_output=True, text=True)
    if ok and r.returncode:
        raise SystemExit(f"{a}: {r.stderr[-1500:]}")
    return r.stdout.strip()


def k(*a, **kw):
    return sh("kubectl", *a, **kw)


NODE = json.loads(k("get", "nodes", "-o", "json"))["items"][0]["status"]["addresses"][0]["address"]


def manifest(name, size, replicas, env, volume, pre_stop, port):
    memory, cpu = size.split("/")
    values = VALUES.replace("limits: { cpu: 500m, memory: 256Mi }", f"limits: {{ {'' if cpu == 'none' else f'cpu: {cpu}, '}memory: {memory} }}")
    values = values.replace("requests: { cpu: 100m, memory: 256Mi }", f"requests: {{ cpu: 100m, memory: {memory} }}")
    assert memory == "256Mi" or "256Mi" not in values
    if pre_stop:
        values += "lifecycle: { preStop: { sleep: { seconds: 5 } } }\n"
    env = {"KILASFLOW_AUTH_ENABLED": "false", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE": "1000000", **env}
    lines = "\n".join(f"        - {{ name: {n}, value: '{v}' }}" for n, v in env.items())
    data = f"persistentVolumeClaim: {{ claimName: {name} }}" if volume else "emptyDir: {}"
    claim = f"""apiVersion: v1
kind: PersistentVolumeClaim
metadata: {{ name: {name} }}
spec: {{ accessModes: [ReadWriteOnce], resources: {{ requests: {{ storage: 1Gi }} }} }}
---
""" if volume else ""
    indented = "\n".join("        " + line for line in values.splitlines())
    return f"""{claim}apiVersion: v1
kind: Service
metadata: {{ name: {name} }}
spec: {{ type: NodePort, selector: {{ app: {name} }}, ports: [{{ port: 8080, nodePort: {port} }}] }}
---
apiVersion: apps/v1
kind: Deployment
metadata: {{ name: {name} }}
spec:
  replicas: {replicas}
  strategy: {{ type: {"Recreate" if volume else "RollingUpdate"} }}
  selector: {{ matchLabels: {{ app: {name} }} }}
  template:
    metadata: {{ labels: {{ app: {name} }} }}
    spec:
      securityContext: {{ fsGroup: 65532 }}
      volumes:
        - {{ name: data, {data} }}
        - {{ name: tmp, emptyDir: {{}} }}
      containers:
      - name: kilasflow
        image: kilasflow:test
        imagePullPolicy: Never
        env:
{lines}
{indented}
"""


def call(port, method, path, body=None, timeout=60):
    r = urllib.request.Request(f"http://{NODE}:{port}{path}", method=method, data=None if body is None else json.dumps(body).encode(), headers={"content-type": "application/json"})
    with urllib.request.urlopen(r, timeout=timeout) as f:
        return json.loads(f.read().decode() or "{}")


def node(i, t, p):
    return {"id": i, "name": i, "type": "kilasflow." + t, "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": p}


def hook(port, name, *nodes):
    nodes = [node("in", "webhook", {"path": name, "httpMethod": "POST", "responseMode": "lastNode"}), *nodes]
    links = [{"id": f"c{i}", "kind": "main", "source": {"nodeId": a["id"], "port": "main"}, "target": {"nodeId": b["id"], "port": "main"}} for i, (a, b) in enumerate(zip(nodes, nodes[1:]))]
    w = call(port, "POST", "/api/v1/workflows", {"name": name, "schemaVersion": 1, "settings": {}, "nodes": nodes, "connections": links})
    w = w.get("id") or w["workflow"]["id"]
    call(port, "POST", f"/api/v1/workflows/{w}/activate", {})
    return re.search(r'(/webhook/[^"\\]+)', json.dumps(call(port, "GET", f"/api/v1/workflows/{w}/webhooks")))[1]


def load(port, path, callers, seconds, during=None):
    codes, times, longest = collections.Counter(), [], [0, time.time()]
    lock, end = threading.Lock(), time.time() + seconds

    def one():
        while time.time() < end:
            start = time.time()
            try:
                call(port, "POST", path, {"n": 1}, 2 if during else 30)
                code = 200
            except urllib.error.HTTPError as e:
                code = e.code
            except Exception as e:  # noqa: BLE001
                code = type(getattr(e, "reason", e)).__name__
                time.sleep(0.05)
            with lock:
                codes[code] += 1
                if code == 200:
                    times.append(time.time() - start)
                    longest[0], longest[1] = max(longest[0], time.time() - longest[1]), time.time()

    threads = [threading.Thread(target=one) for _ in range(callers)]
    start = time.time()
    [t.start() for t in threads]
    note = during() if during else ""
    [t.join() for t in threads]
    times.sort()
    return f"{len(times) / (time.time() - start):7.1f}/s p50 {1000 * statistics.median(times):5.0f} ms p99 {1000 * times[int(len(times) * 0.99)]:6.0f} ms longest gap {longest[0]:4.1f} s {dict(codes)} {note}"


def pods(name):
    out = []
    for p in json.loads(k("get", "pods", "-l", f"app={name}", "-o", "json"))["items"]:
        s = (p["status"].get("containerStatuses") or [{}])[0]
        last = (s.get("lastState") or {}).get("terminated") or {}
        out.append(f"restarts={s.get('restartCount')}{' last=' + str(last.get('reason')) + ' exit ' + str(last.get('exitCode')) if last else ''}")
    return out


def wait(name):
    start = time.time()
    k("rollout", "status", f"deployment/{name}", "--timeout=180s")
    return f"{time.time() - start:.1f} s"


def kill(name):
    """SIGKILL to one server from the node, as when the kernel ends it."""
    def go():
        time.sleep(8)
        ids = sh("docker", "exec", "kind-control-plane", "crictl", "ps", "-q", "--label", "io.kubernetes.container.name=kilasflow", "--name", "kilasflow").split()
        for i in ids:
            info = json.loads(sh("docker", "exec", "kind-control-plane", "crictl", "inspect", i))
            if info["status"]["labels"]["io.kubernetes.pod.name"].startswith(name + "-"):
                sh("docker", "exec", "kind-control-plane", "kill", "-9", str(info["info"]["pid"]))
                return "killed one"
        return "found none"
    return go


def restart(name):
    def go():
        time.sleep(5)
        k("rollout", "restart", f"deployment/{name}")
        return "rolled out in " + wait(name)
    return go


def burst(port, rows, runs=30, limit=420):
    """Many large runs at once, started by hand so that all go through the queue. How they end, and after how long."""
    make = "return Array.from({length: %d}, (_, i) => ({json: {i, name: 'customer ' + i, mail: 'c' + i + '@example.com', city: 'Bandung', note: 'x'.repeat(100)}}))" % rows
    nodes = [node("m", "manual", {}), node("list", "jsCode", {"jsCode": make}),
             *(node(f"s{i}", "set", {"include": "all", "assignments": {f"c{i}": {"mode": "expression", "value": "{{ $json.i }}"}}}) for i in range(3))]
    links = [{"id": f"c{i}", "kind": "main", "source": {"nodeId": a["id"], "port": "main"}, "target": {"nodeId": b["id"], "port": "main"}} for i, (a, b) in enumerate(zip(nodes, nodes[1:]))]
    w = call(port, "POST", "/api/v1/workflows", {"name": "burst", "schemaVersion": 1, "settings": {}, "nodes": nodes, "connections": links})
    w = w.get("id") or w["workflow"]["id"]
    start, sent, ends = time.time(), 0, {}

    def go():
        nonlocal sent
        for _ in range(20):
            try:
                call(port, "POST", f"/api/v1/workflows/{w}/run", {}, 30)
                sent += 1
                return
            except Exception:  # noqa: BLE001
                time.sleep(0.5)
    threads = [threading.Thread(target=go) for _ in range(runs)]
    [t.start() for t in threads]
    [t.join() for t in threads]
    while time.time() - start < limit:
        try:
            got = call(port, "GET", f"/api/v1/executions?workflowId={w}&limit=100", timeout=5)
            got = got if isinstance(got, list) else got["items"]
            ends = collections.Counter(e["status"] for e in got)
            if ends and not set(ends) & {"queued", "running", "waiting"}:
                break
        except Exception:  # noqa: BLE001
            pass
        time.sleep(0.5)
    return f"{sent} sent, {dict(ends)} after {time.time() - start:.0f} s"


k("apply", "-f", "-", stdin="""apiVersion: v1
kind: Service
metadata: { name: postgres }
spec: { selector: { app: postgres }, ports: [{ port: 5432 }] }
---
apiVersion: apps/v1
kind: Deployment
metadata: { name: postgres }
spec:
  selector: { matchLabels: { app: postgres } }
  template:
    metadata: { labels: { app: postgres } }
    spec:
      containers:
      - name: postgres
        image: postgres:17-alpine
        env: [{ name: POSTGRES_HOST_AUTH_METHOD, value: trust }]
        readinessProbe: { exec: { command: [pg_isready, -U, postgres, -h, 127.0.0.1] }, periodSeconds: 1 }
""")
wait("postgres")
port = 30080
for size in SIZES:
    for database, replicas, pre_stop in (("sqlite", 1, False), ("pg", 2, False), ("pg", 2, True)):
        if pre_stop and size != "128Mi/500m":
            continue
        name = f"{database}-{size.replace('/', '-').lower()}{'-pre' if pre_stop else ''}"
        port += 1
        env = {"KILASFLOW_EXECUTION_MAX_CONCURRENT": os.environ["RUNS"]} if os.environ.get("RUNS") else {}
        if database == "pg":
            base = name.replace("-", "_")
            k("exec", "deployment/postgres", "--", "createdb", "-U", "postgres", base)
            env |= {"KILASFLOW_DATABASE_DRIVER": "postgres", "KILASFLOW_DATABASE_DSN": f"postgres://postgres@postgres:5432/{base}?sslmode=disable"}
        k("apply", "-f", "-", stdin=manifest(name, size, replicas, env, database == "sqlite", pre_stop, port))
        print(f"\n== {name}: ready after {wait(name)}", flush=True)
        for _ in range(100):  # kube-proxy comes a moment later
            try:
                call(port, "GET", "/api/v1/ready", timeout=2)
                break
            except Exception:  # noqa: BLE001
                time.sleep(0.1)
        small = hook(port, "small", node("a", "set", {"mode": "manual", "include": "all", "assignments": {"note": "x"}}))
        rows = hook(port, "rows", node("list", "jsCode", {"jsCode": "return Array.from({length: 1000}, (_, i) => ({json: {i}}))"}),
                    node("a", "set", {"mode": "manual", "include": "all", "assignments": {"name": {"mode": "expression", "value": "{{ 'customer ' + $json.i }}"}}}))
        time.sleep(2)
        print("small webhook, 20 callers  ", load(port, small, 20, 15), pods(name), flush=True)
        print("1,000 rows, 5 callers      ", load(port, rows, 5, 15), pods(name), flush=True)
        print("restart during load        ", load(port, small, 5, 45, restart(name)), pods(name), flush=True)
        print("one server killed          ", load(port, small, 5, 30, kill(name)), pods(name), flush=True)
        if not size.startswith("64"):
            count = 12000 if size.startswith("256") else 5000
            for _ in range(int(os.environ.get("BURSTS", "1"))):
                print(f"30 runs of {count:,} rows    ", burst(port, count), pods(name), flush=True)
        stored = call(port, "GET", "/api/v1/workflows?limit=50")
        print("workflows still there      ", len(stored if isinstance(stored, list) else stored["items"]), "| events:", sh("bash", "-c", f"kubectl get events | grep '{name}-' | grep -iE 'unhealthy|oom|backoff' | awk '{{$1=\"\"; print}}' | sort | uniq -c | head -4", ok=False), flush=True)
        k("delete", "deployment", name)

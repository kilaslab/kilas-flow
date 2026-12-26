"""Where the memory of a 128 MB server goes on cgroup v2: plain Docker, many large runs, memory.stat every 50 ms. Test branch only."""
import collections, json, os, re, subprocess, sys, threading, time, urllib.error, urllib.request

NODE = "127.0.0.1"
MB, CPUS, ROWS, WARM = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4] == "warm"


def sh(*a):
    r = subprocess.run(a, capture_output=True, text=True)
    return (r.stdout + r.stderr).strip()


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


sh("docker", "rm", "-fv", "why")
print(sh("uname", "-r"), sh("cat", "/sys/kernel/mm/transparent_hugepage/enabled"), sh("bash", "-c", "docker info 2>/dev/null | grep -i cgroup"))
cid = sh("docker", "run", "-d", "--name", "why", "--network", "host", *(["--cpus", CPUS] if CPUS != "none" else []), "-m", MB + "m", "--memory-swap", MB + "m",
         "--read-only", "-v", "/tmp", "-v", "/app/data", *[y for x in os.environ.get("PODENV", "").split() for y in ("-e", x)], "-e", "KILASFLOW_AUTH_ENABLED=false", "-e", "KILASFLOW_SERVER_PORT=8790", "-e", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=1000000", "kilasflow:test")
group = f"/sys/fs/cgroup/system.slice/docker-{cid}.scope/"
samples, stop = [], False


def watch():
    start = time.time()
    while not stop:
        try:
            stat = dict(line.split() for line in open(group + "memory.stat"))
            mb = lambda *names: sum(int(stat.get(n, 0)) for n in names) >> 20  # noqa: E731
            rss = []
            for p in open(group + "cgroup.procs").read().split():
                try:
                    rss.append(int(open(f"/proc/{p}/statm").read().split()[1]) * 4 >> 10)
                except OSError:
                    pass
            events = dict(line.split() for line in open(group + "memory.events"))
            samples.append((round(time.time() - start, 2), int(open(group + "memory.current").read()) >> 20, mb("anon"), mb("file"), mb("shmem"), mb("file_dirty"), mb("file_writeback"),
                            mb("kernel"), mb("slab"), mb("pagetables"), mb("sock"), mb("anon_thp"), rss, int(events["oom_kill"])))
        except (OSError, KeyError, ValueError):
            pass
        time.sleep(0.05)


threading.Thread(target=watch, daemon=True).start()
for _ in range(100):
    try:
        call(8790, "GET", "/api/v1/ready", timeout=2)
        break
    except Exception:  # noqa: BLE001
        time.sleep(0.1)
if WARM:
    path = hook(8790, "small", node("a", "set", {"mode": "manual", "include": "all", "assignments": {"note": "x"}}))
    end = time.time() + 15

    def small():
        while time.time() < end:
            call(8790, "POST", path, {"n": 1})
    threads = [threading.Thread(target=small) for _ in range(20)]
    [t.start() for t in threads]
    [t.join() for t in threads]
print(f"{MB} MB cpus {CPUS} {ROWS} rows {'warm' if WARM else 'fresh'}:", burst(8790, ROWS, limit=300), sh("docker", "inspect", "-f", "running {{.State.Running}} oom {{.State.OOMKilled}}", "why"), "killed", samples[-1][-1] if samples else "-")
stop = True
print("seconds current anon file shmem dirty writeback kernel slab pagetables sock thp rss killed; the highest anon + kernel, and what stood before a kill")
used = []
for x in sorted(samples, key=lambda x: -(x[2] + x[7])):
    if all(abs(x[0] - u) > 1 for u in used):
        used.append(x[0])
        print(*x)
    if len(used) > 7:
        break
for a, b in zip(samples, samples[1:]):
    if b[-1] > a[-1]:
        i = samples.index(a)
        print("KILL", *(str(y) for y in samples[max(0, i - 6):i + 2]), sep="\n   ")
print(sh("bash", "-c", "sudo dmesg | grep -iE 'oom|memory: usage|kilasflow|exe|Killed|anon |file |kernel |slab|sock |shmem ' | tail -60"))
print(sh("bash", "-c", "docker logs why 2>&1 | grep -v INFO | tail -5"))

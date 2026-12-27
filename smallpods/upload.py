"""upload.py: how long an upload takes over a slow line with each size of the receive buffer, straight and through a proxy, and small webhooks a second"""
import http.client, json, os, re, subprocess, sys, threading, time
IP, NET = "10.77.0.2", "far"
sh = lambda *a: subprocess.run(a, capture_output=True, text=True)
def ask(port, method, path, body=None, kind="application/json", host=IP):
    c = http.client.HTTPConnection(host, port, timeout=200); c.request(method, path, body, {"content-type": kind}); r = c.getresponse(); return r.status, r.read().decode(errors="replace")
def api(method, path, body=None):
    s, t = ask(8080, method, "/api/v1" + path, json.dumps(body) if body is not None else None); assert s // 100 == 2, (path, s, t[:300]); return json.loads(t or "{}")
def flow(first, params):
    w = api("POST", "/workflows", {"name": first, "schemaVersion": 1, "settings": {}, "connections": [{"id": "x", "kind": "main", "source": {"nodeId": "in", "port": "main"}, "target": {"nodeId": "a", "port": "main"}}], "nodes": [{"id": "in", "name": "in", "type": "kilasflow." + first, "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": params}, {"id": "a", "name": "a", "type": "kilasflow.set", "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": {"include": "all", "assignments": {"got": True}}}]})
    w = w.get("id") or w["workflow"]["id"]; api("POST", f"/workflows/{w}/activate", {}); m = re.search(r'"((?:https?://[^/"]+)?/(?:webhook|chat|form|endpoints)[^"\\]*)"', json.dumps(api("GET", f"/workflows/{w}/webhooks")))
    return re.sub(r"^https?://[^/]+", "", m[1])
def delay(ms):
    """what the caller sends arrives later, and nothing between the containers"""
    dev = "br-" + sh("docker", "network", "inspect", "-f", "{{.Id}}", NET).stdout[:12]; sh("sudo", "tc", "qdisc", "del", "dev", dev, "root")
    if ms: r = sh("sudo", "tc", "qdisc", "add", "dev", dev, "root", "netem", "delay", f"{ms}ms", "limit", "20000"); assert not r.returncode, r.stderr
def timed(port, path, host, kind="application/octet-stream", blob=None):
    blob = blob or os.urandom(20 << 20); how, _, path = path.rpartition(" "); t = time.time()
    try: s, x = ask(port, how or "POST", path, blob, kind, host)
    except Exception as e: s, x = 0, repr(e)
    return f"{time.time() - t:.2f}" + ("" if s // 100 == 2 else f" ({s} {x[:80]})")
def table():
    """a table with a column for files, and one row"""
    d = api("POST", "/datastores", {"name": "stock", "columns": [{"name": "sku", "type": "string"}, {"name": "photo", "type": "file"}]})["id"]
    s, x = ask(8080, "POST", f"/api/v1/datastores/{d}/rows/import", b"sku\none\n", "text/csv"); assert s == 200, x
    row = api("GET", f"/datastores/{d}/rows"); row = (row.get("items") or row.get("rows"))[0]
    return f"/api/v1/datastores/{d}/rows", f"PUT /api/v1/datastores/{d}/rows/{row['id']}/files/photo"
def rate(path):
    n, end, lock = [0, 0], time.time() + 12, threading.Lock()
    def one():
        c = http.client.HTTPConnection(IP, 8080, timeout=200)
        while time.time() < end:
            c.request("POST", path, b'{"key":"a"}', {"content-type": "application/json"}); r = c.getresponse(); r.read()
            with lock: n[r.status != 200] += 1
    T = [threading.Thread(target=one) for _ in range(20)]; [t.start() for t in T]; [t.join() for t in T]; return f"{n[0] / 12:.0f}/s" + (f" {n[1]} failed" if n[1] else "")
sh("docker", "network", "create", "--subnet", "10.77.0.0/24", NET)
open("/tmp/Caddyfile", "w").write(f":80 {{\n reverse_proxy {IP}:8080\n}}\n"); open("/tmp/nginx.conf", "w").write("events {}\nhttp { server { listen 80; client_max_body_size 64m; proxy_request_buffering off; proxy_http_version 1.1; location / { proxy_pass http://%s:8080; } } }\n" % IP)
TEXT = json.dumps({'rows': [{'i': i, 'note': 'x' * 300} for i in range(2900)]}).encode()
for size in sys.argv[1:]:
    sh("docker", "rm", "-fv", "up-s", "up-c", "up-g")
    r = sh("docker", "run", "-d", "--name", "up-s", "--network", NET, "--ip", IP, "-m", "128m", "--memory-swap", "128m", "--cpus", "1", "-e", "KILASFLOW_AUTH_ENABLED=false", "-e", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=1000000", "-e", "KILASFLOW_BINARY_MAX_BYTES=33554432", size); print(r.stderr, end="")
    for name, image, conf, ip in (("up-c", "caddy:2", "/tmp/Caddyfile:/etc/caddy/Caddyfile:ro", "10.77.0.3"), ("up-g", "nginx:stable", "/tmp/nginx.conf:/etc/nginx/nginx.conf:ro", "10.77.0.4")): sh("docker", "run", "-d", "--name", name, "--network", NET, "--ip", ip, "-v", conf, image)
    for _ in range(100):
        try: ask(8080, "GET", "/api/v1/health"); break
        except Exception: time.sleep(.2)
    else: print(sh("docker", "logs", "up-s").stderr[-800:]); continue
    up = flow("apiEndpoint", {"method": "POST", "version": "v1", "path": "/up", "authentication": "none", "responseMode": "lastNode", "options": {}}); small = flow("webhook", {"path": "s", "httpMethod": "POST", "authentication": "none", "responseMode": "lastNode"})
    rows, cell = table(); CSV = b"sku\n" + b"".join(b"%d %s\n" % (i, b"y" * 1000) for i in range(4600)); SAVED = json.dumps({"name": "large", "schemaVersion": 1, "settings": {}, "connections": [], "nodes": [{"id": "a", "name": "a", "type": "kilasflow.set", "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": {"include": "all", "assignments": {"t": "x" * 950000}}}]}).encode()
    print(size, "small webhooks", rate(small), rate(small), flush=True)
    for ms in (0, 100, 200):
        if os.environ.get("NETEM", "1") == "1": delay(ms)
        elif ms: break
        t = time.time(); ask(8080, "GET", "/api/v1/health"); seen = round((time.time() - t) * 1000)
        for what, path, kind, blob in (("20 MB upload", up, "application/octet-stream", None), ("0.9 MB webhook", small, "application/json", TEXT), ("5 MB file of a table", cell, "application/octet-stream", os.urandom(5 << 20)), ("4.6 MB CSV", rows + "/import", "text/csv", CSV), ("0.9 MB workflow saved", "/api/v1/workflows", "application/json", SAVED)):
            print(size, what, "delay", ms, f"ms (new connection and a small request {seen} ms), s: straight", *(timed(8080, path, IP, kind, blob) for _ in range(3)), "caddy", *(timed(80, path, "10.77.0.3", kind, blob) for _ in range(2)), "nginx", *(timed(80, path, "10.77.0.4", kind, blob) for _ in range(2)), flush=True)
sh("docker", "rm", "-fv", "up-s", "up-c", "up-g"); sh("docker", "network", "rm", NET)

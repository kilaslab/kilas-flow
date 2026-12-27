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
def delay(ms, names):
    for name in names:  # what comes to them from the caller
        pid = sh("docker", "inspect", "-f", "{{.State.Pid}}", name).stdout.strip()
        if not pid or pid == "0": continue
        i = re.search(r"eth0@if(\d+)", sh("sudo", "nsenter", "-t", pid, "-n", "ip", "-o", "link", "show", "eth0").stdout)[1]; dev = next(d for d in os.listdir("/sys/class/net") if open(f"/sys/class/net/{d}/ifindex").read().strip() == i)
        sh("sudo", "tc", "qdisc", "del", "dev", dev, "root")
        if ms:
            r = sh("sudo", "tc", "qdisc", "add", "dev", dev, "root", "netem", "delay", f"{ms}ms", "limit", "20000"); assert not r.returncode, r.stderr
def timed(port, path, host):
    blob = os.urandom(20 << 20); t = time.time(); s, x = ask(port, "POST", path, blob, "application/octet-stream", host); return f"{time.time() - t:.1f}" + ("" if s == 200 else f" ({s} {x[:80]})")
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
for size in sys.argv[1:]:
    sh("docker", "rm", "-fv", "up-s", "up-c", "up-g")
    r = sh("docker", "run", "-d", "--name", "up-s", "--network", NET, "--ip", IP, "-m", "128m", "--memory-swap", "128m", "--cpus", "1", "-e", "KILASFLOW_AUTH_ENABLED=false", "-e", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=1000000", "-e", "KILASFLOW_BINARY_MAX_BYTES=33554432", "-e", "PROBE_BUFFERS=" + size, os.environ.get("IMAGE", "kilasflow:test")); print(r.stderr, end="")
    for name, image, conf, ip in (("up-c", "caddy:2", "/tmp/Caddyfile:/etc/caddy/Caddyfile:ro", "10.77.0.3"), ("up-g", "nginx:stable", "/tmp/nginx.conf:/etc/nginx/nginx.conf:ro", "10.77.0.4")): sh("docker", "run", "-d", "--name", name, "--network", NET, "--ip", ip, "-v", conf, image)
    for _ in range(100):
        try: ask(8080, "GET", "/api/v1/health"); break
        except Exception: time.sleep(.2)
    else: print(sh("docker", "logs", "up-s").stderr[-800:]); continue
    up = flow("apiEndpoint", {"method": "POST", "version": "v1", "path": "/up", "authentication": "none", "responseMode": "lastNode", "options": {}}); small = flow("webhook", {"path": "s", "httpMethod": "POST", "authentication": "none", "responseMode": "lastNode"})
    print("buffer", size, "small webhooks", rate(small), rate(small), flush=True)
    for ms in (0, 100, 200):
        net = os.environ.get("NETEM", "1") == "1"
        if net: delay(ms, ["up-s"])
        t = time.time(); ask(8080, "GET", "/api/v1/health"); seen = round((time.time() - t) * 1000)
        straight = [timed(8080, up, IP), timed(8080, up, IP)]
        if net: delay(0, ["up-s"]); delay(ms, ["up-c", "up-g"])  # a proxy is next to the server
        print("buffer", size, "delay", ms, f"ms (a new connection with a small request takes {seen} ms), 20 MB in s: straight", *straight, "caddy", timed(80, up, "10.77.0.3"), "nginx", timed(80, up, "10.77.0.4"), flush=True)
        if os.environ.get("NETEM", "1") != "1": break
sh("docker", "rm", "-fv", "up-s", "up-c", "up-g"); sh("docker", "network", "rm", NET)

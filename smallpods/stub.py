"""The world outside a small server: a service that counts calls, a slow one, an OpenAI-compatible model, files. usage: stub.py PORT"""
import collections, http.server, json, sys, threading, time, urllib.parse

calls, arrived, lock = collections.Counter(), {}, threading.Lock()
BLOB = bytes(range(256)) * 4096  # 1 MB


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a): pass

    def reply(self, body, status=200, kind="application/json"):
        data = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(status)
        self.send_header("content-type", kind)
        self.send_header("content-length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def handle_any(self):
        url = urllib.parse.urlparse(self.path)
        q = {k: v[0] for k, v in urllib.parse.parse_qs(url.query).items()}
        length = int(self.headers.get("content-length") or 0)
        body = self.rfile.read(length) if length else b""
        if url.path == "/call":
            key = q["name"] + "/" + q.get("key", "")
            with lock:
                calls[key] += 1
                arrived.setdefault(key, []).append(round(time.time(), 3))
            if q.get("ms"): time.sleep(int(q["ms"]) / 1000)
            return self.reply({"ok": True, "size": len(body)})
        if url.path == "/calls":
            with lock: return self.reply({k.split("/", 1)[1]: arrived[k] for k in calls if k.startswith(q["name"] + "/")})
        if url.path == "/rows":  # ?n=
            return self.reply({"rows": [{"id": i, "name": f"customer {i}", "mail": f"c{i}@example.com", "city": "Bandung", "tags": ["a", "b"], "note": "x" * 120} for i in range(int(q["n"]))]})
        if url.path == "/file":  # ?mb=
            mb = int(q["mb"])
            self.send_response(200); self.send_header("content-type", "application/octet-stream"); self.send_header("content-length", str(mb << 20)); self.end_headers()
            for _ in range(mb): self.wfile.write(BLOB)
            return
        if url.path.startswith("/model"):  # asks for its tool once, then answers
            time.sleep(20 if url.path.startswith("/model20") else 5 if url.path.startswith("/model5") else 1.0)
            m = json.loads(body or b"{}")
            usage = {"prompt_tokens": 20, "completion_tokens": 8, "total_tokens": 28}
            seen = [x for x in m.get("messages", [])]
            last = max((i for i, x in enumerate(seen) if x["role"] == "user"), default=0)
            if m.get("tools") and not any(x["role"] == "tool" for x in seen[last:]):
                tool = m["tools"][0]["function"]["name"]
                message, why = {"role": "assistant", "content": "", "tool_calls": [{"id": "call_1", "type": "function", "function": {"name": tool, "arguments": "{}"}}]}, "tool_calls"
            else:
                message, why = {"role": "assistant", "content": "Halo, " + "ada yang bisa dibantu? " * 40}, "stop"
            return self.reply({"choices": [{"index": 0, "message": message, "finish_reason": why}], "usage": usage})
        self.reply({"ok": True})

    do_GET = do_POST = do_PUT = handle_any


class Server(http.server.ThreadingHTTPServer):
    request_queue_size, daemon_threads = 1024, True

    def handle_error(self, request, client_address): pass


Server(("0.0.0.0", int(sys.argv[1])), Handler).serve_forever()

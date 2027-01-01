"""Helpers of the final check: servers, fake services, workflows, and the list of checks."""
import base64, concurrent.futures as cf, http.server, itertools, json, os, re, signal, socket, socketserver, subprocess, sys, threading, time, traceback
import urllib.error, urllib.parse, urllib.request

BIN = os.environ['FC_BIN']
WORK = os.environ['FC_WORK']                    # databases, server logs (local disk)
PORT0 = int(os.environ.get('FC_PORT', '21200'))
PG = os.environ.get('FC_PG', 'postgres://postgres@127.0.0.1:18490/postgres?sslmode=disable')   # '' = no PostgreSQL checks
UDB = 'final_user_%d' % PORT0                      # the database that the workflows' PostgreSQL steps use
NOPROXY = urllib.request.build_opener(urllib.request.ProxyHandler({}))
class _NR(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a): return None
NOREDIR = urllib.request.build_opener(urllib.request.ProxyHandler({}), _NR)
_port = itertools.count(PORT0)
_n = itertools.count(1)
def port():
    while True:
        p = next(_port); k = socket.socket(); k.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try: k.bind(('127.0.0.1', p)); return p
        except OSError: pass
        finally: k.close()
def uid(p='u'): return '%s%d_%d' % (p, int(time.time()) % 10**7, next(_n))

# ---------- the list of checks
CHECKS = []
class Skip(Exception): pass
class Bad(Exception): pass
def check(id, what, pr, srv='lite', guard=False, serial=False, t=60):
    """srv: the name of the server that the check gets, 'both' = SQLite and PostgreSQL, None = none"""
    def d(f):
        for s in (('lite', 'pg') if srv == 'both' else (srv,)):
            CHECKS.append(dict(id=id + ('@pg' if srv == 'both' and s == 'pg' else ''), what=what, pr=pr, srv=s, guard=guard, serial=serial, f=f, area=f.__module__[2:], t=t))
        return f
    return d
def short(x, n=700):
    try: s = x if isinstance(x, str) else json.dumps(x, ensure_ascii=False, default=repr)
    except ValueError: s = '<a circle>'
    return s if len(s) <= n else s[:n] + '…'
def eq(got, want, why=''):
    if got != want: raise Bad('%sgot %s, want %s' % (why + ': ' if why else '', short(got), short(want)))
def ok(cond, *msg):
    if not cond: raise Bad(' '.join(short(m) for m in msg) or 'not true')
def has(text, *words):
    t = text if isinstance(text, str) else json.dumps(text, ensure_ascii=False, default=repr)
    for w in words:
        if w.lower() not in t.lower(): raise Bad('%r is not in: %s' % (w, short(t)))
def hasnot(text, *words):
    t = text if isinstance(text, str) else json.dumps(text, ensure_ascii=False, default=repr)
    for w in words:
        if w.lower() in t.lower(): raise Bad('%r is in: %s' % (w, short(t)))

# ---------- PostgreSQL
def pgparts():
    u = urllib.parse.urlparse(PG)
    return dict(host=u.hostname, port=str(u.port or 5432), user=urllib.parse.unquote(u.username or 'postgres'), password=urllib.parse.unquote(u.password or 'x'))
def pgdsn(db):
    u = urllib.parse.urlparse(PG); return urllib.parse.urlunparse(u._replace(path='/' + db))
def psql(q, db=None, check=True):
    for _ in range(40):
        r = subprocess.run(['psql', pgdsn(db or UDB), '-v', 'ON_ERROR_STOP=1', '-qAt', '-F', '|', '-c', q], capture_output=True, text=True)
        if 'too many clients' not in r.stderr: break
        time.sleep(.5)
    if check and r.returncode: raise Bad('psql: ' + r.stderr[:300])
    return r.stdout.strip()
def pgfresh(db):
    psql('drop database if exists %s with (force)' % db, 'postgres'); psql('create database ' + db, 'postgres')

# ---------- servers
SERVERS = {}
class Server:
    def __init__(s, name, env=None, pg=False, wrap=None, wait=True, key=True, bin=None, dir=None, enckey=None, prep=None):
        s.name, s.port, s.pg = name, port(), pg
        s.dir = dir or os.path.join(WORK, 'srv-' + name); os.makedirs(s.dir, exist_ok=True)
        s.b = 'http://127.0.0.1:%d' % s.port; s.tok = None; s.cookie = None; s.wrap = wrap; s.bin = bin or BIN
        s.enc = enckey or base64.b64encode(os.urandom(32)).decode()
        e = {k: v for k, v in os.environ.items() if not k.startswith(('KILASFLOW_', 'FC_')) and 'proxy' not in k.lower()}
        e.update(HOME=s.dir, KILASFLOW_SERVER_HOST='127.0.0.1', KILASFLOW_SERVER_PORT=str(s.port), KILASFLOW_SERVER_PUBLIC_URL=s.b, KILASFLOW_ENCRYPTION_KEY=s.enc,
                 KILASFLOW_AUTH_BOOTSTRAP_EMAIL='owner@example.com', KILASFLOW_BOOTSTRAP_PASSWORD='correct-horse-battery-9',
                 KILASFLOW_OUTBOUND_ALLOW_PRIVATE_NETWORKS='true', KILASFLOW_RATELIMIT_RUN_PER_MINUTE='1000000', KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE='1000000')
        if pg:
            s.db = 'final_%s_%d' % (name, s.port); pgfresh(s.db); e.update(KILASFLOW_DATABASE_DRIVER='postgres', KILASFLOW_DATABASE_DSN=pgdsn(s.db), KILASFLOW_DATABASE_MAX_OPEN_CONNS='12')
        else: e['KILASFLOW_DATABASE_DSN'] = s.dir + '/data/kf.db'
        e.update(env or {}); s.env = {k: v for k, v in e.items() if v is not None}
        if prep: prep(s)                           # fills the database before the first start
        s.start(wait)
        if wait and key: s.login()
        SERVERS[name] = s
    def start(s, wait=True):
        s.log = open(s.dir + '/server.log', 'ab')
        s.p = subprocess.Popen((s.wrap or []) + [s.bin], cwd=s.dir, env=s.env, stdout=s.log, stderr=s.log, stdin=subprocess.DEVNULL)
        if wait:
            for _ in range(600):
                if s.p.poll() is not None: raise Bad('server %s ended at its start: %s' % (s.name, s.logs()[-400:]))
                try: NOPROXY.open(s.b + '/api/v1/ready', timeout=2); return
                except Exception: time.sleep(.05)
            raise Bad('server %s is not ready: %s' % (s.name, s.logs()[-400:]))
    def logs(s): return open(s.dir + '/server.log', errors='replace').read()
    def stop(s, sig=signal.SIGTERM):
        if s.p.poll() is None:
            s.p.send_signal(sig)
            try: s.p.wait(25)
            except subprocess.TimeoutExpired: s.p.kill(); s.p.wait()
    def alive(s): return s.p.poll() is None
    def login(s, email='owner@example.com', pw='correct-horse-battery-9'):
        c, j, h = s.req('POST', '/api/v1/auth/login', dict(email=email, password=pw), auth=False)
        if c == 503 and 'not configured' in str(j): return      # 0.1.0 runs without sign-in unless it is told to
        if c >= 300: raise Bad('login %s %s' % (c, short(j)))
        s.cookie = h['set-cookie'].split(';')[0]
        c, j, _ = s.req('POST', '/api/v1/api-keys', dict(label='final'), h={'cookie': s.cookie}, auth=False)
        if c >= 300: raise Bad('api key %s %s' % (c, short(j)))
        s.tok = j.get('token') or j.get('key') or j.get('secret')
    def req(s, m, p, body=None, h=None, auth=True, raw=None, ct='application/json', t=60, redirect=True, bytes_=False):
        H = {}
        if auth and s.tok: H['authorization'] = 'Bearer ' + (auth if isinstance(auth, str) else s.tok)
        d = raw if raw is not None else (json.dumps(body).encode() if body is not None else None)
        if isinstance(d, str): d = d.encode()
        if d is not None: H['content-type'] = ct
        H.update(h or {})
        r = urllib.request.Request(p if p.startswith('http') else s.b + p, method=m, data=d, headers=H)
        try: x = (NOPROXY if redirect else NOREDIR).open(r, timeout=t)
        except urllib.error.HTTPError as e: x = e
        b = x.read(); hd = {k.lower(): v for k, v in x.headers.items()}
        if bytes_: return x.status, b, hd
        try: j = json.loads(b) if b else None
        except ValueError: j = b.decode('utf8', 'replace')
        return x.status, j, hd
    def api(s, m, p, body=None, **k):
        c, j, _ = s.req(m, '/api/v1' + p, body, **k)
        if c >= 300: raise Bad('%s %s -> %d %s' % (m, p, c, short(j)))
        return j
    def try_(s, m, p, body=None, **k): return s.req(m, '/api/v1' + p, body, **k)[:2]
    # workflows
    def create(s, nodes, edges=None, tz=None, active=False, name=None, settings=None):
        d = doc(nodes, edges, tz, name, settings); w = s.api('POST', '/workflows', d)['id']
        if active: s.api('POST', '/workflows/%s/activate' % w)
        return w
    def hooks(s, w):
        h = s.api('GET', '/workflows/%s/webhooks' % w); h = h if isinstance(h, list) else h.get('items') or []
        return [u if u.startswith('http') else s.b + u for u in (x.get('url') or '/webhook/' + x['route'] for x in h)]
    def hook(s, w): return s.hooks(w)[0]
    def post(s, url, body=None, **k): return s.req('POST', url, body, auth=False, **k)[:2]
    def get(s, eid): return s.api('GET', '/executions/' + eid)
    def wait(s, eid, t=30, until=('succeeded', 'failed', 'cancelled')):
        e = time.time() + t
        while True:
            x = s.get(eid)
            if x['status'] in until: return x
            if time.time() > e: raise Bad('run %s is still %s after %d s' % (eid, x['status'], t))
            time.sleep(.04)
    def start_run(s, w, input=None, **k):
        b = dict(k)
        if input is not None: b['input'] = input
        r = s.api('POST', '/workflows/%s/run' % w, b); return r.get('id') or r.get('executionId')
    def runw(s, w, input=None, t=30, until=('succeeded', 'failed', 'cancelled'), **k): return s.wait(s.start_run(w, input, **k), t, until)
    def flow(s, nodes, edges=None, tz=None, input=None, t=30, **k):
        """nodes after a manual trigger T, run once"""
        ns = [N('T', 'manual')] + nodes
        return s.runw(s.create(ns, edges, tz, **k), input, t)
    def execs(s, w, **q):
        q['workflowId'] = w; r = s.api('GET', '/executions?' + urllib.parse.urlencode(q)); return r['items'] if isinstance(r, dict) else r
    def cred(s, typ, **f): return s.api('POST', '/credentials', dict(name=uid('c'), type=typ, fields={k: str(v) for k, v in f.items()}))['id']
    def table(s, *cols, rows=()):
        d = s.api('POST', '/datastores', dict(name=uid('t'), columns=[c if isinstance(c, dict) else dict(zip(('name', 'type'), c.split(':'))) for c in cols]))['id']
        for r in rows: s.api('POST', '/datastores/%s/rows' % d, dict(values=r))
        return d
    def rows(s, d, **q): return s.api('GET', '/datastores/%s/rows?%s' % (d, urllib.parse.urlencode(dict(dict(limit=100), **q)))).get('items') or []
    def pgcred(s, db=None): return s.cred('postgres', **dict(pgparts(), database=db or UDB, sslMode='disable'))
    def ev(s, expr, data=None, tz='Asia/Jakarta'):
        """the value of one expression, or {'!': message}"""
        e = s.flow([raw('D', data or {}), rawx('S', '{ "v": ' + expr + ' }')], tz=tz)
        if e['status'] != 'succeeded': return {'!': errs(e)}
        return J(e, 'S')[0].get('v')
    def js(s, code, tz=None, input=None, **p):
        e = s.flow([JS('C', code, **p)], tz=tz, input=input)
        return J(e, 'C') if e['status'] == 'succeeded' else {'!': errs(e)}
    def cli(s, *a, input=None, env=None, t=60):
        e = dict(os.environ); [e.pop(k) for k in list(e) if k.startswith('KILASFLOW_') or 'proxy' in k.lower()]
        e.update(HOME=s.dir, KILASFLOW_URL=s.b, KILASFLOW_TOKEN=s.tok or ''); e.update(env or {})
        r = subprocess.run([BIN, *a], capture_output=True, input=input, env=e, timeout=t, cwd=s.dir); return r.returncode, r.stdout.decode('utf8', 'replace'), r.stderr.decode('utf8', 'replace')

# ---------- workflow documents
def X(e): return dict(mode='expression', value=e)
def N(id, typ, settings=None, creds=None, ver=1, name=None, disabled=False, _p=None, **p):
    p.update(_p or {})
    n = dict(id=id, name=name or id, type=typ if '.' in typ else 'kilasflow.' + typ, typeVersion=ver, position=dict(x=0, y=0), parameters=p)
    if settings: n['settings'] = settings
    if creds: n['credentials'] = creds
    if disabled: n['disabled'] = True
    return n
KIND = dict(model='ai_languageModel', fallbackModel='ai_languageModel', tools='ai_tool', memory='ai_memory', outputParser='ai_outputParser', embedding='ai_embedding', document='ai_document', splitter='ai_textSplitter')
SRC = dict(ai_languageModel='model', ai_tool='tool', ai_memory='memory', ai_outputParser='parser', ai_embedding='embedding', ai_document='document', ai_textSplitter='splitter')
def C(edges):
    """'a>b', 'a:port>b:port'; the port of an agent (model, tools, ...) gives the kind"""
    out = []
    for i, e in enumerate(edges):
        a, b = e.split('>'); a, _, ap = a.partition(':'); b, _, bp = b.partition(':'); k = KIND.get(bp, 'main')
        out.append(dict(id='c%d' % i, kind=k, source=dict(nodeId=a, port=ap or SRC.get(k, 'main')), target=dict(nodeId=b, port=bp or 'main')))
    return out
def doc(nodes, edges=None, tz=None, name=None, settings=None):
    if edges is None: edges = ['%s>%s' % (a['id'], b['id']) for a, b in zip(nodes, nodes[1:])]
    st = dict(settings or {})
    if tz: st['timezone'] = tz
    return dict(schemaVersion=1, name=name or uid('final '), nodes=nodes, connections=C(edges), settings=st)
def JS(id, code, **p): return N(id, 'jsCode', jsCode=code, **p)
def items(id, *rows): return JS(id, 'return ' + json.dumps(list(rows)) + '.map(j=>({json:j}))')
def raw(id, data): return N(id, 'set', mode='raw', include='none', jsonOutput=json.dumps(data))
def rawx(id, e, **k): return N(id, 'set', mode='raw', include='none', jsonOutput=X('{{ ' + e + ' }}'), **k)
def SET(id, *kv, **k): return N(id, 'set', assignments=dict(assignments=[dict(id=str(i), name=a, type=t, value=v if not isinstance(v, str) or '{{' not in v else X(v)) for i, (a, t, v) in enumerate(kv)]), **k)
def cond(l, op, r='', typ='string', comb='and', **o):
    return dict(combinator=comb, options=dict(dict(caseSensitive=True, typeValidation='strict'), **o), conditions=[dict(leftValue=l, rightValue=r, operator=dict(type=typ, operation=op))])
def loc(v, mode='id'): return {'__rl': True, 'mode': mode, 'value': v}
AUTO = dict(mappingMode='autoMapInputData', value=None)
def below(**v): return dict(mappingMode='defineBelow', value=v)
# ---------- results
def clean(x):
    if isinstance(x, dict):
        if 'json' in x and set(x) <= {'json', 'binary', 'pairedItem', 'paired', 'error', 'lineage', 'source'}: return clean(x['json'])
        return {k: clean(v) for k, v in x.items()}
    return [clean(v) for v in x] if isinstance(x, list) else x
def out(e, node, i=-1):
    o = [r for r in e.get('nodeRuns') or [] if r['nodeId'] == node]
    return o[i] if o else None
def J(e, node, port=0, i=-1):
    r = out(e, node, i)
    if not r: return None
    x = clean(r.get('output')) or []
    if isinstance(x, dict): return x
    return x[port] if port < len(x) and x[port] is not None else []
def errs(e):
    m = [(r['nodeId'], (r.get('error') or {}).get('message')) for r in e.get('nodeRuns') or [] if r.get('error')]
    return m or [((e.get('error') or {}).get('message'))]
def good(e, node=None, port=0):
    if e['status'] != 'succeeded': raise Bad('run %s: %s' % (e['status'], short(errs(e))))
    return J(e, node, port) if node else e

# ---------- one fake HTTP service; every check has a path of its own
class H(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def log_message(s, *a): pass
    def any(s):
        n = int(s.headers.get('content-length') or 0); rawb = s.rfile.read(n) if n else b''
        if 'chunked' in (s.headers.get('transfer-encoding') or ''):
            while True:
                k = int(s.rfile.readline().split(b';')[0], 16); rawb += s.rfile.read(k); s.rfile.readline()
                if not k: break
        u = urllib.parse.urlsplit(s.path); host = s.headers.get('host', '')
        try: b = json.loads(rawb)
        except Exception: b = None
        key, rest = u.path.lstrip('/').partition('/')[::2]; R = s.server.routes
        if key in R: f, log = R[key]
        else: f, log = R.get('@' + host, (None, None)); rest = u.path.lstrip('/')
        rec = dict(m=s.command, path='/' + rest, p=s.path, host=host, q=dict(urllib.parse.parse_qsl(u.query, keep_blank_values=True)), qs=u.query, h={k.lower(): v for k, v in s.headers.items()}, raw=rawb, body=b, t=time.time())
        if f is None: return s.send(404, b'{"error":"no route"}', {})
        with s.server.lock: log.append(rec)
        try: r = f(rec)
        except Exception: traceback.print_exc(); return s.send(500, b'{"error":"fake broke"}', {})
        s.answer(rec, r)
    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = do_HEAD = any
    def send(s, c, b, h):
        s.send_response(c)
        for k, v in dict({'content-type': 'application/json'}, **h).items(): s.send_header(k, v)
        if c != 204: s.send_header('content-length', str(len(b)))
        s.end_headers()
        if c != 204 and s.command != 'HEAD': s.wfile.write(b)
    def answer(s, rec, r):
        """a dict or list = JSON; ('status', body, headers); bytes; a str = the model's text; LLM(...)"""
        c, h = 200, {}
        if isinstance(r, tuple): c, r, h = (r + ({},))[:3]
        if isinstance(r, LLM) or (isinstance(r, str) and rec['body'] and 'messages' in rec['body']): return s.model(rec['body'], r if isinstance(r, LLM) else LLM(r), h)
        s.send(c, r if isinstance(r, bytes) else r.encode() if isinstance(r, str) else json.dumps(r).encode(), h)
    def sse(s, frames):
        s.send_response(200); s.send_header('content-type', 'text/event-stream'); s.send_header('connection', 'close'); s.end_headers(); s.close_connection = True
        for f in frames: s.wfile.write(('data: ' + (f if isinstance(f, str) else json.dumps(f)) + '\n\n').encode())
    def model(s, body, r, h):
        if r.frames: return s.sse(r.frames)
        calls = [dict(dict(id=c.get('id', 'call_%d' % next(_n)), type='function', function=dict(name=c['name'], arguments=c['args'] if isinstance(c['args'], str) else json.dumps(c['args']))), **c.get('extra', {})) for c in r.tools]
        fin = 'tool_calls' if calls else 'stop'
        if body.get('stream'):
            t = r.text or ''; fr = [dict(choices=[dict(index=0, delta=dict(role='assistant', content=''))])] + [dict(choices=[dict(index=0, delta=dict(content=t[i:i + 7]))]) for i in range(0, len(t), 7)]
            fr += [dict(choices=[dict(index=0, delta=dict(tool_calls=[dict(c, index=i)]))]) for i, c in enumerate(calls)]
            return s.sse(fr + [dict(choices=[dict(index=0, delta={}, finish_reason=fin)]), dict(choices=[], usage=dict(prompt_tokens=10, completion_tokens=5, total_tokens=15)), '[DONE]'])
        m = dict(role='assistant', content=r.text)
        if calls: m['tool_calls'] = calls
        s.send(200, json.dumps(dict(id='x', object='chat.completion', choices=[dict(index=0, message=m, finish_reason=fin)], usage=dict(prompt_tokens=10, completion_tokens=5, total_tokens=15))).encode(), {})
class LLM:
    def __init__(s, text=None, *tools, frames=None): s.text, s.tools, s.frames = text, tools, frames
def call(name, _id=None, _extra=None, **args): return dict(dict(name=name, args=args), **({'id': _id} if _id else {}), **({'extra': _extra} if _extra else {}))
class HS(http.server.ThreadingHTTPServer):
    daemon_threads = True; request_queue_size = 256; allow_reuse_address = True
    def handle_error(s, *a): pass                # a server that hangs up is part of some checks
FAKE = None
def fake_start():
    global FAKE
    for p in range(int(os.environ.get('FC_FAKE', PORT0 + 80)), PORT0 + 100):
        try: FAKE = HS(('127.0.0.1', p), H); break
        except OSError: pass
    FAKE.routes = {}; FAKE.lock = threading.Lock()
    threading.Thread(target=FAKE.serve_forever, daemon=True).start()
class Fake:
    """f = Fake(handler or a list of answers, the last one is repeated); f.url, f.reqs"""
    def __init__(s, *f, host=None):
        s.key = '@' + host if host else uid('k'); s.reqs = []; s.url = 'http://127.0.0.1:%d/%s' % (FAKE.server_address[1], s.key)
        if len(f) == 1 and callable(f[0]) and not isinstance(f[0], LLM): g = f[0]
        else:
            it, L, last = iter(f or ({},)), threading.Lock(), [None]
            def g(rec):
                with L: last[0] = next(it, last[0]); return last[0]
        FAKE.routes[s.key] = (g, s.reqs)
def pmap(f, xs, n=10):
    with cf.ThreadPoolExecutor(n) as p: return list(p.map(f, xs))

# ---------- MCP
class Mcp:
    def __init__(s, srv, tok, url=None, ver='2025-06-18', init=True):
        s.srv, s.tok, s.url, s.sid, s.ids = srv, tok, url or srv.b + '/mcp', None, itertools.count(1)
        if init: s.info = s.rpc('initialize', dict(protocolVersion=ver, capabilities={}, clientInfo=dict(name='t', version='1'))); s.post(dict(jsonrpc='2.0', method='notifications/initialized'))
    def post(s, body):
        h = {'accept': 'application/json, text/event-stream'}
        if s.sid: h['mcp-session-id'] = s.sid
        c, j, hd = s.srv.req('POST', s.url, body, h=h, auth=s.tok); s.status = c; s.sid = hd.get('mcp-session-id', s.sid)
        if isinstance(j, str) and 'data:' in j: j = json.loads('\n'.join(l[5:].strip() for l in j.split('\n') if l.startswith('data:')))
        return j
    def rpc(s, m, p=None): return s.post(dict(jsonrpc='2.0', id=next(s.ids), method=m, params=p or {}))
    def call(s, _t, **a):
        r = s.rpc('tools/call', dict(name=_t, arguments=a))
        if not isinstance(r, dict) or 'result' not in r: raise Bad('mcp %s: %s' % (_t, short(r)))
        c = r['result']; t = c['content'][0].get('text') if c.get('content') else None
        try: t = json.loads(t)
        except Exception: pass
        return bool(c.get('isError')), t
def agent_key(s):
    return s.api('POST', '/api-keys', dict(label=uid('agent'), scopes=['workflow:read', 'workflow:write', 'workflow:run', 'workflow:activate', 'datastore:read', 'datastore:write']))['token']

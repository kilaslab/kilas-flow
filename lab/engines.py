"""The two servers, and one run on each: {node name: [[items of an output]]}, status, error"""
import http.cookiejar, json, os, subprocess, time, urllib.error, urllib.parse, urllib.request, uuid
import lib
from lib import Server, short
PEM = subprocess.run(['openssl', 'genpkey', '-algorithm', 'RSA', '-pkeyopt', 'rsa_keygen_bits:2048'], capture_output=True, text=True).stdout
def fake(k): return PEM if 'privatekey' in k.lower().replace('_', '') else 'robot@example.com' if k.lower() == 'email' else 'fake'
class KF:
    def __init__(s, d):
        s.s = Server('world', env=dict(SSL_CERT_FILE=d + '/c.pem', TZ='UTC', KILASFLOW_FILES_ROOT=d + '/files'), wrap=['unshare', '-m', 'bash', '-c', 'mount --bind "$0" /etc/hosts && mount --bind "$(dirname "$0")/resolv" "$(readlink -f /etc/resolv.conf)" && exec "$1"', d + '/hosts'])
        t = s.s.api('GET', '/credential-types'); t = t if isinstance(t, list) else t.get('items') or t.get('types'); s.types = {x['id'] if 'id' in x else x['type']: x for x in t}
        n = s.s.api('GET', '/node-types'); n = n if isinstance(n, list) else n.get('items') or n.get('nodeTypes'); s.defs = {(x['type'], str(x['version'])): x for x in n}; s.any = {x['type']: x for x in n}; s.creds = {}
    def cred(s, t):
        if t in s.creds: return s.creds[t]
        d = s.types.get(t); s.creds[t] = None
        if not d: return None
        f = {}
        for p in d.get('properties') or d.get('fields') or []:
            k = p['key']; l = k.lower(); v = p.get('default')
            if v in (None, '') and (p.get('required') or l in ('privatekey', 'email', 'apikey', 'accesstoken', 'token', 'clientid', 'clientsecret', 'user', 'password')):
                v = 'https://cred.example.com' if 'url' in l or 'host' in l or 'domain' in l else fake(k)
            if v not in (None, ''): f[k] = v if isinstance(v, str) else json.dumps(v)
        try: s.creds[t] = c = s.s.cred(t, **f)
        except Exception as e: s.creds[t] = None; print('CRED-KF', t, short(str(e), 200)); return None
        if 'OAuth2' in t:
            try:
                c1, j, h = s.s.req('POST', '/api/v1/credentials/%s/oauth/start' % c, {}, h=dict(origin=s.s.b, cookie=s.s.cookie), auth=False)
                if c1 < 300:
                    a = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(j['authorizeUrl']).query)); ck = h.get('set-cookie', '').split(';')[0]
                    c2, x, _ = s.s.req('GET', a['redirect_uri'] + '?' + urllib.parse.urlencode(dict(code='c', state=a['state'], scope=a.get('scope', ''))), h={'cookie': ck}, auth=False)
                    if c2 >= 400: print('OAUTH-KF', t, c2, short(x, 200))
                else: print('OAUTH-KF', t, c1, short(j, 200))
            except Exception as e: print('OAUTH-KF', t, short(repr(e), 200))
        return c
    def run(s, w, name):
        nodes = [dict(id='kf-start', name='kf start', type='n8n-nodes-base.manualTrigger', typeVersion=1, position=[-300, 0], parameters={})] + w['nodes']
        cs = dict(w['connections']); cs['kf start'] = dict(main=[[dict(node=w['start'], type='main', index=0)]])
        r = s.s.api('POST', '/workflows/import', dict(format='n8n', name=name, workflow=dict(name=name, nodes=nodes, connections=cs, settings=w['settings'])))
        wid = r['workflow']['id']; iss = r.get('issues') or r.get('unsupported') or (r.get('report') or {}).get('issues') or []
        v = s.s.api('GET', '/workflows/' + wid); v = v.get('latestVersion', v); v = v.get('document') or v.get('definition') or v
        o = dict(nodes={}, issues=iss, status='?', error=None); names = {n['id']: n['name'] for n in v['nodes']}; o['types'] = {n['name']: n['type'] for n in v['nodes']}
        for n in v['nodes']:
            n.setdefault('parameters', {})
            d = s.defs.get((n['type'], str(n['typeVersion']))) or s.any.get(n['type']) or {}; want = d.get('credentials') or []
            n['credentials'] = {}
            auth = (n['parameters'] or {}).get('authentication'); typ = (n['parameters'] or {}).get('nodeCredentialType') or (n['parameters'] or {}).get('genericAuthType')
            if typ and n['type'].endswith(('.httpRequest', '.httpRequestTool', '.toolHttpRequest')) and auth not in (None, 'none'): want = [dict(type=typ, required=True)]
            for q in want:
                vis = q.get('visibleWhen') or []
                if vis and not any((n['parameters'] or {}).get(x['key'], x['equals']) == x['equals'] for x in vis): continue
                if not q.get('required') and n['type'].endswith('httpRequest'): continue
                c = s.cred(q['type'])
                if c: n['credentials'][q['type']] = c; break
        c, j = s.s.try_('PUT', '/workflows/' + wid, {k: v[k] for k in ('schemaVersion', 'name', 'nodes', 'connections', 'settings') if k in v})
        if c >= 300: o.update(status='unsaved', error=short(j, 600)); return o
        c, j = s.s.try_('POST', '/workflows/%s/run' % wid, {})
        if c >= 300:
            er = [(names.get((x.get('value') or {}).get('nodeId'), ''), x.get('message')) for x in (j.get('errors') or [])] if isinstance(j, dict) else []
            o.update(status='refused', error=er or short(j, 400)); return o
        eid = j.get('id') or j.get('executionId'); end = time.time() + 40
        while True:
            e = s.s.get(eid)
            if e['status'] in ('succeeded', 'failed', 'cancelled') or e['status'] == 'waiting' or time.time() > end: break
            time.sleep(.15)
        o['status'] = e['status']; o['errs'] = {}
        for r in e.get('nodeRuns') or []:
            nm = names.get(r['nodeId'], r['nodeId'])
            if r.get('status') == 'skipped': continue
            if nm == 'kf start': continue
            x = lib.clean(r.get('output')) or []
            o['nodes'].setdefault(nm, []).append(x if isinstance(x, list) else [x])
            if r.get('error'): o['errs'][nm] = (r['error'] or {}).get('message')
        o['error'] = (e.get('error') or {}).get('message') if isinstance(e.get('error'), dict) else e.get('error')
        if e['status'] not in ('succeeded', 'failed', 'cancelled'): s.s.try_('POST', '/executions/%s/cancel' % eid)
        s.s.try_('DELETE', '/workflows/' + wid); return o
def unflat(t):
    a = json.loads(t); done = {}
    def get(i):
        if i in done: return done[i]
        v = a[i]
        if isinstance(v, dict): o = done[i] = {}; [o.__setitem__(k, get(int(x)) if isinstance(x, str) else x) for k, x in v.items()]; return o
        if isinstance(v, list): o = done[i] = []; [o.append(get(int(x)) if isinstance(x, str) else x) for x in v]; return o
        return v
    return get(0)
class N8N:
    def __init__(s, d, image, port=5678):
        s.b = 'http://127.0.0.1:%d' % port; s.jar = {}; s.o = urllib.request.build_opener(urllib.request.ProxyHandler({}), lib._NR); s.bid = str(uuid.uuid4()); s.creds = {}
        subprocess.run(['docker', 'run', '-d', '--name', 'n8n', '--network', 'host', '-v', d + '/hosts:/etc/hosts:ro', '-v', d + '/resolv:/etc/resolv.conf:ro', '-v', d + '/c.pem:/ca.pem:ro', '-e', 'NODE_EXTRA_CA_CERTS=/ca.pem', '-e', 'N8N_PORT=%d' % port, '-e', 'N8N_LISTEN_ADDRESS=127.0.0.1', '-e', 'N8N_DIAGNOSTICS_ENABLED=false', '-e', 'N8N_VERSION_NOTIFICATIONS_ENABLED=false', '-e', 'N8N_TEMPLATES_ENABLED=false', '-e', 'N8N_SECURE_COOKIE=false', '-e', 'GENERIC_TIMEZONE=Asia/Jakarta', '-e', 'TZ=UTC', '-e', 'N8N_RUNNERS_ENABLED=true', '-e', 'EXECUTIONS_DATA_SAVE_ON_SUCCESS=all', '-e', 'N8N_PERSONALIZATION_ENABLED=false', '-e', 'N8N_BLOCK_ENV_ACCESS_IN_NODE=false', image], check=True)
        for _ in range(240):
            try:
                x = s.req('GET', '/rest/settings')
                if x[0] == 200 and isinstance(x[1], dict) and x[1].get('data'): break
            except Exception: pass
            time.sleep(1)
        else: print(subprocess.run(['docker', 'logs', 'n8n'], capture_output=True, text=True).stdout[-3000:]); raise SystemExit('n8n did not start')
        me = dict(email='owner@example.com', password='Correct-Horse-9x')
        print('n8n setup', s.req('POST', '/rest/owner/setup', dict(me, firstName='A', lastName='B'))[0], 'login', s.req('POST', '/rest/login', dict(emailOrLdapLoginId=me['email'], password=me['password']))[0])
        c, j = s.req('GET', '/rest/workflows?take=1'); print('n8n signed in', c, sorted(s.jar), short(str(j), 200))
        if c != 200 or not s.jar or not isinstance(j, dict): raise SystemExit('n8n refuses the session')
        s.nt = {}
        for x in s.types_('nodes'): s.nt.setdefault(x['name'], []).append(x)
        s.ct = {x['name']: x for x in s.types_('credentials')}; print('n8n types', len(s.nt), len(s.ct))
    def types_(s, k):
        ex = lambda c: subprocess.run(['docker', 'exec', 'n8n', 'sh', '-c', c], capture_output=True, text=True).stdout
        out = []; ps = sorted(set(ex('find / -name %s.json -path "*dist/types*" 2>/dev/null' % k).split()))
        for p in ps:
            x = json.loads(ex('cat ' + p)); pre = '' if k == 'credentials' else '@n8n/n8n-nodes-langchain.' if 'langchain' in p else 'n8n-nodes-base.'
            for d in x:
                if pre and not d['name'].startswith(pre): d['name'] = pre + d['name']
            out += x; print('types', k, p[-90:], len(x))
        if not out: raise SystemExit('no types')
        return out
    def req(s, m, p, body=None, t=60):
        r = urllib.request.Request(s.b + p, method=m, data=json.dumps(body).encode() if body is not None else None, headers=dict({'content-type': 'application/json', 'browser-id': s.bid, 'push-ref': s.bid}, **({'cookie': '; '.join('%s=%s' % c for c in s.jar.items())} if s.jar else {})))
        try: x = s.o.open(r, timeout=t)
        except urllib.error.HTTPError as e: x = e
        b = x.read()
        for c in x.headers.get_all('set-cookie') or []:
            k, _, v = c.split(';')[0].partition('='); s.jar[k.strip()] = v.strip()
        try: return x.status, json.loads(b)
        except ValueError: return x.status, b.decode('utf8', 'replace')
    def props(s, t):
        d = s.ct.get(t); out = []
        while d:
            out += d.get('properties') or []; e = (d.get('extends') or [None])[0]; d = s.ct.get(e)
        return out
    def cred(s, t):
        if t in s.creds: return s.creds[t]
        s.creds[t] = None
        if t not in s.ct: return None
        f = {}
        for p in s.props(t):
            k = p['name']; l = k.lower(); v = p.get('default')
            if k in f: continue
            if p.get('type') == 'hidden': f[k] = v; continue
            if v in (None, '') and p.get('type') == 'string': v = 'https://cred.example.com' if 'url' in l or 'host' in l or 'domain' in l else fake(k)
            f[k] = v
        if 'OAuth2' in t: f['oauthTokenData'] = dict(access_token='at', refresh_token='rt', token_type='Bearer', expires_in=3600, scope='x')
        c, j = s.req('POST', '/rest/credentials', dict(name=t, type=t, data=f))
        if c >= 300: print('CRED-N8N', t, c, short(j, 200)); return None
        s.creds[t] = dict(id=j['data']['id'], name=t); return s.creds[t]
    def want(s, n):
        ds = s.nt.get(n['type'])
        if not ds: return None
        v = n.get('typeVersion', 1); d = next((d for d in ds if v == d['version'] or isinstance(d['version'], list) and v in d['version']), ds[0]); p = dict(n.get('parameters') or {})
        for q in d.get('properties') or []:
            if q['name'] not in p and q.get('default') is not None and s.shown(q, p, v): p[q['name']] = q['default']
        t = p.get('nodeCredentialType') if p.get('authentication') == 'predefinedCredentialType' else p.get('genericAuthType') if p.get('authentication') == 'genericCredentialType' else None
        if t: return [t]
        return [c['name'] for c in d.get('credentials') or [] if s.shown(c, p, v)]
    def shown(s, q, p, v):
        o = q.get('displayOptions') or {}
        def m(k, vals):
            x = v if k == '@version' else p.get(k.lstrip('/'))
            for y in vals:
                if isinstance(y, dict) and '_cnd' in y:
                    (op, z), = y['_cnd'].items()
                    try:
                        if {'eq': x == z, 'not': x != z, 'gte': op == 'gte' and x >= z, 'lte': op == 'lte' and x <= z, 'gt': op == 'gt' and x > z, 'lt': op == 'lt' and x < z, 'exists': x is not None, 'between': op == 'between' and z['from'] <= x <= z['to']}.get(op): return True
                    except Exception: pass
                elif x == y: return True
            return False
        return all(m(k, a) for k, a in (o.get('show') or {}).items()) and not any(m(k, a) for k, a in (o.get('hide') or {}).items())
    def run(s, w, name):
        o = dict(nodes={}, status='?', error=None, errs={}); path = 'k' + uuid.uuid4().hex[:12]; nodes = []
        for n in w['nodes']:
            n = json.loads(json.dumps(n)); t = s.want(n)
            if t is None: o.update(status='unknown node', error=n['type']); return o
            n['credentials'] = {}
            for x in t:
                c = s.cred(x)
                if c: n['credentials'][x] = c; break
            nodes.append(n)
        resp = any(n['type'].endswith('.respondToWebhook') for n in nodes)
        nodes.append(dict(id='kf-start', name='kf start', type='n8n-nodes-base.webhook', typeVersion=2, position=[-300, 0], webhookId=path, parameters=dict(httpMethod='GET', path=path, responseMode='responseNode' if resp else 'onReceived', options={})))
        cs = dict(w['connections']); cs['kf start'] = dict(main=[[dict(node=w['start'], type='main', index=0)]])
        c, j = s.req('POST', '/rest/workflows', dict(name=name, nodes=nodes, connections=cs, settings=dict(w['settings'], saveDataSuccessExecution='all', saveDataErrorExecution='all', executionTimeout=40)))
        if c >= 300: o.update(status='unsaved', error=short(j, 300)); return o
        d = j['data']; wid = d['id']; c, j = s.req('POST', '/rest/workflows/%s/activate' % wid, dict(versionId=d.get('versionId')))
        if c >= 300: o.update(status='refused', error=short(j, 400)); return o
        try: s.req('GET', '/webhook/' + path, t=35)
        except Exception: pass
        end = time.time() + 40; e = None
        while time.time() < end:
            c, j = s.req('GET', '/rest/executions?filter=%s' % urllib.parse.quote(json.dumps(dict(workflowId=wid)))); r = (j.get('data') or {}).get('results') if isinstance(j, dict) else None
            e = (r or [None])[0]
            if e and e.get('status') not in ('running', 'new'): break
            time.sleep(.2)
        if not e: o.update(status='no run'); return o
        o['status'] = e['status']; c, j = s.req('GET', '/rest/executions/%s' % e['id'])
        try: rd = unflat(j['data']['data'])['resultData']
        except Exception as x: o['error'] = 'unread %r' % x; rd = {}
        for nm, runs in (rd.get('runData') or {}).items():
            if nm == 'kf start': continue
            for r in runs:
                da = r.get('data') or {}; k = next(iter(da), None); outs = [[it.get('json') for it in (x or [])] for x in (da.get('main') if 'main' in da else da.get(k) or []) or []]
                o['nodes'].setdefault(nm, []).append(outs)
                if r.get('error'): o['errs'][nm] = str((r['error'] or {}).get('message'))[:300] + ' ' + str((r['error'] or {}).get('description') or '')[:200]
        er = rd.get('error') or {}; o['error'] = er.get('message'); o['errnode'] = (er.get('node') or {}).get('name') if isinstance(er.get('node'), dict) else None
        s.req('POST', '/rest/workflows/%s/deactivate' % wid, {}); return o

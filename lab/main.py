"""Runs the most viewed templates on KilasFlow and on n8n against the same stand-ins, and prints where a step's output or its requests differ.
Only ids, node types, settings' names, error texts and short values of our own stand-in data are printed."""
import collections, glob, json, os, re, sys, time, traceback, urllib.parse
import world, tpl, engines
from lib import short
D = os.environ['FC_WORK']; PART, PARTS = [int(x) for x in os.environ.get('PART', '0/1').split('/')]; ONLY = set(os.environ.get('ONLY', '').split()); MAX = int(os.environ.get('MAX', '10000'))
def load(f):
    d = json.load(open(f)); d = d.get('workflow', d); d = d.get('workflow', d); return d
T = []
OWN = os.environ.get('OWN')
for f in sorted(glob.glob(('own' if OWN else sys.argv[1]) + '/*.json')):
    i = os.path.basename(f)[:-5]
    if not i.isdigit() or ONLY and i not in ONLY: continue
    try: w = load(f); p = tpl.prepare(w)
    except Exception as e: print('SKIP', i, 'prepare', repr(e)[:150]); continue
    if isinstance(p, str): print('SKIP', i, p); continue
    T.append((int(i), p))
T.sort(); T = [t for k, t in enumerate(T) if k % PARTS == PART][:MAX]
BASE = '''api.openai.com openrouter.ai api.groq.com api.deepseek.com api.x.ai api.mistral.ai api.perplexity.ai api.anthropic.com generativelanguage.googleapis.com www.googleapis.com oauth2.googleapis.com accounts.google.com
sheets.googleapis.com gmail.googleapis.com docs.googleapis.com drive.googleapis.com tasks.googleapis.com youtube.googleapis.com people.googleapis.com api.telegram.org slack.com files.slack.com api.notion.com api.airtable.com content.airtable.com graph.facebook.com graph.microsoft.com
login.microsoftonline.com api.linkedin.com www.linkedin.com api.github.com discord.com serpapi.com en.wikipedia.org example.com www.example.com lookaside.fbsbx.com hooks.slack.com api.cohere.com api.hubapi.com api.twitter.com api.x.com upload.twitter.com api.supabase.co api.pinecone.io hacker-news.firebaseio.com hn.algolia.com api.elevenlabs.io'''.split()
SRC = set(h.lower() for f in glob.glob('../nodes/*.go') + glob.glob('../internal/credential*/*.go') + glob.glob('../packs/**/*.json', recursive=True) if not f.endswith('_test.go') for h in re.findall(r'https?://([A-Za-z0-9.-]+\.[a-z]{2,})', open(f, errors='replace').read()))
hosts = set(BASE) | SRC | {'cred.example.com', 'api.openweathermap.org'} | {h for _, (w, i) in T for h in i['hosts']}
print('templates', len(T), 'hosts', world.up(hosts, D))
K = engines.KF(D); N = engines.N8N(D, os.environ['N8N_IMAGE'])
TS = re.compile(r'\d{4}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d(\.\d+)?)?\s*(Z|[+-]\d\d:?\d\d)?'); ID = re.compile(r'[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|(?<![0-9])1[78]\d{8}(\d{3})?(?![0-9])')
MAIL = re.compile(r'[\w.+-]+(@|%40)(?!x\.id|example)[\w-]+\.[\w.]+')
def mask(t): return t if OWN else MAIL.sub('<mail>', str(t))
def shape(b): return b if OWN else {k: type(v).__name__ for k, v in b.items()} if isinstance(b, dict) else type(b).__name__
def where(u, v):
    """two long texts from their first difference on"""
    if isinstance(u, str) and isinstance(v, str) and len(u) + len(v) > 120:
        i = next((i for i, (x, y) in enumerate(zip(u, v)) if x != y), min(len(u), len(v))); i = max(0, i - 12); return '@%d %r' % (i, u[i:i + 60]), '@%d %r' % (i, v[i:i + 60])
    return short(u, 90), short(v, 90)
def nothing(runs): return not any(trim(list(r)) for r in runs)
def norm(v):
    if isinstance(v, str): return ID.sub('<id>', TS.sub('<t>', v))
    if isinstance(v, bool) or v is None: return v
    if isinstance(v, (int, float)): return '<id>' if 1.7e9 < v < 1.9e9 or 1.7e12 < v < 1.9e12 else float('%.10g' % v)
    return v
def diff(a, b, p='', out=None):
    """a = ours, b = n8n's"""
    out = [] if out is None else out
    if len(out) > 12 or p.count('.') + p.count('[]') > 14: return out
    if isinstance(a, dict) and isinstance(b, dict):
        for k in b:
            if k not in a: (b[k] is None) or out.append((p + '.' + k, 'missing', None, b[k]))
            else: diff(a[k], b[k], p + '.' + k, out)
        for k in a:
            if k not in b and a[k] is not None: out.append((p + '.' + k, 'extra', a[k], None))
    elif isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b): out.append((p, 'count', len(a), len(b)))
        for x, y in zip(a, b): diff(x, y, p + '[]', out)
    elif norm(a) != norm(b): out.append((p, 'value', a, b))
    return out
def trim(o):
    while o and not o[-1]: o = o[:-1]
    return o
def calls():
    with world.L: c = list(world.CALLS); world.CALLS.clear()
    return c
def key(c): return (c['m'], c['host'], mask(re.sub(r'/[A-Za-z0-9_%:!\'-]{20,}', '/*', urllib.parse.unquote(c['path']))))
seen = collections.Counter(); tot = collections.Counter(); t0 = time.time(); LIMIT = float(os.environ.get('MINUTES', '45')) * 60
for i, (w, info) in T:
    if time.time() - t0 > LIMIT: print('TIME is over at', i); break
    w['start'] = info['start']; res = {}
    for e, x in (('kf', K), ('n8n', N)):
        if e == 'n8n' and res['kf']['status'] == 'refused' and any(y.get('severity') == 'blocking' and y.get('field') != 'credentials' for y in res['kf']['issues']): res[e] = dict(nodes={}, status='not tried', error=None, errs={}, calls=[]); continue
        world.reset(i, [], info['cols'], info['tabs'])
        try: res[e] = x.run(w, 'tpl %d' % i)
        except Exception as ex: res[e] = dict(nodes={}, status='broke', error=short(repr(ex), 300), errs={}); print('BROKE', i, e, short(traceback.format_exc()[-500:], 500))
        res[e]['calls'] = calls()
    a, b = res['kf'], res['n8n']; types = {n['name']: n['type'].split('.')[-1] + '@' + str(n.get('typeVersion')) for n in w['nodes']}
    tot[a['status'] + ' / ' + b['status']] += 1
    block = [x for x in a.get('issues') or [] if x.get('severity') == 'blocking' and x.get('field') != 'credentials']
    print('RUN', i, info['trigger'], 'kf=%s n8n=%s' % (a['status'], b['status']), 'steps %d/%d' % (len(a['nodes']), len(b['nodes'])), 'blocked ' + ','.join(sorted({types.get(x.get('nodeName') or x.get('node') or '', '?') for x in block})) if block else '')
    for x in block:
        k = ('blocked', types.get(x.get('nodeName') or x.get('node') or ''), str(x.get('field')), re.sub(r'"[^"]*"', '"…"', str(x.get('reason') or x.get('message')))[:160]); seen[k] += 1
        if seen[k] <= 1: print('  BLOCK', k[1], k[2], short(str(x.get('reason') or x.get('message')), 330))
    if a['status'] in ('refused', 'unsaved', 'broke') and not block:
        for nm, m in a['error'] if isinstance(a['error'], list) else [('', a['error'])]:
            k = ('refused', types.get(nm), re.sub(r'"[^"]*"', '"…"', str(m))[:200]); seen[k] += 1
            if seen[k] <= 3:
                ids = {n.get('id'): n for n in w['nodes']}; n = next((n for j, n in ids.items() if j and j in str(m)), None)
                blank = lambda v: {q: blank(z) for q, z in v.items()} if isinstance(v, dict) else [blank(z) for z in v][:4] if isinstance(v, list) else v if v in ('', None, True, False) else '=' if str(v).startswith('=') else type(v).__name__
                print('  REFUSED', types.get(nm) or n and types.get(n['name']), short(str(m), 300), short(blank(n['parameters']), 700) if n else '')
    if a['status'] == 'failed' and b['status'] not in ('success', 'error'): print('  OURS', [(types.get(k), short(str(v), 250)) for k, v in (a.get('errs') or {}).items()])
    if a['status'] in ('refused', 'unsaved', 'broke') or b['status'] in ('refused', 'unsaved', 'broke', 'unknown node', 'no run', 'not tried'):
        if b['status'] in ('refused', 'unsaved', 'unknown node'): print('  N8N', short(str(b['error']), 200))
        continue
    order = [n for n in b['nodes'] if n in types]; stop = False
    if OWN and i >= 9600:
        for nm in order:
            if nm in (w['start'], 'Data', 'Other'): continue
            q = {x['name']: x['parameters'] for x in w['nodes']}[nm]; e = (((q.get('assignments') or {}).get('assignments') or [{}])[0].get('value')) or {k: v for k, v in q.items() if v not in ({}, [])}
            print('SHOW', i, types[nm], json.dumps(e, ensure_ascii=False)[:600], '=> N8N', short((b.get('errs') or {}).get(nm) and 'ERROR ' + b['errs'][nm] or [r for r in b['nodes'][nm]], 1500), '|| OURS', short((a.get('errs') or {}).get(nm) and 'ERROR ' + a['errs'][nm] or a['nodes'].get(nm), 500))
    for nm in order + [n for n in a['nodes'] if n not in b['nodes'] and n in types]:
        t = types[nm]; ea, eb = (a.get('errs') or {}).get(nm), (b.get('errs') or {}).get(nm); lines = []
        sub = any(k != 'main' for k in (w['connections'].get(nm) or {}))          # a model, a tool: its own output has another shape
        if nm not in a['nodes']: lines.append('not run here' + (', n8n ran it with error %s' % short(eb, 150) if eb else ''))
        elif nm not in b['nodes']:
            if nothing(a['nodes'][nm]): continue          # entered in the run, and nothing came out
            lines.append('ran only here, with %s items' % sum(len(o) for r in a['nodes'][nm] for o in r))
        elif bool(ea) != bool(eb): lines.append('error here: %s | n8n: %s' % (short(ea, 260), short(eb, 260)))
        elif not ea and not sub:
            ra, rb = a['nodes'][nm], b['nodes'][nm]
            if len(ra) != len(rb): lines.append('ran %d times, n8n %d' % (len(ra), len(rb)))
            for x, y in list(zip(ra, rb))[:3]:
                if '.filter' in {n['name']: n['type'] for n in w['nodes']}[nm]: y = y[:1]
                for p, kind, u, v in diff(trim(x), trim(y)):
                    l = '%s %s ours=%s n8n=%s' % ((re.sub(r'^(\[\])+', '', p), kind) + tuple(mask(z) for z in where(u, v)))
                    if l not in lines: lines.append(l)
        if lines:
            if not OWN and not stop:
                plain = lambda v: {q: plain(z) for q, z in v.items() if z not in ({}, [], '')} if isinstance(v, dict) else [plain(z) for z in v][:3] if isinstance(v, list) else v if v in (None, True, False) or isinstance(v, (int, float)) or re.fullmatch(r'[a-zA-Z_]{1,24}', str(v)) else '=' if str(v).startswith('=') else 'str'
                lines.append('SET ' + short(json.dumps(plain({x['name']: x['parameters'] for x in w['nodes']}.get(nm)), ensure_ascii=False), 420))
            if not OWN and any(re.search('lineage|^ran [0-9]+ times', l) for l in lines):
                num = {n['name']: j for j, n in enumerate(w['nodes'])}
                lines.append('GRAPH at %d: ' % num[nm] + ' '.join('%d:%s' % (num[n['name']], types[n['name']].split('@')[0]) for n in w['nodes'] if 'sticky' not in n['type']) + ' | ' + ' '.join('%d.%d>%d.%s' % (num[f], o, num[c['node']], c.get('index', 0)) for f, outs in w['connections'].items() if f in num for o, l in enumerate(outs.get('main') or []) for c in l or [] if c['node'] in num)[:900])
            k = (t, tuple(re.sub(r'ours=.*', '', l)[:60] for l in lines[:3])); seen[k] += 1
            tot['differs ' + t.split('@')[0]] += 1
            if seen[k] <= (999 if OWN else 3):
                print('  DIFF', t, json.dumps({x['name']: x['parameters'] for x in w['nodes']}.get(nm), ensure_ascii=False)[:420] if OWN else '', '(after an earlier difference)' if stop else ''); [print('     ', l) for l in lines[:10] + [l for l in lines[10:] if l.startswith(('SET', 'GRAPH'))]]
            stop = True
    ca, cb = a['calls'], b['calls']; A, B = collections.defaultdict(list), collections.defaultdict(list)
    [A[key(c)].append(c) for c in ca]; [B[key(c)].append(c) for c in cb]
    for k in B:
        if 'token' in k[2] or k[1] in ('sheets.googleapis.com',) or k[2].endswith(('/about', '/v1.0/me')): continue
        if k not in A:
            s = ('call', k[0], k[1], re.sub(r'\d+', '#', k[2])[:60]); seen[s] += 1
            if seen[s] <= 2: print('  CALL only n8n', *k, short(shape(B[k][0]['body']), 200), sorted(B[k][0]['q']))
        else:
            for x, y in list(zip(A[k], B[k]))[:2]:
                low = lambda q: {k.lower(): v for k, v in q.items()}
                d = [z for z in diff(x['body'], y['body'], 'body') + diff(low(x['q']), low(y['q']), 'query') if z[0] not in ('body.disable_web_page_preview',) and z[3] not in ([], {}, '') ]
                d = [z for z in d if not re.search(r'\.(model|stream|stream_options|temperature|max_tokens|tools|messages|system|user|appendAttribution)\b', z[0])] if k[1] in ('api.openai.com', 'api.anthropic.com', 'openrouter.ai', 'generativelanguage.googleapis.com') else d
                if d:
                    s = ('body', k[1], re.sub(r'\d+', '#', k[2])[:60], tuple(z[0][:40] + z[1] for z in d[:3])); seen[s] += 1
                    if seen[s] <= 2: print('  BODY', *k); [print('      %s %s ours=%s n8n=%s' % ((z[0], z[1]) + tuple(mask(t) for t in where(z[2], z[3])))) for z in d[:6]]
    for k in A:
        if k not in B and 'token' not in k[2] and k[1] != 'sheets.googleapis.com' and not k[2].endswith(('/about', '/v1.0/me', '/calendars/primary')):
            s = ('ourcall', k[0], k[1], re.sub(r'\d+', '#', k[2])[:60]); seen[s] += 1
            if seen[s] <= 2: print('  CALL only here', *k, short(shape(A[k][0]['body']), 200), A[k][0]['code'])
    sys.stdout.flush()
print('SUMMARY'); [print('  ', v, k) for k, v in tot.most_common()]
print('REPEATED'); [print('  ', v, short(str(k), 260)) for k, v in seen.most_common(150) if v > 1]
K.s.stop()

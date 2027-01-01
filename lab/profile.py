"""Counts only: which node types, operations and settings the most viewed templates use. No text of a template is printed."""
import collections, glob, json, re, sys
C = collections.Counter; tpl, cnt, vers, ops, keys, vals, cred = C(), C(), C(), C(), C(), C(), C()
SEL = re.compile(r'^[a-zA-Z][A-Za-z0-9_.-]{0,29}$')
def short(t): return t.split('.')[-1] if t.startswith(('n8n-nodes-base.', '@n8n/')) else t
def walk(t, p, v, d=0):
    if d > 4: return
    if isinstance(v, dict):
        if v.get('__rl'): yield p + '.mode=' + str(v.get('mode')); return
        for k, x in v.items():
            if d and not SEL.match(k): k = '*'
            yield from walk(t, p + '.' + k if p else k, x, d + 1)
    elif isinstance(v, list):
        for x in v[:20]: yield from walk(t, p + '[]', x, d + 1)
    else:
        if isinstance(v, bool): yield '%s=%s' % (p, v)
        elif isinstance(v, str) and v.startswith('='): yield p + '={expr}'
        elif isinstance(v, str) and SEL.match(v): yield '%s=%s' % (p, v)
        else: yield p + '=' + type(v).__name__
n = 0
for f in glob.glob(sys.argv[1] + '/*.json'):
    if f.endswith('verified.json'): continue
    n += 1; d = json.load(open(f)); seen = set()
    for x in d['nodes']:
        t = short(x.get('type', '?'))
        if t == 'stickyNote': continue
        p = x.get('parameters') or {}; cnt[t] += 1; seen.add(t); vers[t, str(x.get('typeVersion'))] += 1
        r, o = p.get('resource'), p.get('operation') or p.get('mode') or p.get('event')
        ops[t, str(r if isinstance(r, str) else '-')[:30], str(o if isinstance(o, str) else '-')[:30]] += 1
        for c in x.get('credentials') or {}: cred[t, c] += 1
        for s in set(walk(t, '', p)): vals[t, s] += 1
    for t in seen: tpl[t] += 1
print('TEMPLATES', n)
for t, c in tpl.most_common(110): print('TYPE', t, c, cnt[t], ' '.join('%s:%d' % (v, k) for (a, v), k in vers.most_common() if a == t))
top = [t for t, _ in tpl.most_common(75)]
for t in top:
    for (a, r, o), k in ops.most_common():
        if a == t and k > 1: print('OP', t, r, o, k)
for t in top:
    out = [(s, k) for (a, s), k in vals.most_common() if a == t and k >= 3][:90]
    print('SET', t, ' | '.join('%s:%d' % x for x in out))

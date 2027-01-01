"""A public template made runnable on both engines: its trigger becomes a step that hands over one fixed item."""
import json, re
STICKY = 'n8n-nodes-base.stickyNote'
def istrigger(t):
    k = t.split('.')[-1].lower()
    return k.endswith('trigger') or k in ('webhook', 'start', 'cron', 'interval', 'emailreadimap') or k == 'evaluationtrigger'
def refs(w, name):
    """fields that expressions take from the trigger's item: {path}"""
    t = json.dumps(w); out = set()
    for m in re.finditer(r"\$\((?:\\?['\"])%s(?:\\?['\"])\)\.(?:item|first\(\)|last\(\)|all\(\)\[0\])\.json((?:\.\w+|\[\\?['\"][^\]'\"\\]+\\?['\"]\])+)" % re.escape(name), t): out.add(m[1])
    for m in re.finditer(r"\$json((?:\.\w+|\[\\?['\"][^\]'\"\\]+\\?['\"]\])+)", t): out.add(m[1])
    r = set()
    for p in out:
        ks = re.findall(r"\.(\w+)|\[\\?['\"]([^\]'\"\\]+)", p); ks = [a or b for a, b in ks]
        while ks and ks[-1] in ('length', 'toString', 'trim', 'split', 'replace', 'toLowerCase', 'toUpperCase', 'map', 'join', 'includes', 'slice', 'match', 'filter', 'find', 'replaceAll', 'isEmpty', 'isNotEmpty', 'toJsonString', 'toDateTime', 'format', 'first', 'last', 'extractEmail', 'startsWith', 'substring', 'toNumber', 'parseJson', 'removeMarkdown', 'some', 'reduce', 'forEach', 'indexOf', 'toFixed', 'endsWith', 'toTitleCase'): ks.pop()
        if ks: r.add(tuple(ks))
    return r
def value(k):
    l = k.lower()
    if 'mail' in l: return 'budi@x.id'
    if 'phone' in l or l in ('wa', 'number'): return '628123456789'
    if 'url' in l or 'link' in l: return 'https://example.com/a'
    if 'date' in l or 'time' in l: return '2027-01-04T09:00:00+07:00'
    if l in ('id', 'count', 'amount', 'price', 'total', 'qty', 'quantity', 'age'): return 3
    return 'isi ' + k
def item(node, w):
    t = node['type'].split('.')[-1]; p = node.get('parameters') or {}; name = node['name']
    if t == 'manualTrigger': return {}
    if t in ('scheduleTrigger', 'cron', 'interval'): return {'timestamp': '2027-01-01T09:00:00.000+07:00', 'Readable date': 'January 1st 2027, 9:00:00 am', 'Readable time': '9:00:00 am', 'Day of week': 'Friday', 'Year': '2027', 'Month': 'January', 'Day of month': '01', 'Hour': '09', 'Minute': '00', 'Second': '00', 'Timezone': 'Asia/Jakarta (UTC+07:00)'}
    if t == 'chatTrigger': return {'sessionId': 's1', 'action': 'sendMessage', 'chatInput': 'Halo, tolong bantu saya'}
    if t == 'telegramTrigger': return {'update_id': 5, 'message': {'message_id': 6, 'from': {'id': 77, 'is_bot': False, 'first_name': 'Budi', 'username': 'budi', 'language_code': 'id'}, 'chat': {'id': 77, 'first_name': 'Budi', 'type': 'private'}, 'date': 1798700000, 'text': 'Halo dunia'}}
    if t == 'formTrigger':
        f = {(x.get('fieldName') or x.get('fieldLabel') or 'field'): (3 if x.get('fieldType') == 'number' else '2027-01-04' if x.get('fieldType') == 'date' else 'budi@x.id' if x.get('fieldType') == 'email' else (((x.get('fieldOptions') or {}).get('values') or [{'option': 'x'}])[0].get('option', 'x')) if x.get('fieldType') == 'dropdown' else value(x.get('fieldLabel') or '')) for x in ((p.get('formFields') or {}).get('values') or [])}
        return dict(f, submittedAt='2027-01-01T09:00:00.000+07:00', formMode='test')
    if t == 'webhook': base = {'headers': {'content-type': 'application/json', 'user-agent': 'x'}, 'params': {}, 'query': {}, 'body': {}, 'webhookUrl': 'https://example.com/w', 'executionMode': 'production'}
    elif t == 'gmailTrigger': base = {'id': 'm1', 'threadId': 't1', 'snippet': 'Halo', 'From': 'Budi <budi@x.id>', 'To': 'me@example.com', 'Subject': 'Pesanan', 'payload': {'mimeType': 'text/plain'}, 'labels': [{'id': 'INBOX', 'name': 'INBOX'}], 'text': 'Halo', 'html': '<p>Halo</p>', 'subject': 'Pesanan', 'from': {'value': [{'address': 'budi@x.id', 'name': 'Budi'}], 'text': 'Budi <budi@x.id>'}, 'headers': {}, 'date': '2027-01-01T02:00:00.000Z'}
    elif t == 'whatsAppTrigger': base = {'messaging_product': 'whatsapp', 'metadata': {'display_phone_number': '62800', 'phone_number_id': '1'}, 'contacts': [{'profile': {'name': 'Budi'}, 'wa_id': '628123'}], 'messages': [{'from': '628123', 'id': 'wamid.0', 'timestamp': '1798700000', 'text': {'body': 'Halo'}, 'type': 'text'}], 'field': 'messages'}
    elif t == 'googleDriveTrigger': base = {'id': 'f1', 'name': 'nota.pdf', 'mimeType': 'application/pdf', 'webViewLink': 'https://drive.google.com/file/d/f1/view', 'createdTime': '2026-12-30T00:00:00.000Z', 'parents': ['p1']}
    elif t == 'googleSheetsTrigger': base = {'row_number': 2}
    elif t in ('slackTrigger',): base = {'type': 'message', 'user': 'U1', 'text': 'Halo', 'channel': 'C1', 'ts': '1798700000.000100', 'event_ts': '1798700000.000100'}
    elif t == 'executeWorkflowTrigger':
        vs = ((p.get('workflowInputs') or {}).get('values') or []); base = {x['name']: 3 if x.get('type') == 'number' else True if x.get('type') == 'boolean' else [] if x.get('type') == 'array' else {} if x.get('type') == 'object' else value(x['name']) for x in vs if x.get('name')}
    else: base = {'id': 1, 'name': 'Budi'}
    for ks in sorted(refs(w, name)):
        if t == 'webhook' and ks[0] not in ('body', 'query', 'headers', 'params'): continue
        o = base
        for k in ks[:-1]:
            o = o.setdefault(k, {}) if isinstance(o, dict) else None
            if not isinstance(o, dict): break
        if isinstance(o, dict): o.setdefault(ks[-1], value(ks[-1]))
    return base
def walk(v):
    if isinstance(v, dict):
        yield v
        for x in v.values(): yield from walk(x)
    elif isinstance(v, list):
        for x in v: yield from walk(x)
def prepare(w):
    """-> (workflow for both engines, info) or a reason to leave it out"""
    ns = [n for n in w['nodes'] if n.get('type') != STICKY]; cs = w.get('connections') or {}
    names = {n['name'] for n in ns}
    if len(names) < len(ns): return 'two nodes with one name'
    nxt = {a: [e['node'] for k, outs in c.items() if k == 'main' for o in outs or [] for e in o or [] if e and e.get('node')] for a, c in cs.items()}
    def reach(a):
        seen, todo = {a}, [a]
        while todo:
            for b in nxt.get(todo.pop(), []):
                if b not in seen: seen.add(b); todo.append(b)
        return seen
    tr = sorted((n for n in ns if istrigger(n['type']) and not n.get('disabled')), key=lambda n: -len(reach(n['name'])))
    if not tr: return 'no trigger'
    start = tr[0]; keep = reach(start['name'])
    if len(keep) < 2: return 'nothing behind the trigger'
    # what hangs below a kept step: models, tools, memory ...
    changed = True
    while changed:
        changed = False
        for a, c in cs.items():
            if a in keep or a not in names: continue
            if any(e and e.get('node') in keep for k, outs in c.items() if k != 'main' for o in outs or [] for e in o or []): keep.add(a); changed = True
    for other in tr[1:]:
        keep.discard(other['name'])
    nodes = []
    for n in ns:
        if n['name'] not in keep: continue
        n = json.loads(json.dumps(n)); p = n.setdefault('parameters', {}); n.pop('webhookId', None)
        if n['name'] == start['name']:
            n = dict(id=n.get('id') or 'start', name=n['name'], type='n8n-nodes-base.code', typeVersion=2, position=n.get('position', [0, 0]), parameters=dict(jsCode='return [{json: %s}];' % json.dumps(item(start, w), ensure_ascii=False)))
        elif n['type'].endswith('.wait') and p.get('resume', 'timeInterval') in ('timeInterval',): p.update(amount=0, unit='seconds')
        for o in walk(p):                          # one second between batches, and no waiting for retries
            if 'batchInterval' in o: o['batchInterval'] = 1
        if n.get('retryOnFail'): n['waitBetweenTries'] = 10; n['maxTries'] = 2
        nodes.append(n)
    kept = {n['name'] for n in nodes}; conns = {}
    for a, c in cs.items():
        if a not in kept: continue
        conns[a] = {k: [[e for e in o or [] if e and e.get('node') in kept] for o in outs or []] for k, outs in c.items()}
    settings = {k: v for k, v in (w.get('settings') or {}).items() if k in ('executionOrder', 'timezone')}
    settings['timezone'] = 'Asia/Jakarta'
    cols, tabs = ['id'], []
    for n in nodes:
        if 'googleSheets' not in n['type'] and 'airtable' not in n['type'] and 'notion' not in n['type']: continue
        p = n['parameters']
        for o in walk(p):
            if isinstance(o.get('schema'), list): cols += [x.get('id') for x in o['schema'] if isinstance(x, dict) and isinstance(x.get('id'), str)]
            if isinstance(o.get('lookupColumn'), str) and not o['lookupColumn'].startswith('='): cols.append(o['lookupColumn'])
            if isinstance(o.get('matchingColumns'), list): cols += [x for x in o['matchingColumns'] if isinstance(x, str)]
        s = p.get('sheetName')
        if isinstance(s, dict):
            v = s.get('value'); nm = s.get('cachedResultName')
            if s.get('mode') == 'name' and isinstance(v, str) and not v.startswith('='): tabs.append((None, v))
            elif s.get('mode') in ('list', 'id'):
                try: gid = 0 if v in ('gid=0', '') else int(str(v).replace('gid=', ''))
                except ValueError: gid = None
                if gid is not None: tabs.append((gid, nm or 'Sheet%d' % (gid + 1)))
            elif s.get('mode') == 'url':
                m = re.search(r'gid=(\d+)', str(v)); m and tabs.append((int(m[1]), nm or 'Sheet%s' % m[1]))
        elif isinstance(s, str) and s and not s.startswith('='): tabs.append((None, s))
    after = {b for a in kept for b in nxt.get(a, [])}
    for ks in sorted(refs(dict(nodes=nodes), '\0')):
        if len(ks) == 1 and len(cols) < 24: cols.append(ks[0])
    cols = [c for c in dict.fromkeys(cols) if c and c != 'row_number'][:30]; seen, tb = set(), []
    for gid, t in tabs:
        if t in seen or (gid is not None and any(gid == x for x, _ in tb)): continue
        seen.add(t); tb.append((gid, t))
    if not any(x == 0 for x, _ in tb): tb.append((0, 'Sheet1' if 'Sheet1' not in seen else 'Sheet0'))
    for i, (gid, t) in enumerate(tb):
        if gid is None: tb[i] = (5000 + i, t)
    hosts = set(h.lower() for h in re.findall(r'https?://([A-Za-z0-9.-]+\.[A-Za-z]{2,})', json.dumps(w)))
    return dict(nodes=nodes, connections=conns, settings=settings), dict(start=start['name'], trigger=start['type'].split('.')[-1], cols=cols, tabs=tb, hosts=hosts)

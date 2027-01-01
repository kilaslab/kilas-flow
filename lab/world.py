"""Stand-ins for every service a template calls, under the services' own names. Both engines get the same answers."""
import base64, hashlib, json, os, re, ssl, subprocess, threading, time, urllib.parse
import lib, gs, gd, g
from lib import HS, H
IP = '127.0.0.9'; CALLS = []; L = threading.RLock()
class S: tpl = None; sheets = None; drive = None; cols = ['id', 'name', 'email', 'status']
PNG = base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==')
PDF = b'%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>endobj\n4 0 obj<</Length 38>>stream\nBT /F1 12 Tf 20 100 Td (Halo PDF) Tj ET\nendstream endobj\n5 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF'
HTML = b'<!doctype html><html><head><title>Toko Budi</title><meta name="description" content="Kopi"></head><body><h1>Toko Budi</h1><p class="price">Rp10.000</p><a href="https://example.com/a">A</a><a href="https://example.com/b">B</a><ul><li>satu</li><li>dua</li></ul></body></html>'
RSS = b'<?xml version="1.0"?><rss version="2.0"><channel><title>Berita</title><link>https://example.com</link><item><title>Satu</title><link>https://example.com/1</link><guid>1</guid><pubDate>Fri, 01 Jan 2027 03:00:00 GMT</pubDate><description>Isi satu</description></item><item><title>Dua</title><link>https://example.com/2</link><guid>2</guid><pubDate>Thu, 31 Dec 2026 03:00:00 GMT</pubDate><description>Isi dua</description></item></channel></rss>'
def reset(tpl, ids, cols, tabs):
    """a fresh Google for every run: the spreadsheets and files that the template names exist"""
    S.cols = cols or ['id', 'name', 'email', 'status']; S.tabs = tabs or []
    S.sheets = gs.Google(); S.drive = gd.Drive()
    g.G.mail, g.G.drafts, g.G.labels, g.G.sent, g.G.tasks, g.G.hist, g.G.cals, g.G.n, g.G.atts = {}, {}, {}, [], {}, [], {'primary': {}}, 0, {}
    g.addmail(g.mime('Pesanan baru', text='Halo, saya mau pesan 2 kopi.', files=[('nota.pdf', PDF)]), ['INBOX', 'UNREAD'], when=1798700000)
    g.addmail(g.mime('Tanya stok', fr='ani@x.id', text='Ada stok?', mid='<a2@x.id>'), ['INBOX', 'UNREAD'], when=1798700600)
    g.newev('primary', id='ev0', summary='Rapat', start=dict(dateTime='2027-01-04T09:00:00+07:00', timeZone='Asia/Jakarta'), end=dict(dateTime='2027-01-04T10:00:00+07:00', timeZone='Asia/Jakarta'), created='2026-12-30T00:00:00.000Z', updated='2026-12-30T00:00:00.000Z')
    with L: CALLS.clear()
def book(id):
    b = S.sheets.books.get(id)
    if not b:
        names = S.tabs or ['Sheet1']; tabs = []
        for i, (gid, t) in enumerate([x if isinstance(x, (list, tuple)) else (None, x) for x in names]):
            T = gs.Tab(gid if gid is not None else i * 7, t); tabs.append(T)
            for c, n in enumerate(S.cols): T.c[(0, c)] = n
            for r in (1, 2):
                for c, n in enumerate(S.cols): T.c[(r, c)] = '%s %d' % (n, r) if c else 'row%d' % r
        b = S.sheets.books[id] = gs.Book(id, *tabs)
    return b
def file(id):
    if id not in S.drive.f and id not in ('root',): S.drive.add(id=id, name='nota.pdf', mimeType='application/pdf', data=PDF, t=1798700000)
# ---------- models
def gen(s, root=None, d=0, key=''):
    root = root or s
    if not isinstance(s, dict) or d > 8: return 'x'
    if '$ref' in s:
        x = root
        for p in s['$ref'].lstrip('#/').split('/'): x = x.get(p, {}) if isinstance(x, dict) else {}
        return gen(x, root, d + 1, key)
    for k in ('anyOf', 'oneOf', 'allOf'):
        if s.get(k): return gen(next((x for x in s[k] if x.get('type') != 'null'), s[k][0]), root, d + 1, key)
    if 'const' in s: return s['const']
    if s.get('enum'): return s['enum'][0]
    t = s.get('type'); t = next((x for x in t if x != 'null'), 'string') if isinstance(t, list) else t; t = (t or ('object' if 'properties' in s else 'string')).lower()
    if t == 'object': return {k: gen(v, root, d + 1, k) for k, v in (s.get('properties') or {}).items()}
    if t == 'array': return [gen(s.get('items') or {}, root, d + 1, key)]
    if t in ('number', 'integer'): return 3
    if t == 'boolean': return True
    if t == 'null': return None
    f = s.get('format')
    return {'date-time': '2027-01-05T09:00:00+07:00', 'date': '2027-01-05', 'email': 'budi@x.id', 'uri': 'https://example.com/a'}.get(f) or 'isi ' + (key or 'teks')
def schema_in(text):
    """the last JSON Schema written out in a prompt"""
    dec = json.JSONDecoder(); found = None
    for m in re.finditer(r'\{', text):
        try: o, _ = dec.raw_decode(text[m.start():])
        except ValueError: continue
        if isinstance(o, dict) and ('properties' in o or o.get('type') in ('array', 'object') or 'anyOf' in o): found = o if not found or len(json.dumps(o)) > len(json.dumps(found)) else found
    return found
def think(text, tools, schema, after):
    """(text, [(tool, args)]) for what a model is asked. tools: [(name, schema)]; after: a tool has answered already"""
    last = [t for t in tools if 'format_final' in t[0] or 'final_answer' in t[0].lower() or t[0] in ('extract', 'output')]
    work = [t for t in tools if t not in last]
    if work and not after: return None, [(work[0][0], gen(work[0][1] or {}))]
    if last: return None, [(last[0][0], gen(last[0][1] or {}))]
    s = schema or schema_in(text)
    if s: return json.dumps(gen(s), ensure_ascii=False), []
    if re.search(r'\bjson\b', text, re.I): return '{"name":"Budi","value":3,"items":[{"title":"Kopi"}]}', []
    return 'Jawaban dari model.', []
def texts(x):
    if isinstance(x, str): return x
    if isinstance(x, list): return '\n'.join(texts(y) for y in x)
    if isinstance(x, dict): return '\n'.join(texts(x[k]) for k in ('system', 'instructions', 'systemInstruction', 'role_text', 'content', 'text', 'parts', 'input', 'contents', 'messages') if k in x)
    return ''
def vector(t, n): return [round(int(hashlib.md5(('%s%d' % (t, i)).encode()).hexdigest()[:6], 16) / 16777215 - .5, 6) for i in range(n)]
def openai(r):
    p, b = r['path'], r['body'] or {}
    if r['m'] == 'GET': return dict(object='list', data=[dict(id=m, object='model') for m in ('gpt-4o-mini', 'gpt-4o')])
    if p.endswith('/chat/completions'):
        ms = b.get('messages', []); rf = (b.get('response_format') or {}).get('json_schema', {}).get('schema')
        t, c = think(texts(ms), [(x['function']['name'], x['function'].get('parameters')) for x in b.get('tools') or []], rf, any(m['role'] == 'tool' for m in ms))
        return lib.LLM(t, *[lib.call(n, _id='call_1', **a) for n, a in c])
    if p.endswith('/responses'):
        i = b.get('input'); ms = i if isinstance(i, list) else []; fmt = (b.get('text') or {}).get('format') or {}
        t, c = think(texts([b.get('instructions') or '', i]), [(x['name'], x.get('parameters')) for x in b.get('tools') or [] if x.get('type') == 'function'], fmt.get('schema'), any(m.get('type') == 'function_call_output' for m in ms))
        o = [dict(type='function_call', id='fc_%d' % k, call_id='call_%d' % k, name=n, arguments=json.dumps(a), status='completed') for k, (n, a) in enumerate(c)] or [dict(type='message', id='msg_1', role='assistant', status='completed', content=[dict(type='output_text', text=t, annotations=[], logprobs=[])])]
        return dict(id='resp_1', object='response', created_at=1798700000, status='completed', model=b.get('model'), output=o, error=None, incomplete_details=None, parallel_tool_calls=True, tool_choice='auto', tools=[], usage=dict(input_tokens=10, output_tokens=5, total_tokens=15, input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0)))
    if p.endswith('/embeddings'):
        import struct
        xs = b.get('input'); xs = xs if isinstance(xs, list) else [xs]; n = b.get('dimensions') or (3072 if '3-large' in b.get('model', '') else 1536); out = []
        for i, x in enumerate(xs): v = vector(str(x), n); out.append(dict(object='embedding', index=i, embedding=base64.b64encode(struct.pack('<%df' % n, *v)).decode() if b.get('encoding_format') == 'base64' else v))
        return dict(object='list', data=out, model=b.get('model'), usage=dict(prompt_tokens=1, total_tokens=1))
    if 'transcriptions' in p or 'translations' in p: return dict(text='Halo, saya mau pesan kopi.')
    if p.endswith('/speech'): return 200, b'ID3\x03audio', {'content-type': 'audio/mpeg'}
    if 'images' in p: return dict(created=1798700000, data=[dict(b64_json=base64.b64encode(PNG).decode(), url='https://example.com/a.png')])
    if 'moderations' in p: return dict(id='m', model='omni', results=[dict(flagged=False, categories={}, category_scores={})])
    return generic(r)
def anthropic(r):
    b = r['body'] or {}
    if r['m'] == 'GET': return dict(data=[dict(id='claude-sonnet-4-5', type='model')], has_more=False)
    ms = b.get('messages', []); after = any(isinstance(m.get('content'), list) and any(c.get('type') == 'tool_result' for c in m['content']) for m in ms)
    t, c = think(texts([b.get('system') or '', ms]), [(x['name'], x.get('input_schema')) for x in b.get('tools') or []], None, after)
    cont = [dict(type='tool_use', id='toolu_1', name=n, input=a) for n, a in c] or [dict(type='text', text=t)]
    return dict(id='msg_1', type='message', role='assistant', model=b.get('model'), content=cont, stop_reason='tool_use' if c else 'end_turn', stop_sequence=None, usage=dict(input_tokens=10, output_tokens=5))
def gemini(r):
    if '/openai/' in r['path']: return openai(r)
    p, b = r['path'], r['body'] or {}
    if r['m'] == 'GET': return dict(models=[dict(name='models/gemini-2.5-flash', supportedGenerationMethods=['generateContent'])])
    if 'embedContent' in p: return dict(embedding=dict(values=vector(texts(b.get('content')), 768)))
    if 'batchEmbed' in p: return dict(embeddings=[dict(values=vector(texts(x.get('content')), 768)) for x in b.get('requests', [])])
    cs = b.get('contents', []); gc = b.get('generationConfig') or {}
    tl = [(f['name'], f.get('parameters') or f.get('parametersJsonSchema')) for x in b.get('tools') or [] for f in x.get('functionDeclarations') or x.get('function_declarations') or []]
    after = any('functionResponse' in q for c in cs for q in c.get('parts', []))
    t, c = think(texts([b.get('systemInstruction') or '', cs]), tl, gc.get('responseSchema') or gc.get('responseJsonSchema'), after)
    o = dict(candidates=[dict(index=0, finishReason='STOP', content=dict(role='model', parts=[dict(functionCall=dict(name=n, args=a)) for n, a in c] or [dict(text=t)]))], usageMetadata=dict(promptTokenCount=10, candidatesTokenCount=5, totalTokenCount=15), modelVersion='gemini-2.5-flash')
    if 'streamGenerateContent' in p: return 200, ('data: %s\n\n' % json.dumps(o)).encode(), {'content-type': 'text/event-stream'}
    return o
# ---------- apps
def google(r):
    h, p = r['host'], urllib.parse.unquote(r['path'])
    if h == 'oauth2.googleapis.com' or p.endswith('/token'): return dict(access_token='at', expires_in=3600, token_type='Bearer', scope='x', refresh_token='rt')
    if h == 'sheets.googleapis.com':
        m = re.match(r'/v4/spreadsheets/([^/:?]+)', p); m and book(m[1]); return S.sheets(r)
    if p.startswith(('/drive/v3', '/upload/drive')):
        if p == '/drive/v3/about': return dict(user=dict(emailAddress='me@example.com', displayName='Me'))
        if p.startswith('/drive/v3/files/generateIds'): return dict(ids=['gen1'])
        for i in re.findall(r'/files/([^/?]+)', p) + re.findall(r'(?:addParents)=([^&]+)', r['qs']) + [x for x in ((r['body'] or {}).get('parents') or [])]: file(urllib.parse.unquote(i))
        for i in re.findall(r'"parents"\s*:\s*\[\s*"([^"]+)"', r['raw'][:4000].decode('utf8', 'replace')): file(i)
        return S.drive(r)
    with g.L:
        if p.startswith('/calendar/v3/'):
            x = p.split('/'); c = x[4] if len(x) > 4 and x[3] == 'calendars' else None
            if c and c not in ('primary', g.G.me): g.G.cals.setdefault(c, dict(g.G.cals['primary']))
            return g.cal(r, r['path'][13:] and p[13:], r['m'], r['q'], r['body'], 'https://' + h + r['p'])
        if '/gmail/v1/users/' in p: return g.gm(r, re.sub(r'^.*/gmail/v1/users/[^/]+/', '', p), r['m'], r['q'], r['body'])
        if p.startswith('/tasks/v1/'): return g.tk(r, p[10:], r['m'], r['q'], r['body'])
    if h == 'docs.googleapis.com':
        d = re.sub(r'.*/documents/?', '', p).split(':')[0] or 'doc1'
        if p.endswith(':batchUpdate'): return dict(documentId=d, replies=[{}])
        return dict(documentId=d, title='Catatan', revisionId='r1', body=dict(content=[dict(startIndex=1, endIndex=12, paragraph=dict(elements=[dict(startIndex=1, endIndex=12, textRun=dict(content='Halo dunia\n', textStyle={}))], paragraphStyle=dict(namedStyleType='NORMAL_TEXT')))]))
    if 'youtube' in p or h.startswith('youtube'):
        v = dict(kind='youtube#video', id='vid1', snippet=dict(title='Video', description='Isi', channelId='UC1', channelTitle='Kanal', tags=['a'], categoryId='22', publishedAt='2026-12-01T00:00:00Z', thumbnails=dict(default=dict(url='https://example.com/a.jpg'))), statistics=dict(viewCount='10', likeCount='2'), contentDetails=dict(duration='PT1M5S', relatedPlaylists=dict(uploads='UU1')), status=dict(privacyStatus='private'))
        if '/search' in p: v = dict(v, id=dict(kind='youtube#video', videoId='vid1'))
        if r['m'] == 'GET': return dict(kind='list', items=[v], pageInfo=dict(totalResults=1, resultsPerPage=1))
        return v
    return generic(r)
def telegram(r):
    k = r['path'].rsplit('/', 1)[-1]; b = r['body'] if isinstance(r['body'], dict) else r['q']
    if r['path'].endswith('.oga'): return 200, b'OggS' + b'\0' * 60, {'content-type': 'application/octet-stream'}
    if r['path'].startswith('/file/'): return 200, PNG, {'content-type': 'application/octet-stream'}
    if k == 'getFile': return dict(ok=True, result=dict(file_id='f', file_unique_id='u', file_size=len(PNG), file_path='voice/a.oga' if 'voice' in str((b or {}).get('file_id')) else 'photos/a.jpg'))
    if k.startswith(('send', 'edit')):
        if k == 'sendMessage' and not (b or {}).get('text') and b is not None and not r['raw'].startswith(b'--'): return 400, dict(ok=False, error_code=400, description='Bad Request: message text is empty'), {}
        return dict(ok=True, result=dict(message_id=7, date=1798700000, chat=dict(id=(b or {}).get('chat_id', 1), type='private', first_name='Budi'), text=(b or {}).get('text', '')))
    return dict(ok=True, result=True)
def slack(r):
    p = r['path']
    if 'files.getUploadURLExternal' in p: return dict(ok=True, upload_url='https://files.slack.com/upload/v1/x', file_id='F1')
    if 'completeUpload' in p: return dict(ok=True, files=[dict(id='F1', title='a')])
    if 'conversations.list' in p: return dict(ok=True, channels=[dict(id='C1', name='general')], response_metadata=dict(next_cursor=''))
    if 'history' in p or 'replies' in p: return dict(ok=True, messages=[dict(type='message', user='U1', text='halo', ts='1798700000.000100')], has_more=False)
    if 'users' in p: return dict(ok=True, user=dict(id='U1', name='budi', real_name='Budi', profile=dict(email='budi@x.id')), members=[dict(id='U1', name='budi')])
    return dict(ok=True, channel='C1', ts='1798700000.000100', message=dict(text='x', ts='1798700000.000100', user='U0', type='message'))
def notion(r):
    p = r['path']; rich = lambda t: [dict(type='text', text=dict(content=t, link=None), plain_text=t, href=None, annotations={})]
    props = {n: dict(id=str(i), name=n, type='title' if i == 0 else 'rich_text', **({'title': rich('Isi')} if i == 0 else {'rich_text': rich('teks')})) for i, n in enumerate(['Name'] + S.cols[1:4])}
    pg = dict(object='page', id='11111111-1111-1111-1111-111111111111', created_time='2026-12-30T00:00:00.000Z', last_edited_time='2026-12-30T00:00:00.000Z', archived=False, in_trash=False, url='https://www.notion.so/1', parent=dict(type='database_id', database_id='2'), properties=props, icon=None, cover=None)
    db = dict(object='database', id='22222222-2222-2222-2222-222222222222', title=rich('DB'), url='https://www.notion.so/2', properties={k: dict(id=v['id'], name=k, type=v['type'], **{v['type']: {}}) for k, v in props.items()}, data_sources=[dict(id='33333333-3333-3333-3333-333333333333', name='DB')], parent=dict(type='workspace'))
    if p.endswith('/query'): return dict(object='list', results=[pg], has_more=False, next_cursor=None)
    if '/data_sources/' in p: return dict(db, object='data_source', id='33333333-3333-3333-3333-333333333333')
    if '/databases' in p: return db
    if p.endswith('/children'): return dict(object='list', results=[dict(object='block', id='44444444-4444-4444-4444-444444444444', type='paragraph', has_children=False, paragraph=dict(rich_text=rich('isi blok'), color='default'))], has_more=False, next_cursor=None)
    if '/search' in p: return dict(object='list', results=[pg], has_more=False, next_cursor=None)
    return pg
def airtable(r):
    b = r['body'] or {}; rec = dict(id='rec1', createdTime='2026-12-30T00:00:00.000Z', fields={c: '%s 1' % c for c in S.cols[1:5]})
    if '/meta/' in r['path']: return dict(tables=[dict(id='tbl1', name='T', primaryFieldId='f0', fields=[dict(id='f%d' % i, name=c, type='singleLineText') for i, c in enumerate(S.cols)])]) if 'tables' in r['path'] else dict(bases=[dict(id='app1', name='B', permissionLevel='create')])
    if r['m'] in ('POST', 'PATCH', 'PUT') and isinstance(b.get('records'), list): return dict(records=[dict(id=x.get('id') or 'rec9', createdTime='2026-12-30T00:00:00.000Z', fields=x.get('fields', {})) for x in b['records']])
    if r['m'] in ('POST', 'PATCH', 'PUT'): return dict(id='rec9', createdTime='2026-12-30T00:00:00.000Z', fields=b.get('fields', {}))
    if r['m'] == 'DELETE': return dict(records=[dict(id='rec1', deleted=True)])
    return rec if re.search(r'/rec\w+$', r['path']) else dict(records=[rec])
def graph(r):
    p = r['path']; b = r['body'] or {}
    if r['host'] == 'graph.facebook.com':
        if p.endswith('/messages'): return dict(messaging_product='whatsapp', contacts=[dict(input=str(b.get('to')), wa_id=str(b.get('to')))], messages=[dict(id='wamid.1')])
        if p.endswith('/media'): return dict(id='med1')
        return dict(id='1', url='https://lookaside.fbsbx.com/a.png', mime_type='image/png', file_size=70, messaging_product='whatsapp', permalink='https://instagram.com/p/1', status_code='FINISHED')
    return dict(id='g1', value=[dict(id='g1', name='Satu', subject='Halo')])
def generic(r):
    p = r['path'].lower(); a = r['h'].get('accept', '')
    if p.startswith('/paged/'):   # three pages of two: /paged/list, /paged/obj, /paged/next, /paged/404, /paged/more
        k = p.split('/')[2]; at = int(r['q'].get('page') or (r['body'] or {}).get('page') or 1); rows = [dict(id=at * 10 + i, page=at) for i in (1, 2)] if at < 4 else []
        if k == 'list': return 200, json.dumps(rows).encode(), {'content-type': 'application/json'}
        if k == '404' and at > 3: return 404, dict(error='no more'), {}
        if k == '500' and at > 2: return 500, dict(error='broken'), {}
        if k == 'next': return dict(rows=rows, next='https://example.com/paged/next?page=%d' % (at + 1) if at < 3 else None)
        return dict(rows=rows, page=at, has_more=at < 3)
    if re.search(r'\.(png|jpe?g|gif|webp|ico)$', p): return 200, PNG, {'content-type': 'image/png'}
    if p.endswith('.pdf'): return 200, PDF, {'content-type': 'application/pdf'}
    if p.endswith('.csv'): return 200, b'id,name\n1,Budi\n2,Ani\n', {'content-type': 'text/csv'}
    if re.search(r'rss|feed|atom|\.xml$', r['host'] + p): return 200, RSS, {'content-type': 'application/rss+xml'}
    if re.search(r'^(www\.)?[a-z0-9-]+\.(com|org|net|io|id)$', r['host']) and r['m'] == 'GET' and '/api' not in p and 'json' not in p or r['m'] == 'GET' and not re.search(r'api|json|/v\d|graphql|webhook|status|task|result', r['host'] + p) and 'application/json' != a.strip(): return 200, HTML, {'content-type': 'text/html; charset=utf-8'}
    one = dict(id=1, name='Budi', title='Judul satu', email='budi@x.id', url='https://example.com/a', link='https://example.com/a', text='isi', content='isi', description='ket', price=10.5, status='active', date='2027-01-01', created_at='2026-12-30T00:00:00Z')
    two = dict(one, id=2, name='Ani', title='Judul dua', email='ani@x.id')
    return dict(one, success=True, data=[one, two], results=[one, two], items=[one, two], result='ok', message='ok', task_id='t1', status='completed', output='https://example.com/a.png')
def route(r):
    h = r['host'].split(':')[0]
    if h in ('api.openai.com', 'openrouter.ai', 'api.groq.com', 'api.deepseek.com', 'api.x.ai', 'api.mistral.ai', 'api.perplexity.ai', 'api.together.xyz'): return openai(r)
    if h == 'api.anthropic.com': return anthropic(r)
    if h == 'generativelanguage.googleapis.com': return gemini(r)
    if h.endswith('googleapis.com') or h == 'accounts.google.com': return google(r)
    if h == 'api.telegram.org': return telegram(r)
    if h.endswith('slack.com') and '/api/' in r['path']: return slack(r)
    if h == 'api.notion.com': return notion(r)
    if h == 'api.airtable.com': return airtable(r)
    if h in ('graph.facebook.com', 'graph.microsoft.com', 'graph.instagram.com'): return graph(r)
    if h == 'login.microsoftonline.com' or re.search(r'/(oauth2?|token)(/|$)', r['path']) and r['m'] == 'POST': return dict(access_token='at', expires_in=3600, token_type='Bearer', refresh_token='rt')
    return generic(r)
class W(H):
    def any(s):
        raw = b''; n = int(s.headers.get('content-length') or 0); raw = s.rfile.read(n) if n else b''
        if 'chunked' in (s.headers.get('transfer-encoding') or ''):
            while True:
                k = int(s.rfile.readline().split(b';')[0], 16); raw += s.rfile.read(k); s.rfile.readline()
                if not k: break
        if (s.headers.get('content-encoding') or '') == 'gzip':
            import gzip; raw = gzip.decompress(raw)
        u = urllib.parse.urlsplit(s.path)
        try: b = json.loads(raw)
        except Exception: b = None
        r = dict(m=s.command, path=u.path, p=s.path, host=s.headers.get('host', '').split(':')[0], q=dict(urllib.parse.parse_qsl(u.query, keep_blank_values=True)), qs=u.query, h={k.lower(): v for k, v in s.headers.items()}, raw=raw, body=b, t=time.time())
        try: a = route(r)
        except Exception as e: import traceback; traceback.print_exc(); a = (500, dict(error='stand-in: %r' % e), {})
        with L: CALLS.append(dict(m=r['m'], host=r['host'], path=r['path'], q=r['q'], body=b if b is not None else raw[:300].decode('utf8', 'replace'), code=a[0] if isinstance(a, tuple) else 200))
        s.answer(r, a)
    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = do_HEAD = do_OPTIONS = any
def up(hosts, d):
    os.makedirs(d, exist_ok=True); hosts = sorted(h for h in set(hosts) if re.fullmatch(r'[a-z0-9]([a-z0-9.-]{0,60}[a-z0-9])?\.[a-z]{2,}', h))
    open(d + '/hosts', 'w').write('127.0.0.1 localhost\n' + ''.join('%s %s\n' % (IP, h) for h in hosts)); os.chmod(d + '/hosts', 0o644); open(d + '/resolv', 'w').write('nameserver 127.0.0.9\noptions timeout:1 attempts:1\n')   # nothing but the stand-ins answers
    open(d + '/san', 'w').write('[req]\ndistinguished_name=dn\nx509_extensions=v\nprompt=no\n[dn]\nCN=stand-in\n[v]\nbasicConstraints=critical,CA:TRUE\nsubjectAltName=' + ','.join('DNS:' + h for h in hosts) + '\n')
    subprocess.run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '30', '-config', d + '/san', '-keyout', d + '/k.pem', '-out', d + '/c.pem'], check=True, capture_output=True); os.chmod(d + '/c.pem', 0o644)
    for port in (443, 80):
        v = HS((IP, port), W)
        if port == 443: c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain(d + '/c.pem', d + '/k.pem'); v.socket = c.wrap_socket(v.socket, server_side=True, do_handshake_on_connect=False)
        threading.Thread(target=v.serve_forever, daemon=True).start()
    return len(hosts)

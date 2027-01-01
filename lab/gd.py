"""A stand-in for Google Drive v3 and Google Docs v1, from Google's references."""
from gs import *
import email, email.policy, base64
FOLDER = 'application/vnd.google-apps.folder'
DRIVE = json.load(open('drive.json'))
LIMITS = {'application/vnd.google-apps.document': ['text/plain', 'text/html', 'application/pdf', 'application/rtf', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', 'text/markdown', 'application/zip', 'application/epub+zip', 'application/vnd.oasis.opendocument.text'],
  'application/vnd.google-apps.spreadsheet': ['text/csv', 'application/pdf', 'text/tab-separated-values', 'application/zip', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', 'application/x-vnd.oasis.opendocument.spreadsheet', 'application/vnd.oasis.opendocument.spreadsheet']}
def bad(msg='Invalid Value', reason='invalid', code=400, loc='q'): return code, dict(error=dict(code=code, message=msg, errors=[dict(message=msg, domain='global', reason=reason, location=loc, locationType='parameter')])), {}
def iso(t): return datetime.datetime.fromtimestamp(t, datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%S.') + '%03dZ' % (t * 1000 % 1000)
def mask(obj, f, schema='File'):
    if f == '*': return obj
    names = re.findall(r'[A-Za-z0-9]+(?:\([^)]*\))?', f); out = {}
    for n in names:
        b = re.match(r'[A-Za-z0-9]+', n)[0]
        if b not in DRIVE['schemas'][schema]['properties']: raise Err(400, 'Invalid field selection ' + b)
        if b in obj: out[b] = obj[b]
    return out
def split(f):
    out, d, cur = [], 0, ''
    for ch in f:
        d += (ch == '(') - (ch == ')')
        if ch == ',' and not d: out.append(cur); cur = ''
        else: cur += ch
    return [x.strip() for x in out + [cur] if x.strip()]
class Drive:
    def __init__(s, **files):
        s.f = {}; s.n = 0; s.L = threading.RLock(); s.log = []; s.hook = None
        s.add(id='ROOT', name='My Drive', mimeType=FOLDER, parents=[])
    def add(s, name, mimeType='text/plain', parents=('ROOT',), data=b'', id=None, t=None, **k):
        s.n += 1; id = id or 'file%d' % s.n; t = t or time.time()
        s.f[id] = dict(kind='drive#file', id=id, name=name, mimeType=mimeType, parents=list(parents), createdTime=iso(t), modifiedTime=iso(t), trashed=False, _d=data, _p=[], webViewLink='https://drive.google.com/file/d/%s/view?usp=drivesdk' % id, owners=[dict(displayName='Me', emailAddress='me@example.com')], **k); s.f[id]['parents'] or s.f[id].pop('parents'); return id
    def view(s, f):
        o = {k: v for k, v in f.items() if k[0] != '_'}
        if not f['mimeType'].startswith('application/vnd.google-apps'): o['size'] = str(len(f['_d'])); o['webContentLink'] = 'https://drive.google.com/uc?id=%s&export=download' % f['id']
        return o
    def match(s, q, f):
        q = q.strip()
        if not q: return True
        toks = re.findall(r"\s*(\(|\)|'(?:\\.|[^'\\])*'|[A-Za-z]+|!=|>=|<=|[=<>])", q)
        if re.sub(r'\s', '', ''.join(toks)) != re.sub(r'\s', '', q): raise ValueError(q)
        un = lambda t: re.sub(r'\\(.)', r'\1', t[1:-1]); out = []; i = 0
        while i < len(toks):
            t = toks[i]
            if t in ('(', ')', 'and', 'or', 'not'): out.append(t); i += 1; continue
            a, op, b = toks[i:i + 3]; i += 3
            if op == 'in' and b == 'parents': v = (un(a) if un(a) != 'root' else 'ROOT') in f.get('parents', [])
            elif a == 'trashed': v = f['trashed'] == (b == 'true') if op == '=' else None
            elif a in ('name', 'fullText') and op == 'contains': v = un(b).lower() in f['name'].lower() or not un(b)
            elif a in ('name', 'mimeType'): v = {'=': f[a] == un(b), '!=': f[a] != un(b)}.get(op) if op != 'contains' else un(b) in f[a]
            elif a in ('createdTime', 'modifiedTime'):
                p = lambda z: datetime.datetime.fromisoformat(z.replace('Z', '+00:00')); x, y = p(f[a]), p(un(b)); v = {'>': x > y, '<': x < y, '>=': x >= y, '<=': x <= y}[op]
            else: raise ValueError(q)
            if v is None: raise ValueError(q)
            out.append(str(v))
        return eval(' '.join(out))
    def __call__(s, r):
        url = 'https://' + r['host'] + r['p']
        pr = gcheck.problems(r['m'], url, None if '/upload/' in r['p'] else r['body'])
        if pr: PROBLEMS.append((r['m'], url, pr)); print('!! GCHECK', r['m'], url, pr, flush=True)
        try:
            if s.hook:
                x = s.hook(r)
                if x is not None: return x
            with s.L: return s.do(r)
        except Err as e: return e.answer()
    def do(s, r):
        p = [urllib.parse.unquote(x) for x in urllib.parse.urlsplit(r['p']).path.split('/') if x]; q = r['q']; up = p[0] == 'upload'; p = p[3 if up else 2:]; b = r['body'] or {}
        fl = q.get('fields', 'kind,id,name,mimeType')
        if p[0] == 'drives': return dict(drives=[dict(id='SD', name='Team')])
        if len(p) == 1 and r['m'] == 'GET':
            try: got = [f for f in s.f.values() if f['id'] != 'ROOT' and s.match(q.get('q', ''), f)]
            except Exception: return bad()
            o = q.get('orderBy', '').split(',')[0].split(' ')
            if o[0]: got.sort(key=lambda f: f[{'name_natural': 'name'}.get(o[0], o[0])], reverse='desc' in o[1:])
            n = int(q.get('pageSize', 100)); at = int(q.get('pageToken', 0)); inner = re.search(r'files(?:\((.*?)\)|/(\S+))?(?=,|$)', q.get('fields', 'files(kind,id,name,mimeType)'))
            out = dict(files=[mask(s.view(f), (inner[1] or '*')) for f in got[at:at + n]])
            if at + n < len(got) and 'nextPageToken' in q.get('fields', 'nextPageToken'): out['nextPageToken'] = str(at + n)
            return out
        if r['m'] == 'POST' and len(p) == 1:
            data, meta = b'', b
            if up:
                if q.get('uploadType') == 'multipart':
                    m = email.message_from_bytes(b'Content-Type: ' + r['h']['content-type'].encode() + b'\r\n\r\n' + r['raw'], policy=email.policy.HTTP); a, c = m.iter_parts(); meta = json.loads(a.get_payload(decode=True)); data = c.get_payload(decode=True); meta.setdefault('mimeType', c.get_content_type())
                    pr = gcheck.problems('POST', 'https://www.googleapis.com/drive/v3/files', meta)
                    if pr: PROBLEMS.append(pr); print('!! meta', pr)
                else: data = r['raw']; meta = dict(mimeType=r['h'].get('content-type'))
            for x in meta.get('parents', []):
                if x != 'root' and x not in s.f: return bad('File not found: %s.' % x, 'notFound', 404, 'fileId')
            id = s.add(meta.get('name', 'Untitled'), meta.get('mimeType', 'application/octet-stream'), ['ROOT' if x == 'root' else x for x in meta.get('parents', ['ROOT'])], data); return mask(s.view(s.f[id]), fl)
        f = s.f.get(p[1] if p[1] != 'root' else 'ROOT')
        if not f: return bad('File not found: %s.' % p[1], 'notFound', 404, 'fileId')
        if len(p) == 2:
            if r['m'] == 'GET':
                if q.get('alt') == 'media':
                    if f['mimeType'].startswith('application/vnd.google-apps'): return bad('Only files with binary content can be downloaded. Use Export with Docs Editors files.', 'fileNotDownloadable', 403, 'alt')
                    return 200, f['_d'], {'content-type': f['mimeType']}
                return mask(s.view(f), fl)
            if r['m'] == 'DELETE': del s.f[f['id']]; return 204, b'', {}
            if r['m'] == 'PATCH':
                if up: f['_d'] = r['raw']
                else:
                    if 'parents' in b: return bad('The parents field is not directly writable in update requests. Use the addParents and removeParents parameters instead.', 'fieldNotWritable', 403)
                    for k in ('name', 'mimeType', 'trashed', 'description'):
                        if k in b: f[k] = b[k]
                    add, rem = q.get('addParents'), (q.get('removeParents') or '').split(',')
                    if add:
                        add = 'ROOT' if add == 'root' else add
                        if add not in s.f: return bad('File not found: %s.' % add, 'notFound', 404, 'addParents')
                        ps = [x for x in f.get('parents', []) if x not in rem]
                        if ps and add not in ps: return bad('Increasing the number of parents is not allowed', 'cannotAddParent', 403)
                        f['parents'] = [add]
                f['modifiedTime'] = iso(time.time()); return mask(s.view(f), fl)
        if p[2] == 'copy':
            id = s.add(b.get('name') or 'Copy of ' + f['name'], f['mimeType'], b.get('parents') or f['parents'], f['_d']); return mask(s.view(s.f[id]), fl)
        if p[2] == 'export':
            if q['mimeType'] not in LIMITS.get(f['mimeType'], ['application/pdf']): return bad('The requested conversion is not supported.', 'badRequest')
            return 200, f['_d'], {'content-type': q['mimeType'] + ('; charset=utf-8' if q['mimeType'].startswith('text') else ''), 'content-disposition': 'attachment; filename="x"'}
        if p[2] == 'permissions':
            if b.get('role') not in ('owner', 'organizer', 'fileOrganizer', 'writer', 'commenter', 'reader'): return bad('The permission role field is required.', 'required')
            if b.get('type') in ('user', 'group') and not b.get('emailAddress'): return bad("The specified emailAddress is invalid or not applicable for the given permission type.", 'invalidSharingRequest')
            if b['role'] == 'owner' and q.get('transferOwnership') != 'true': return bad('The transferOwnership parameter must be enabled when the permission role is \'owner\'.', 'forbidden', 403)
            f['_p'].append(dict(b, q=q)); return dict(kind='drive#permission', id='anyoneWithLink' if b['type'] == 'anyone' else '123', type=b['type'], role=b['role'])
        raise Err(404, 'x')

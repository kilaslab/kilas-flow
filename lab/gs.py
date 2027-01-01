"""A stand-in for Google Sheets, written from developers.google.com/workspace/sheets/api (values, batchUpdate, A1 notation)."""
import sys, os, re, json, time, threading, urllib.parse, datetime
import gcheck
PROBLEMS = []
def colnum(t):
    n = 0
    for x in t.upper(): n = n * 26 + ord(x) - 64
    return n
def colname(i):
    s = ''; i += 1
    while i: s = chr(65 + (i - 1) % 26) + s; i = (i - 1) // 26
    return s
class Err(Exception):
    def __init__(s, code, msg, status='INVALID_ARGUMENT', h=None): s.code, s.msg, s.status, s.h = code, msg, status, h or {}
    def answer(s): return s.code, dict(error=dict(code=s.code, message=s.msg, status=s.status)), s.h
class F:
    """a cell with a number format: v stored, shown as text; date=True when its format is a date"""
    def __init__(s, v, shown, date=False, formula=None): s.v, s.shown, s.date, s.formula = v, shown, date, formula
    def __repr__(s): return 'F(%r,%r)' % (s.v, s.shown)
EPOCH = datetime.date(1899, 12, 30)
def entered(v, fmt=None):
    """USER_ENTERED: as if typed into the page (locale en_US)"""
    if not isinstance(v, str): return v
    if v.startswith("'"): return v[1:]
    if v.startswith('='): return F(3, '3', formula=v)
    t = v.strip()
    if re.fullmatch(r'[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?', t): return num(float(t))
    if re.fullmatch(r'[+-]?\d{1,3}(,\d{3})+(\.\d+)?', t): return F(num(float(t.replace(',', ''))), t)
    if t.upper() in ('TRUE', 'FALSE'): return t.upper() == 'TRUE'
    if re.fullmatch(r'\d+(\.\d+)?%', t): return F(float(t[:-1]) / 100, t)
    m = re.fullmatch(r'(\d{4})-(\d\d?)-(\d\d?)', t)
    try:
        if m: return F((datetime.date(*map(int, m.groups())) - EPOCH).days, t, True)
        m = re.fullmatch(r'(\d\d?)/(\d\d?)/(\d{4})', t)
        if m: return F((datetime.date(int(m[3]), int(m[1]), int(m[2])) - EPOCH).days, t, True)
    except ValueError: pass
    return v
def num(f): return int(f) if f == int(f) and abs(f) < 1e15 else f
def plain(v):
    if isinstance(v, bool): return 'TRUE' if v else 'FALSE'
    if isinstance(v, (int, float)): return repr(v)
    return v
class Tab:
    def __init__(s, gid, title, rows=(), nr=1000, nc=26, frozen=0): s.gid, s.title, s.nr, s.nc, s.frozen = gid, title, nr, nc, frozen; s.c = {}; [s.c.__setitem__((r, c), v) for r, row in enumerate(rows) for c, v in enumerate(row) if v != '' and v is not None]
    def show(s, raw=False):
        if not s.c: return []
        R = max(r for r, _ in s.c) + 1; out = []
        for r in range(R):
            cs = [c for (x, c) in s.c if x == r]; out.append([(lambda v: v.v if isinstance(v, F) else v)(s.c.get((r, c), '')) for c in range(max(cs) + 1 if cs else 0)])
        return out
class Book:
    def __init__(s, id, *tabs, title='Book'): s.id, s.tabs, s.title = id, list(tabs), title
class Google:
    def __init__(s, *books):
        s.books = {b.id: b for b in books}; s.L = threading.RLock(); s.hook = None; s.slow = 0
    def tab(s, b, t):
        for x in b.tabs:
            if x.title == t: return x
    def rng(s, b, a, end_open=True):
        """(tab, r0, c0, r1, c1) zero based, end exclusive, clamped as Google does; starts outside the grid are refused"""
        raw = a; t = None
        m = re.match(r"^'((?:[^']|'')*)'(?:!(.*))?$", a)
        if m: t = m[1].replace("''", "'"); cells = m[2]; tb = s.tab(b, t)
        elif '!' in a: t, cells = a.rsplit('!', 1); tb = s.tab(b, t)
        elif s.tab(b, a): tb, cells = s.tab(b, a), None
        else: tb, cells = b.tabs[0], a
        if not tb: raise Err(400, 'Unable to parse range: ' + raw)
        if cells is None: return tb, 0, 0, tb.nr, tb.nc
        m = re.match(r'^\$?([A-Za-z]{0,3})\$?(\d*)(?::\$?([A-Za-z]{0,3})\$?(\d*))?$', cells)
        if not m or not cells or (m[1] == '' and m[2] == '') or (':' not in cells and not (m[1] and m[2])) or (':' in cells and not (m[3] or m[4])): raise Err(400, 'Unable to parse range: ' + raw)
        c0 = colnum(m[1]) - 1 if m[1] else 0; r0 = int(m[2]) - 1 if m[2] else 0
        if ':' in cells: c1 = colnum(m[3]) if m[3] else tb.nc; r1 = int(m[4]) if m[4] else tb.nr
        else: c1, r1 = c0 + 1, r0 + 1
        if r0 < 0 or r1 < 1: raise Err(400, 'Unable to parse range: ' + raw)
        if c0 >= c1: c0, c1 = c1 - 1, c0 + 1
        if r0 >= r1: r0, r1 = r1 - 1, r0 + 1
        if r0 >= tb.nr or c0 >= tb.nc: raise Err(400, 'Range (%s) exceeds grid limits. Max rows: %d, max columns: %d' % (raw, tb.nr, tb.nc))
        return tb, r0, c0, min(r1, tb.nr), min(c1, tb.nc)
    def read(s, tb, r0, c0, r1, c1, render, dt):
        by = {}
        for (r, c), v in tb.c.items():
            if r0 <= r < r1 and c0 <= c < c1: by.setdefault(r, {})[c] = v
        if not by: return None
        out = []
        for r in range(r0, max(by) + 1):
            row = by.get(r, {}); out.append([s.cell(row.get(c, ''), render, dt) for c in range(c0, max(row) + 1)] if row else [])
        return out
    def cell(s, v, render, dt):
        if render == 'FORMULA' and isinstance(v, F) and v.formula: return v.formula
        if render in ('UNFORMATTED_VALUE', 'FORMULA'):
            if isinstance(v, F): return v.shown if v.date and dt == 'FORMATTED_STRING' else v.v
            return v
        return v.shown if isinstance(v, F) else plain(v)
    def write(s, tb, r0, c0, r1, c1, vals, mode, raw):
        if len(vals) > r1 - r0: raise Err(400, "Requested writing within range [%s], but tried writing to row [%d]" % (raw, r1 + 1))
        n = 0
        for i, row in enumerate(vals):
            if not isinstance(row, list): raise Err(400, 'Invalid value at \'data.values[%d]\' (type.googleapis.com/google.protobuf.ListValue)' % i)
            if len(row) > c1 - c0: raise Err(400, "Requested writing within range [%s], but tried writing to column [%s]" % (raw, colname(c1)))
            for j, v in enumerate(row):
                if v is None: continue
                if isinstance(v, (dict, list)): raise Err(400, "Invalid values[%d][%d]: %s" % (i, j, 'struct_value' if isinstance(v, dict) else 'list_value'))
                if isinstance(v, str) and len(v) > 50000: raise Err(400, 'Your input contains more than the maximum of 50000 characters in a single cell.')
                n += 1; k = (r0 + i, c0 + j)
                if v == '': tb.c.pop(k, None)
                else: tb.c[k] = entered(v) if mode == 'USER_ENTERED' else v
        return n
    def props(s, tb, i): return dict(sheetId=tb.gid, title=tb.title, index=i, sheetType='GRID', gridProperties=dict(dict(rowCount=tb.nr, columnCount=tb.nc), **(dict(frozenRowCount=tb.frozen) if tb.frozen else {})))
    def __call__(s, r):
        url = 'https://' + r['host'] + r['p']; body = r['body']
        if r['m'] in ('POST', 'PUT') and r['raw'] and body is None: PROBLEMS.append((r['m'], url, 'body is no JSON')); return Err(400, 'Invalid JSON payload received.').answer()
        pr = gcheck.problems(r['m'], url, body)
        if pr: PROBLEMS.append((r['m'], url, pr)); print('!! GCHECK', r['m'], url, pr, flush=True)
        try:
            if s.hook:
                x = s.hook(r)
                if x is not None: return x
            if s.slow: time.sleep(s.slow)
            with s.L: return s.do(r, body)
        except Err as e: return e.answer()
    def do(s, r, body):
        seg = urllib.parse.urlsplit(r['p']).path.split('/')[2:]; q = r['q']          # spreadsheets, id, values, range
        un = urllib.parse.unquote
        if seg[0] != 'spreadsheets' and not seg[0].startswith('spreadsheets'): raise Err(404, 'Requested entity was not found.', 'NOT_FOUND')
        if len(seg) == 1:
            p = body.get('properties') or {}; id = 'new%d' % (len(s.books) + 1); tabs = [Tab((x['properties'].get('sheetId') or i * 7), x['properties'].get('title') or 'Sheet%d' % (i + 1)) for i, x in enumerate(body.get('sheets') or [{'properties': {}}])]
            if len({t.title for t in tabs}) < len(tabs): raise Err(400, 'Invalid sheets[1]: duplicate sheet name')
            b = s.books[id] = Book(id, *tabs, title=p.get('title') or 'Untitled spreadsheet')
            return dict(spreadsheetId=id, properties=dict(title=b.title, locale=p.get('locale', 'en_US'), autoRecalc='ON_CHANGE', timeZone='Etc/GMT'), sheets=[dict(properties=s.props(t, i)) for i, t in enumerate(b.tabs)], spreadsheetUrl='https://docs.google.com/spreadsheets/d/%s/edit' % id)
        bid, _, verb = seg[1].partition(':'); b = s.books.get(bid)
        if not b: raise Err(404, 'Requested entity was not found.', 'NOT_FOUND')
        if len(seg) == 2 and not verb: return dict(sheets=[dict(properties=s.props(t, i)) for i, t in enumerate(b.tabs)], **({} if 'fields' in q else dict(spreadsheetId=bid, properties=dict(title=b.title))))
        if verb == 'batchUpdate': return dict(spreadsheetId=bid, replies=s.batch(b, body['requests']))
        if seg[2].startswith('values:'):
            if seg[2] == 'values:batchUpdate':
                todo = [(s.rng(b, d['range']), d) for d in body['data']]
                snap = [(t, dict(t.c)) for t in b.tabs]
                try: n = [s.write(*g, d['values'], body['valueInputOption'], d['range']) for g, d in todo]
                except Err:
                    for t, c in snap: t.c = c
                    raise
                return dict(spreadsheetId=bid, totalUpdatedCells=sum(n))
            if seg[2] == 'values:batchClear':
                for a in body['ranges']: s.clear(s.rng(b, a))
                return dict(spreadsheetId=bid, clearedRanges=body['ranges'])
            if seg[2] == 'values:batchGet':
                return dict(spreadsheetId=bid, valueRanges=[s.vr(b, a, q) for a in urllib.parse.parse_qs(r['qs']).get('ranges', [])])
        a = '/'.join(seg[3:]); act = None
        for x in (':append', ':clear'):
            if a.endswith(x): a, act = a[:-len(x)], x
        a = un(a); g = s.rng(b, a)
        if r['m'] == 'GET': return s.vr(b, a, q)
        if act == ':clear': s.clear(g); return dict(spreadsheetId=bid, clearedRange=a)
        if q.get('valueInputOption') not in ('RAW', 'USER_ENTERED'): raise Err(400, "'valueInputOption' is required but not specified")
        if r['m'] == 'PUT':
            if body.get('range') and body['range'] != a: raise Err(400, 'Requested writing within range [%s], but range is [%s]' % (a, body['range']))
            n = s.write(*g, body.get('values', []), q['valueInputOption'], a); return dict(spreadsheetId=bid, updatedRange=a, updatedCells=n)
        if act == ':append': return s.append(bid, g, a, body, q)
        raise Err(404, 'x')
    def clear(s, g):
        t, r0, c0, r1, c1 = g
        for k in [k for k in t.c if r0 <= k[0] < r1 and c0 <= k[1] < c1]: del t.c[k]
    def vr(s, b, a, q):
        g = s.rng(b, a); v = s.read(*g, q.get('valueRenderOption', 'FORMATTED_VALUE'), q.get('dateTimeRenderOption', 'SERIAL_NUMBER')); t, r0, c0, r1, c1 = g
        o = dict(range="%s!%s%d:%s%d" % (t.title, colname(c0), r0 + 1, colname(c1 - 1), r1), majorDimension='ROWS')
        if v: o['values'] = v
        return o
    def append(s, bid, g, a, body, q):
        """the table: the last block of touching cells in the range (documented: tables are found in the range, values go after the last row of the table, at its first column)"""
        t, r0, c0, r1, c1 = g; rows = body.get('values', []); cells = {k for k in t.c if r0 <= k[0] < r1 and c0 <= k[1] < c1}
        if cells:
            todo = set(cells); comps = []
            while todo:
                st = [todo.pop()]; comp = set(st)
                while st:
                    r, c = st.pop()
                    for d in ((r + i, c + j) for i in (-1, 0, 1) for j in (-1, 0, 1)):
                        if d in todo: todo.discard(d); comp.add(d); st.append(d)
                comps.append(comp)
            last = max(comps, key=lambda c: max(r for r, _ in c)); at = max(r for r, _ in last) + 1; col = min(c for _, c in last)
        else: at, col = r0, c0
        w = max([len(x) for x in rows] or [0])
        if q.get('insertDataOption') == 'INSERT_ROWS':
            t.c = {(r + len(rows) if r >= at else r, c): v for (r, c), v in t.c.items()}; t.nr += len(rows)
        t.nr = max(t.nr, at + len(rows)); t.nc = max(t.nc, col + w)
        s.write(t, at, col, at + len(rows), t.nc, rows, q['valueInputOption'], a)
        return dict(spreadsheetId=bid, tableRange='x', updates=dict(updatedRows=len(rows)))
    def batch(s, b, reqs):
        import copy
        keep = copy.deepcopy([(t.__dict__) for t in b.tabs]); tabs = list(b.tabs); out = []
        try:
            for i, q in enumerate(reqs):
                (k, v), = q.items(); by = {t.gid: t for t in b.tabs}; rep = {}
                if k == 'addSheet':
                    p = v.get('properties') or {}; ti = p.get('title') or next('Sheet%d' % n for n in range(1, 999) if not s.tab(b, 'Sheet%d' % n))
                    if s.tab(b, ti): raise Err(400, 'Invalid requests[%d].addSheet: A sheet with the name "%s" already exists. Please enter another name.' % (i, ti))
                    gid = p.get('sheetId') or 1000 + len(b.tabs)
                    if gid in by: raise Err(400, 'Invalid requests[%d].addSheet: Invalid value' % i)
                    t = Tab(gid, ti); b.tabs.insert(p.get('index', len(b.tabs)), t); rep = dict(addSheet=dict(properties=s.props(t, b.tabs.index(t))))
                elif k == 'deleteSheet':
                    if v['sheetId'] not in by: raise Err(400, 'Invalid requests[%d].deleteSheet: No grid with id: %s' % (i, v['sheetId']))
                    if len(b.tabs) == 1: raise Err(400, "Invalid requests[%d].deleteSheet: You can't remove all the sheets in a document." % i)
                    b.tabs.remove(by[v['sheetId']])
                elif k == 'appendDimension':
                    t = by[v['sheetId']]
                    if v['length'] < 1: raise Err(400, 'length')
                    if v['dimension'] == 'ROWS': t.nr += v['length']
                    else: t.nc += v['length']
                elif k == 'deleteDimension':
                    g = v['range']; t = by.get(g['sheetId']); a, e = g.get('startIndex', 0), g.get('endIndex')
                    R = g['dimension'] == 'ROWS'; size = t.nr if R else t.nc
                    if a >= size: raise Err(400, "Invalid requests[%d].deleteDimension: Cannot delete a %s that doesn't exist. Tried to delete %s index %d but there are only %d %ss." % (i, 'row' if R else 'column', 'row' if R else 'column', a, size, 'row' if R else 'column'))
                    e = min(e or size, size)
                    if e - a >= size - (t.frozen if R else 0): raise Err(400, 'Invalid requests[%d].deleteDimension: Sorry, it is not possible to delete all non-frozen %s.' % (i, 'rows' if R else 'columns'))
                    n = {}
                    for (r, c), x in t.c.items():
                        z = r if R else c
                        if a <= z < e: continue
                        z = z - (e - a) if z >= e else z; n[(z, c) if R else (r, z)] = x
                    t.c = n
                    if R: t.nr -= e - a
                    else: t.nc -= e - a
                else: raise Err(400, 'unknown ' + k)
                out.append(rep)
        except Exception:
            b.tabs = tabs
            for t, d in zip(tabs, keep): t.__dict__.update(d)
            raise
        return out

"""A Google that keeps mail, events and tasks and refuses what the real one refuses. from g import *; s=up()"""
import os,sys
import os
import lib; from lib import *
import ssl,gcheck,datetime as D,email,email.policy,zoneinfo,base64,atexit
IP=os.environ.get('IPX','127.0.0.95')
HOSTS='www.googleapis.com oauth2.googleapis.com accounts.google.com gmail.googleapis.com tasks.googleapis.com graph.microsoft.com login.microsoftonline.com'.split()
os.makedirs(os.environ['FC_WORK'],exist_ok=True); lib.fake_start()
BAD=[]; LOG=[]; L=threading.RLock()
class St: pass
G=St(); G.tok={}; G.ttl=3600; G.n=0; G.refresh='ok'; G.refreshes=0; G.fail=[]; G.scope=None; G.calzone='Asia/Jakarta'; G.cals={'primary':{}}; G.me='me@example.com'
G.mail={}; G.drafts={}; G.labels={}; G.sent=[]; G.tasks={}; G.hist=[]; G.checks=True
U=D.timezone.utc
def iso(t=None): return (t or D.datetime.now(U)).astimezone(U).isoformat(timespec='milliseconds').replace('+00:00','Z')
def gerr(c,reason,msg,status=None,h=None): return (c,dict(error=dict(code=c,message=msg,errors=[dict(message=msg,domain='global',reason=reason)],**({'status':status} if status else {}))),h or {})
def pt(x): return D.datetime.fromisoformat(x.replace('Z','+00:00'))
SC={}
def scopes_ok(m,url,tok):
    have=set((tok or '').split()); u=urllib.parse.urlsplit(url); bare='%s://%s%s'%(u.scheme,u.netloc,u.path)
    hits=[a[1] for a in gcheck.APIS if a[1]['httpMethod']==m and a[2].match(bare)]
    return not hits or any(not x.get('scopes') or have&set(x['scopes']) for x in hits)
def google(r):
    host,p,m,q,b=r['host'],urllib.parse.unquote(r['path']),r['m'],r['q'],r['body']
    if host in('oauth2.googleapis.com','login.microsoftonline.com'):
        f=dict(urllib.parse.parse_qsl(r['raw'].decode()))
        with L:
            G.n+=1
            if f.get('grant_type')=='refresh_token':
                G.refreshes+=1
                if G.refresh=='slow': time.sleep(.3)
                if G.refresh=='invalid_grant': return 400,dict(error='invalid_grant',error_description='Token has been expired or revoked.')
                sc=G.tok.get(f['refresh_token'])
            else: sc=G.nextscope or G.asked
            at='at%d'%G.n; G.tok[at]=(sc,time.time()+G.ttl); G.tok['rt%d'%G.n if f.get('grant_type')!='refresh_token' else f['refresh_token']]=sc
            a=dict(access_token=at,expires_in=int(G.ttl) or 1,token_type='Bearer',scope=sc)
            if f.get('grant_type')!='refresh_token': a['refresh_token']='rt%d'%G.n
            return a
    url='https://%s%s'%(host,r['p']); LOG.append((m,host+p,q,b))
    if G.checks and host!='graph.microsoft.com':
        for x in gcheck.problems(m,url,b): BAD.append((m,url[:200],x))
    for f in list(G.fail):
        if f[0] in m+' '+host+p:
            f[1]-=1
            if f[1]<=0: G.fail.remove(f)
            return f[2]
    t=G.tok.get(r['h'].get('authorization','')[7:])
    if not isinstance(t,tuple) or t[1]<time.time(): return gerr(401,'authError','Request had invalid authentication credentials. Expected OAuth 2 access token, login cookie or other valid authentication credential.','UNAUTHENTICATED')
    if p=='/oauth2/v3/userinfo':
        return dict(sub='1') if 'openid' in (t[0] or '') or 'userinfo' in (t[0] or '') else (401,dict(error='invalid_request',error_description='Invalid Credentials'))
    if host=='graph.microsoft.com': return graph(r,p,m,q,b)
    if not scopes_ok(m,url,t[0]): return gerr(403,'insufficientPermissions','Request had insufficient authentication scopes.','PERMISSION_DENIED')
    with L:
        if p.startswith('/calendar/v3/'): return cal(r,p[13:],m,q,b,url)
        if p.startswith('/gmail/v1/users/me/'): return gm(r,p[19:],m,q,b)
        if p.startswith('/tasks/v1/'): return tk(r,p[10:],m,q,b)
        if p=='/drive/v3/about': return dict(user=dict(emailAddress=G.me))
    return gerr(404,'notFound','Not Found')
def edge(e,z):
    """the moment of a start or end; raises on what Google refuses"""
    if e.get('date') and e.get('dateTime'): raise ValueError('Invalid start time.')
    if e.get('date'): return D.datetime.combine(D.date.fromisoformat(e['date']),D.time(),zoneinfo.ZoneInfo(z))
    if not e.get('dateTime'): raise ValueError('Missing end time.')
    t=pt(e['dateTime'])
    if t.tzinfo is None:
        if not e.get('timeZone'): raise ValueError('Missing time zone definition for start time.')
        t=t.replace(tzinfo=zoneinfo.ZoneInfo(e['timeZone']))
    return t
def chk(e):
    s,f=e.get('start') or {},e.get('end') or {}
    if bool(s.get('date'))!=bool(f.get('date')) : return 'The start and end must both be either date or dateTime.' if not(s.get('date') and s.get('dateTime')) else 'Invalid start time.'
    try: a,z=edge(s,G.calzone),edge(f,G.calzone)
    except Exception as x: return str(x)
    if z<a or (s.get('date') and z<=a): return 'The specified time range is empty.'
def strip(x): return {k:strip(v) for k,v in x.items() if v is not None} if isinstance(x,dict) else x
def merge(a,b):
    a=dict(a)
    for k,v in b.items():
        if v is None: a.pop(k,None)
        elif isinstance(v,dict) and isinstance(a.get(k),dict): a[k]=merge(a[k],v)
        else: a[k]=strip(v)
    return a
def show(e,tz):
    e=json.loads(json.dumps({k:v for k,v in e.items() if not k.startswith('_')})); z=zoneinfo.ZoneInfo(tz or G.calzone)
    for k in('start','end','originalStartTime'):
        if e.get(k,{}).get('dateTime'): e[k]['dateTime']=edge(e[k],G.calzone).astimezone(z).isoformat(timespec='seconds').replace('+00:00','Z')
    for k in('description','location'):
        if e.get(k)=='': e.pop(k)
    return e
def expand(e):
    """weekly/daily series only"""
    rr=[x for x in e.get('recurrence') or [] if x.startswith('RRULE')]
    if not rr: return [e]
    f=dict(x.split('=') for x in rr[0][6:].split(';')); step=D.timedelta(days=7 if f['FREQ']=='WEEKLY' else 1); a,z=edge(e['start'],G.calzone),edge(e['end'],G.calzone); out=[]; n=int(f.get('COUNT',400)); i=0
    while i<n:
        t=a+step*i
        if 'UNTIL' in f:
            u=f['UNTIL']; u=D.datetime.strptime(u,'%Y%m%dT%H%M%SZ').replace(tzinfo=U) if 'T' in u else D.datetime.strptime(u,'%Y%m%d').replace(tzinfo=a.tzinfo)
            if t>u: break
        x=dict(e,id='%s_%s'%(e['id'],t.astimezone(U).strftime('%Y%m%dT%H%M%SZ')),recurringEventId=e['id']); x.pop('recurrence')
        x['start']={'date':t.date().isoformat()} if 'date' in e['start'] else dict(dateTime=t.isoformat(),timeZone=e['start'].get('timeZone',G.calzone)); z2=z+step*i
        x['end']={'date':z2.date().isoformat()} if 'date' in e['end'] else dict(dateTime=z2.isoformat(),timeZone=e['end'].get('timeZone',G.calzone)); x['originalStartTime']=dict(x['start']); out.append(x); i+=1
    return out
def newev(c,**k):
    G.n+=1; e=dict(kind='calendar#event',id=k.pop('id',None) or 'ev%d'%G.n,status='confirmed',created=iso(),updated=iso(),eventType='default',sequence=0,reminders=dict(useDefault=True),organizer=dict(email=G.me,self=True)); e.update(k); G.cals[c][e['id']]=e; return e
def cal(r,p,m,q,b,url):
    if p=='users/me/calendarList': return dict(kind='calendar#calendarList',items=[dict(id=G.me if c=='primary' else c,summary=c,timeZone=G.calzone,accessRole='owner',**({'primary':True} if c=='primary' else {})) for c in G.cals])
    if p=='freeBusy':
        a,z=pt(b['timeMin']),pt(b['timeMax'])
        if z<=a: return gerr(400,'timeRangeEmpty','The specified time range is empty.')
        out={}
        for i in b['items']:
            c='primary' if i['id'] in('primary',G.me) else i['id']
            if c not in G.cals: out[i['id']]=dict(errors=[dict(domain='global',reason='notFound')],busy=[]); continue
            bs=[]
            for e in G.cals[c].values():
                for x in expand(e):
                    s,f=edge(x['start'],G.calzone),edge(x['end'],G.calzone)
                    if s<z and f>a and x.get('transparency')!='transparent' and x['status']!='cancelled': t=zoneinfo.ZoneInfo(b.get('timeZone','UTC')); bs.append(dict(start=max(s,a).astimezone(t).isoformat(),end=min(f,z).astimezone(t).isoformat()))
            out[i['id']]=dict(busy=sorted(bs,key=lambda x:x['start']))
        return dict(kind='calendar#freeBusy',timeMin=b['timeMin'],timeMax=b['timeMax'],calendars=out)
    x=p.split('/'); c='primary' if x[1] in('primary',G.me) else x[1]
    if c not in G.cals: return gerr(404,'notFound','Not Found')
    C=G.cals[c]
    if len(x)==2: return dict(id=G.me,summary=c,timeZone=G.calzone)
    if len(x)==3:
        if m=='POST':
            b=strip(b)
            if b.get('conferenceData') and q.get('conferenceDataVersion')!='1': b.pop('conferenceData')
            er=chk(b)
            if er: return gerr(400,'timeRangeEmpty' if 'empty' in er else 'invalid',er)
            for a in b.get('attendees',[]):
                if '@' not in a.get('email',''): return gerr(400,'invalid','Invalid attendee email.')
                a['responseStatus']='needsAction'
            if b.get('id') in C: return gerr(409,'duplicate','The requested identifier already exists.')
            if b.get('recurrence') and 'dateTime' in b['start'] and not b['start'].get('timeZone'): return gerr(400,'required','Missing time zone definition for start time.')
            rm=(b.get('reminders') or {})
            if rm.get('useDefault') and rm.get('overrides'): return gerr(400,'cannotUseDefaultRemindersAndSpecifyOverride','Cannot specify both default reminders and overrides at the same time.')
            return show(newev(c,**b),None)
        tz=q.get('timeZone'); ev=[]
        for e in C.values():
            if e['status']=='cancelled' and q.get('showDeleted')!='true' and not q.get('updatedMin'): continue
            ev+=expand(e) if q.get('singleEvents')=='true' else [e]
        if q.get('orderBy')=='startTime' and q.get('singleEvents')!='true': return gerr(400,'badRequest','The requested ordering is not available for the particular query.')
        if q.get('timeMin'): a=pt(q['timeMin']); ev=[e for e in ev if e.get('recurrence') or edge(e['end'],G.calzone)>a]
        if q.get('timeMax'): z=pt(q['timeMax']); ev=[e for e in ev if edge(e['start'],G.calzone)<z]
        if q.get('timeMin') and q.get('timeMax') and z<=a: return gerr(400,'timeRangeEmpty','The specified time range is empty.')
        if q.get('updatedMin'): a=pt(q['updatedMin']); ev=[e for e in ev if pt(e['updated'])>=a]
        if q.get('q'): ev=[e for e in ev if all(w.lower() in json.dumps([e.get(k) for k in('summary','description','location','attendees')],ensure_ascii=False).lower() for w in q['q'].split())]
        if q.get('orderBy')=='startTime': ev.sort(key=lambda e:edge(e['start'],G.calzone))
        if q.get('orderBy')=='updated': ev.sort(key=lambda e:e['updated'])
        a=int(q.get('pageToken',0)); n=min(int(q.get('maxResults',250)),2500); o=dict(kind='calendar#events',summary=c,timeZone=tz or G.calzone,items=[show(e,tz) for e in ev[a:a+n]])
        if a+n<len(ev): o['nextPageToken']=str(a+n)
        return o
    e=C.get(x[3]); inst=None
    if not e and '_' in x[3]:
        M=C.get(x[3].split('_')[0]); inst=next((i for i in expand(M) if i['id']==x[3]),None) if M else None; e=inst
    if not e: return gerr(404,'notFound','Not Found')
    if m=='GET': return show(e,q.get('timeZone'))
    if m=='DELETE':
        if e['status']=='cancelled': return gerr(410,'deleted','Resource has been deleted')
        e=dict(e,status='cancelled',updated=iso()); C[e['id']]=e; return 204,b'',{}
    if m=='PATCH':
        n=merge(e,b); er=chk(n)
        if er: return gerr(400,'timeRangeEmpty' if 'empty' in er else 'invalid',er)
        n['updated']=iso(); C[e['id']]=n; return show(n,None)
def b64(x): return base64.urlsafe_b64encode(x).decode()
def part(M,pid,mid):
    o=dict(partId=pid,mimeType=M.get_content_type(),filename=M.get_filename() or '',headers=[dict(name=k,value=str(v)) for k,v in M.items()],body=dict(size=0))
    if M.is_multipart(): o['parts']=[part(y,('%s.%d'%(pid,i)).lstrip('.'),mid) for i,y in enumerate(M.iter_parts())]; return o
    d=M.get_payload(decode=True) or b''; o['body']=dict(size=len(d))
    if M.get_filename(): a='att%d'%len(G.atts); G.atts[a]=d; o['body']['attachmentId']=a
    elif d: o['body']['data']=b64(d)
    return o
G.atts={}
def addmail(raw,labels,thread=None,when=None):
    M=email.message_from_bytes(raw,policy=email.policy.default); G.n+=1; i='m%d'%G.n
    G.mail[i]=dict(id=i,threadId=thread or 't%d'%G.n,labelIds=list(labels),snippet='snip',historyId=str(1000+G.n),internalDate=str(int((when or time.time())*1000)),sizeEstimate=len(raw),payload=part(M,'',i),_raw=raw,_m=M)
    G.hist.append((1000+G.n,i)); return G.mail[i]
def pub(m,fmt='full',hd=None):
    o={k:v for k,v in m.items() if k[0]!='_'}
    if not o['labelIds']: o.pop('labelIds')
    if fmt=='minimal': o.pop('payload')
    if fmt=='metadata': o['payload']=dict(mimeType=o['payload']['mimeType'],headers=[h for h in o['payload']['headers'] if not hd or h['name'].lower() in hd])
    return o
def find(q,incl):
    out=[]
    for m in reversed(list(G.mail.values())):
        if not incl and set(m['labelIds'])&{'SPAM','TRASH'}: continue
        ok_=True
        for w in re.findall(r'-?\w+:"[^"]*"|\S+',(q.get('q') or '').replace('(',' ').replace(')',' ')):
            k,_,v=w.partition(':'); v=v.strip('"'); t=int(m['internalDate'])/1000; hs=json.dumps(m['payload']['headers']).lower()
            if k=='after': ok_&=t>=int(v)
            elif k=='before': ok_&=t<int(v)
            elif k=='from': ok_&=v.lower() in str(m['_m']['from']).lower()
            elif k=='is': ok_&=('UNREAD' in m['labelIds'])==(v=='unread')
            elif k=='subject': ok_&=v.lower() in str(m['_m']['subject']).lower()
            elif k=='label': ok_&=any(G.labels.get(l,{}).get('name','').replace(' ','-').lower()==v.lower() for l in m['labelIds'])
            elif k=='in': ok_&=v.upper() in m['labelIds']
            elif k: ok_&=w.lower() in hs
        if ok_: out.append(m)
    return out
def page(key,xs,q,d=100):
    a=int(q.get('pageToken',0)); n=min(int(q.get('maxResults',d)),500); o=dict(resultSizeEstimate=len(xs))
    if xs[a:a+n]: o[key]=xs[a:a+n]
    if a+n<len(xs): o['nextPageToken']=str(a+n)
    return o
LB=['INBOX','SPAM','TRASH','UNREAD','STARRED','IMPORTANT','SENT','DRAFT']
def post(b,label):
    raw=base64.urlsafe_b64decode(b['raw']+'==='); M=email.message_from_bytes(raw,policy=email.policy.default)
    if label=='SENT' and not (M['to'] or M['cc'] or M['bcc']): return gerr(400,'invalidArgument','Recipient address required','INVALID_ARGUMENT')
    for h in('to','cc','bcc'):
        if M[h] is not None and (not M[h].addresses or any('@' not in a.addr_spec for a in M[h].addresses)): return gerr(400,'invalidArgument','Invalid %s header'%h.title(),'INVALID_ARGUMENT')
    if b.get('threadId') and not any(m['threadId']==b['threadId'] for m in G.mail.values()): return gerr(404,'notFound','Requested entity was not found.','NOT_FOUND')
    if 'from' not in M: raw=b'From: %s\r\n'%G.me.encode()+raw
    return addmail(raw,[label],b.get('threadId'))
def gm(r,p,m,q,b):
    x=p.split('/'); qs=urllib.parse.parse_qs(r['qs']); incl=q.get('includeSpamTrash')=='true'
    nf=gerr(404,'notFound','Requested entity was not found.','NOT_FOUND')
    if p=='profile': return dict(emailAddress=G.me,messagesTotal=len(G.mail),historyId=str(max([h for h,_ in G.hist] or [1000])))
    if p=='history': h=[dict(id=str(h),messagesAdded=[dict(message=dict(id=i,threadId=G.mail[i]['threadId'],labelIds=G.mail[i]['labelIds']))]) for h,i in G.hist if h>int(q['startHistoryId'])]; o=dict(historyId=str(max([h for h,_ in G.hist] or [1000]))); o.update(dict(history=h) if h else {}); return o
    if p=='messages': w=set(qs.get('labelIds',[])); return page('messages',[dict(id=y['id'],threadId=y['threadId']) for y in find(q,incl or 'SPAM' in w or 'TRASH' in w) if w<=set(y['labelIds'])],q)
    if p=='messages/send': o=post(b,'SENT'); return o if isinstance(o,tuple) else (G.sent.append(o),dict(id=o['id'],threadId=o['threadId'],labelIds=['SENT']))[1]
    if x[0]=='messages':
        y=G.mail.get(x[1])
        if not y: return nf
        if len(x)==2: return pub(y,q.get('format','full'),[h.lower() for h in qs.get('metadataHeaders',[])]) if m=='GET' else (G.mail.pop(x[1]),(204,b'',{}))[1]
        if x[2]=='attachments': return dict(size=len(G.atts[x[3]]),data=b64(G.atts[x[3]]))
        if x[2]=='modify': return mod([y],b) or dict(id=y['id'],threadId=y['threadId'],labelIds=y['labelIds'])
    if p=='threads':
        w=set(qs.get('labelIds',[])); seen=[]; [seen.append(y['threadId']) for y in find(q,incl) if w<=set(y['labelIds']) and y['threadId'] not in seen]; return page('threads',[dict(id=t,snippet='s',historyId='1') for t in seen],q)
    if x[0]=='threads':
        y=[z for z in G.mail.values() if z['threadId']==x[1]]
        if not y: return nf
        if len(x)==2 and m=='GET': return dict(id=x[1],historyId='1',messages=[pub(z,q.get('format','full'),[h.lower() for h in qs.get('metadataHeaders',[])]) for z in y])
        if len(x)==2: [G.mail.pop(z['id']) for z in y]; return 204,b'',{}
        if x[2]=='modify': return mod(y,b) or dict(id=x[1],messages=[dict(id=z['id'],threadId=x[1],labelIds=z['labelIds']) for z in y])
        for z in y: z['labelIds']=[l for l in z['labelIds'] if l!='TRASH']+(['TRASH'] if x[2]=='trash' else [])
        return dict(id=x[1],messages=[dict(id=z['id'],threadId=x[1],labelIds=z['labelIds']) for z in y])
    if p=='drafts':
        if m=='POST':
            o=post(b['message'],'DRAFT')
            if isinstance(o,tuple): return o
            d='r%d'%G.n; G.drafts[d]=o; return dict(id=d,message=dict(id=o['id'],threadId=o['threadId'],labelIds=['DRAFT']))
        return page('drafts',[dict(id=d,message=dict(id=o['id'],threadId=o['threadId'])) for d,o in G.drafts.items()],q)
    if x[0]=='drafts':
        if x[1] not in G.drafts: return nf
        if m=='DELETE': G.drafts.pop(x[1]); return 204,b'',{}
        return dict(id=x[1],message=pub(G.drafts[x[1]]))
    if p=='labels':
        if m=='POST':
            if any(l['name'].lower()==b['name'].lower() for l in G.labels.values()): return gerr(409,'aborted','Label name exists or conflicts','ABORTED')
            G.n+=1; i='Label_%d'%G.n; G.labels[i]=dict(id=i,**b); return dict(G.labels[i])
        return dict(labels=[dict(id=l,name=l,type='system') for l in LB]+[dict(v,type='user') for v in G.labels.values()])
    if x[0]=='labels':
        if x[1] not in G.labels: return nf
        if m=='DELETE': G.labels.pop(x[1]); return 204,b'',{}
        return dict(G.labels[x[1]],type='user',messagesTotal=0)
    return nf
def mod(ys,b):
    for l in (b.get('addLabelIds') or [])+(b.get('removeLabelIds') or []):
        if l not in LB and l not in G.labels: return gerr(400,'invalidArgument','Invalid label: '+l,'INVALID_ARGUMENT')
    for y in ys: y['labelIds']=[l for l in y['labelIds'] if l not in (b.get('removeLabelIds') or [])]+[l for l in (b.get('addLabelIds') or []) if l not in y['labelIds']]
def tk(r,p,m,q,b):
    if p=='users/@me/lists': return dict(kind='tasks#taskLists',items=[dict(id='L1',title='My Tasks')])
    x=p.split('/'); T=G.tasks; nf=gerr(404,'notFound','Task not found.')
    if x[1] not in('L1','@default'): return nf
    def norm(t):
        if t.get('due'): t['due']=pt(t['due']).astimezone(U).strftime('%Y-%m-%dT00:00:00.000Z')
        if t.get('status')=='completed': t.setdefault('completed',iso())
        else: t.pop('completed',None)
        t['updated']=iso(); return t
    if len(x)==3 and m=='POST': G.n+=1; i='k%d'%G.n; T[i]=norm(dict(dict(status='needsAction'),**b,id=i,**({'parent':q['parent']} if q.get('parent') else {}))); return T[i]
    if len(x)==3:
        ts=list(T.values())
        if q.get('showCompleted')=='false': ts=[t for t in ts if t['status']!='completed']
        for k,f,o in(('dueMin','due',1),('dueMax','due',-1)):
            if q.get(k): ts=[t for t in ts if t.get(f) and (pt(t[f])>=pt(q[k]) if o>0 else pt(t[f])<pt(q[k]))]
        a=int(q.get('pageToken',0)); n=min(int(q.get('maxResults',20)),100); o=dict(kind='tasks#tasks'); 
        if ts[a:a+n]: o['items']=ts[a:a+n]
        if a+n<len(ts): o['nextPageToken']=str(a+n)
        return o
    t=T.get(x[3])
    if not t: return nf
    if len(x)==5: return t
    if m=='GET': return t
    if m=='DELETE': T.pop(x[3]); return 204,b'',{}
    T[x[3]]=norm(merge(t,b)); return T[x[3]]
def graph(r,p,m,q,b): return G.graph(r,p,m,q,b)
G.graph=lambda *a:(404,dict(error=dict(code='x',message='none')))
G.asked=None; G.nextscope=None
def up(**kw):
    v=HS((IP,443),H); d=os.environ['FC_WORK']+'/world'; os.makedirs(d,exist_ok=True); open(d+'/hosts','w').write('127.0.0.1 localhost\n'+''.join('%s %s\n'%(IP,h) for h in HOSTS))
    subprocess.run(['openssl','req','-x509','-newkey','rsa:2048','-nodes','-days','30','-subj','/CN=x','-addext','subjectAltName='+','.join('DNS:'+h for h in HOSTS),'-keyout',d+'/k.pem','-out',d+'/c.pem'],check=True,capture_output=True)
    v.routes,v.lock=lib.FAKE.routes,threading.Lock(); c=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain(d+'/c.pem',d+'/k.pem'); v.socket=c.wrap_socket(v.socket,server_side=True); threading.Thread(target=v.serve_forever,daemon=True).start()
    for h in HOSTS: Fake(google,host=h)
    import shutil; shutil.rmtree(os.environ['FC_WORK']+'/srv-world',ignore_errors=True)
    s=Server('world',env=dict(dict(SSL_CERT_FILE=d+'/c.pem',TZ='UTC'),**kw),wrap=['unshare','-m','bash','-c','mount --bind "$0" /etc/hosts && exec "$1"',d+'/hosts']); atexit.register(s.stop); return s
def con(s,typ,**f):
    c=s.cred(typ,**dict(dict(clientId='cid',clientSecret='sec'),**f)); c1,j,h=s.req('POST','/api/v1/credentials/%s/oauth/start'%c,{},h=dict(origin=s.b)); ok(c1<300,c1,j)
    a=dict(urllib.parse.parse_qsl(urllib.parse.urlparse(j['authorizeUrl']).query)); G.asked=a.get('scope'); s.req('GET',a['redirect_uri']+'?'+urllib.parse.urlencode(dict(code='c',state=a['state'],scope=a.get('scope',''))),h={'cookie':h['set-cookie'].split(';')[0]},auth=False); return c
def mime(sub='Hi',fr='Budi Ä <budi@x.id>',to='me@example.com',text='héllo',html=None,mid='<a1@x.id>',cc=None,files=(),**h):
    M=email.message.EmailMessage(); M['From']=fr; M['To']=to; M['Subject']=sub; M['Message-ID']=mid
    if cc: M['Cc']=cc
    for k,v in h.items(): M[k.replace('_','-')]=v
    M.set_content(text)
    if html: M.add_alternative(html,subtype='html')
    for n,d in files: M.add_attachment(d,maintype='application',subtype='octet-stream',filename=n)
    return bytes(M)
class T_:
    def __init__(s,srv): s.s=srv; s.c={}
    def flow(s,*a,**k):
        try: return s.s.flow(*a,**k)
        except Bad as e: return 'REFUSED '+str(e)[-400:]
    def cr(s,t):
        if t not in s.c: s.c[t]=con(s.s,t)
        return {t:s.c[t]}
    def cal(s,pre=None,tz='Asia/Jakarta',settings=None,**p):
        n=len(LOG); e=s.flow((pre or [])+[N('x','googleCalendar',creds=s.cr('googleCalendarOAuth2Api'),settings=settings,**dict(dict(calendar=loc('primary')),**p))],tz=tz); return R(e,LOG[n:])
    def gm(s,pre=None,tz='Asia/Jakarta',settings=None,**p):
        n=len(LOG); e=s.flow((pre or [])+[N('x','gmail',creds=s.cr('gmailOAuth2'),settings=settings,**p)],tz=tz); return R(e,LOG[n:])
    def tk(s,pre=None,tz='Asia/Jakarta',**p):
        n=len(LOG); e=s.flow((pre or [])+[N('x','googleTasks',creds=s.cr('googleTasksOAuth2Api'),**dict(dict(task='@default'),**p))],tz=tz); return R(e,LOG[n:])
class R:
    def __init__(s,e,log):
        if isinstance(e,str): s.e,s.log,s.st,s.j,s.err=None,log,'refused',None,e; return
        s.e,s.log=e,log; s.st=e['status']; s.j=J(e,'x') if e['status']=='succeeded' else None; s.err=errs(e) if e['status']!='succeeded' else None
    def __repr__(s): return short(s.j if s.st=='succeeded' else dict(FAILED=s.err),1500)
def P(n,r,w=700): print('##',n,'\n  ',short(r.j if r.st=='succeeded' else dict(FAILED=r.err),w),*['\n   > '+short('%s %s %s %s'%(m,u.split('.com')[1][-70:],q or '',json.dumps(b,ensure_ascii=False) if b is not None else ''),w) for m,u,q,b in r.log if 'fields' not in q])
def done():
    print('BAD',len(BAD)); [print('  ',b) for b in sorted(set(BAD))[:40]]

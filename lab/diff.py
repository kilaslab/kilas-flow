import json,sys,collections
o=json.load(open(sys.argv[1]));n=json.load(open(sys.argv[2]))
print('templates',len(o),'ready old',sum(x['ready'] for x in o.values()),'ready new',sum(x['ready'] for x in n.values()),'clean old',sum(x['clean'] for x in o.values()),'clean new',sum(x['clean'] for x in n.values()))
def norm(v):
    if isinstance(v,dict): return {k:norm(x) for k,x in v.items() if x not in (None,'',[],{})}
    if isinstance(v,list): return [norm(x) for x in v]
    return v
def paths(a,b,p=''):
    if isinstance(a,dict) and isinstance(b,dict):
        for k in sorted(set(a)|set(b)):
            if a.get(k)!=b.get(k): yield from paths(a.get(k),b.get(k),p+'.'+k)
    else: yield p[1:]
lost=0;kinds=collections.Counter();turned=collections.Counter()
for t in sorted(o,key=int):
    a,b=o[t],n.get(t,{})
    d=set()
    for name,x in (a.get('nodes') or {}).items():
        y=(b.get('nodes') or {}).get(name)
        if y and norm(x['p'])!=norm(y['p']): 
            for p in paths(norm(x['p']),norm(y['p'])): d.add((x['type'],p.split('.')[0]))
    new=[i for i in b.get('issues',[]) if i not in a.get('issues',[])]
    blk={(i[2] or '',i[3] or '') for i in new if i[0]=='blocking'}
    if a['ready'] and (d or blk): lost+=1
    if d and a['ready']:
        for k in d: kinds[k]+=1
    if a['ready'] and not b.get('ready'):
        print('NOT READY ANY MORE',t,sorted(blk))
    if b.get('ready') and not a['ready']: print('NEWLY READY',t)
print('ready in the old build but imported differently or blocked now:',lost)
for k,c in kinds.most_common(60): print(c,k)
lossy=collections.Counter()
for t in n:
    for i in n[t].get('issues',[]):
        if i not in o[t].get('issues',[]): lossy[(i[0],i[2] or '',i[3] or '')]+=1
print('NEW ENTRIES'); 
for k,c in lossy.most_common(60): print(c,k)

why=collections.Counter()
for t in n:
    for r in {r.replace('cannot be evaluated here, so the node fails when it runs: ','')[:160] for r in n[t].get('reasons',[])}: why[r]+=1
print('WHY'); 
for k,c in why.most_common(120): print(c,k)

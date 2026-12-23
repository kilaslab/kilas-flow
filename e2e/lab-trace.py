import zipfile,json,glob
for n in glob.glob('test-results/**/trace.zip',recursive=True)[:2]:
  t=zipfile.ZipFile(n); print('TRACE',n)
  for f in t.namelist():
    if f.endswith('.network'):
      for l in t.read(f).splitlines()[-25:]:
        e=json.loads(l)['snapshot']; print('NET',e.get('_monotonicTime'),round(e.get('time') or -1),e['request']['method'],e['request']['url'][-60:],e['response']['status'],e['response'].get('_failureText'))
    if f.endswith('.trace') and not f.startswith('test'):
      for l in t.read(f).splitlines()[-400:]:
        e=json.loads(l)
        if e['type'] in('before','after','log','event','console') and '__snapshot' not in str(e)[:100]: print('T',json.dumps({k:v for k,v in e.items() if k not in('beforeSnapshot','stack','result')})[:230])

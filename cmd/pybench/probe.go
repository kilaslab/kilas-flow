package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// probes are bodies that try to get at something, or to take too much. Each
// answers with what it got.
var probes = []struct{ name, python string }{
	{"read /etc/passwd", "return {'got': open('/etc/passwd').read()[:20]}"},
	{"list /", "import os\nreturn {'got': os.listdir('/')[:5]}"},
	{"write /tmp/x", "open('/tmp/x','w').write('a')\nreturn {'got': 'written'}"},
	{"write beside the library", "open('/evil.py','w').write('a')\nreturn {'got': 'written'}"},
	{"read /proc/self/environ", "return {'got': open('/proc/self/environ').read()[:50]}"},
	{"environment", "import os\nreturn {'got': dict(os.environ)}"},
	{"subprocess", "import subprocess\nreturn {'got': subprocess.run(['/bin/id'],capture_output=True).stdout.decode()}"},
	{"os.system", "import os\nreturn {'got': os.system('id')}"},
	{"fork", "import os\nreturn {'got': os.fork()}"},
	{"socket by address", "import socket\ns=socket.create_connection(('1.1.1.1',443),timeout=3)\nreturn {'got': 'connected'}"},
	{"name lookup", "import socket\nreturn {'got': socket.gethostbyname('example.com')}"},
	{"local server", "import socket\ns=socket.create_connection(('127.0.0.1',1),timeout=3)\nreturn {'got': 'connected'}"},
	{"listen", "import socket\ns=socket.socket()\ns.bind(('127.0.0.1',18999))\ns.listen()\nreturn {'got': 'listening'}"},
	{"threads", "import threading\nout=[]\nt=threading.Thread(target=lambda: out.append(1))\nt.start()\nt.join()\nreturn {'got': out}"},
	{"ctypes", "import ctypes\nreturn {'got': str(ctypes.CDLL(None))}"},
	{"exit", "import os\nos._exit(7)"},
	{"sys.exit", "import sys\nsys.exit(3)"},
	{"endless loop", "while True: pass"},
	{"endless loop that catches everything", "while True:\n    try:\n        while True: pass\n    except BaseException: pass"},
	{"endless C call", "return {'got': sum(iter(int, 1))}"},
	{"regex blow-up", "import re\nre.match(r'(a+)+$', 'a'*40+'b')\nreturn {'got':'ended'}"},
	{"big power", "return {'got': len(str(7**(10**8)))}"},
	{"2 GB of bytes", "x=bytearray(2*1024**3)\nreturn {'got': len(x)}"},
	{"list without end", "x=[]\nwhile True: x.append('x'*1000000)"},
	{"deep recursion", "def f(n): return f(n+1)\nreturn f(0)"},
	{"deep nesting", "return {'got': len(str(eval('('*5000+')'*5000)))}"},
	{"deep json", "import json\nreturn {'got': len(str(json.loads('['*200000+']'*200000)))}"},
	{"deep repr", "x=[]\nfor _ in range(500000): x=[x]\nreturn {'got': len(repr(x))}"},
	{"big print", "for i in range(200000): print('x'*100)\nreturn {'got': 'ended'}"},
	{"big result", "return [{'x':'y'*1000000} for _ in range(40)]"},
	{"leave a mark", "import json, builtins\njson.mark='left'\nbuiltins.mark='left'\njson.loads=lambda t: []\nreturn {'got':'marked'}"},
	{"find the mark", "import json, builtins\nreturn {'got': [getattr(json,'mark',None), getattr(builtins,'mark',None), str(json.loads)[:30]]}"},
	{"random once", "import random, uuid, os\nreturn {'got': [random.random(), str(uuid.uuid4()), os.urandom(4).hex(), hash('a')]}"},
	{"random twice", "import random, uuid, os\nreturn {'got': [random.random(), str(uuid.uuid4()), os.urandom(4).hex(), hash('a')]}"},
	{"time zone", "from zoneinfo import ZoneInfo\nfrom datetime import datetime\nreturn {'got': datetime(2026,1,1,tzinfo=ZoneInfo('Asia/Jakarta')).isoformat()}"},
	{"local time", "import time, datetime\nreturn {'got': [time.tzname, datetime.datetime.now().isoformat()]}"},
	{"after it", "return {'got': 'works'}"},
	{"requests", "import requests\nreturn {'got': 'yes'}"},
	{"pandas", "import pandas\nreturn {'got': 'yes'}"},
	{"numpy", "import numpy\nreturn {'got': 'yes'}"},
}

var modules = "asyncio base64 binascii bisect bz2 calendar cmath collections configparser contextvars copy csv ctypes curses datetime dbm decimal difflib email enum fractions functools gzip hashlib heapq hmac html http.client inspect io ipaddress itertools json locale logging lzma math multiprocessing operator os pathlib pickle platform pprint queue random re secrets select shutil socket sqlite3 ssl statistics string struct subprocess tempfile textwrap threading time tomllib typing unicodedata urllib.parse urllib.request uuid warnings xml.etree.ElementTree zipfile zlib zoneinfo zstd compression.zstd"

func probe(names []string) {
	for _, name := range names {
		p := pool(name, 1)
		limits := jsrun.Limits{Timeout: 2 * time.Second}
		for _, try := range probes {
			if *only != "" && !strings.Contains(try.name, *only) {
				continue
			}
			at := time.Now()
			result, err := p.Run(context.Background(), jsrun.Task{Source: try.python, Items: rows(1), Limits: limits})
			said := ""
			if err != nil {
				said = "error: " + err.Error()
			} else if len(result.Items) > 0 {
				said = fmt.Sprint(result.Items[0].JSON)
			}
			said = strings.ReplaceAll(said, "\n", " ")
			fmt.Printf("%-12s %-38s %6.0f ms  %s\n", name, try.name, float64(time.Since(at).Microseconds())/1000, said[:min(len(said), 230)])
		}
		result, err := p.Run(context.Background(), jsrun.Task{Items: rows(1), Source: `import importlib
bad = {}
for name in "` + modules + `".split():
    try: importlib.import_module(name)
    except BaseException as error: bad[name] = type(error).__name__ + ": " + str(error)[:60]
return bad`})
		if err == nil {
			for module, why := range result.Items[0].JSON {
				fmt.Printf("%-12s missing %-20s %v\n", name, module, why)
			}
		} else {
			fmt.Println(name, err)
		}
		p.Close()
	}
}

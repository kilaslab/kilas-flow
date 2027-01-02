package pysource

import (
	"strings"
	"testing"
)

func TestProblems(t *testing.T) {
	for _, test := range []struct{ name, source, want string }{
		{"nothing wrong", "import json, re\nfrom datetime import (\n  date,\n  time as t,\n)\nreturn _items", ""},
		{"packages", "import pandas as pd, json, numpy.linalg\nfrom bs4 import BeautifulSoup", "imports pandas@1 imports numpy@1 imports bs4@2"},
		{"a module left out", "x = 1\nimport zlib; import ssl", "imports zlib, a part of Python that is left out here@2 imports ssl, a part of Python that is left out here@2"},
		{"over a continued line", "import json, \\\n  requests", "imports requests@1"},
		{"an answer to it is there", "try:\n  import orjson as json\nexcept ImportError:\n  import json\ndef f():\n\timport pandas", ""},
		{"only text and comments", "# import pandas\nx = 'import pandas'\ny = \"\"\"\nimport pandas\n_node\n\"\"\"\nz = f'{_node}' + r'\\'\nreturn {'import': 1, 'from': '_now'}", ""},
		{"a relative import is not ours to judge", "from . import x", ""},
		{"said once", "import pandas\nimport pandas", "imports pandas@1"},
		{"n8n's older names", "n = _node['Set'].json\nreturn [{'json': {'t': _now.isoformat(), 'n': n}}]", "uses _node, n8n's older name for another node's data@1 uses _now, n8n's older name for the time@2"},
		{"the ones there are", "return [_input.all(), _json, _item, _itemIndex]", ""},
		{"a name of one's own", "_now = 1\nself._node = 2\nfor _vars in []: pass\nreturn _now", ""},
		{"never closed", "x = 'oops\nimport pandas\ny = \"\"\"", "imports pandas@2"},
		{"nothing at all", "", ""},
		{"only the start", "import", ""},
		{"other letters", "é = 1\nimport données", "imports données@2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got []string
			for _, problem := range Problems(test.source) {
				got = append(got, strings.TrimSuffix(problem.What, ", a package from outside Python's standard library")+"@"+string(rune('0'+problem.Line)))
			}
			if strings.Join(got, " ") != test.want {
				t.Errorf("Problems() = %q, want %q", strings.Join(got, " "), test.want)
			}
		})
	}
}

func FuzzProblems(f *testing.F) {
	f.Add("import a\n'''\\")
	f.Add("f'{x}' \\\r\n;(")
	f.Fuzz(func(_ *testing.T, source string) { Problems(source) })
}

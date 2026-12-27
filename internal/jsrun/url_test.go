package jsrun_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// The expected texts in this file are Node 22's, for both engines.

// evaluated runs one expression for each row and returns their values as text.
func evaluated(t *testing.T, rows []string) []string {
	t.Helper()
	source := "const attempt = (f) => { try { return String(f()) } catch (error) { return error.name + ' ' + error.code } }\nreturn [{ json: { r: [\n"
	for _, row := range rows {
		source += "attempt(() => " + row + "),\n"
	}
	var got struct{ R []string }
	encoded, _ := json.Marshal(mustRun(t, newRunner(), jsrun.Task{Source: source + "] } }]"}).Items[0].JSON)
	if err := json.Unmarshal(encoded, &got); err != nil || len(got.R) != len(rows) {
		t.Fatalf("got %s (%v)", encoded, err)
	}
	return got.R
}

func TestURLReadsAnAddressAsNodeDoes(t *testing.T) {
	const invalid = "TypeError ERR_INVALID_URL"
	cases := [][3]string{ // address, base, href
		{"https://a.test", "", "https://a.test/"},
		{" HTTPS://User:p%40w@API.Example.com:443/a/./b/../c?x=1#top\n", "", "https://User:p%40w@api.example.com/a/c?x=1#top"},
		{"http:\\\\a.test\\b", "", "http://a.test/b"},
		{"https:a.test/b", "", "https://a.test/b"},
		{"https://a.test:8443/files/a%2Fb/%7Ec/100%", "", "https://a.test:8443/files/a%2Fb/%7Ec/100%"},
		{"https://a.test//b//c/", "", "https://a.test//b//c/"},
		{"https://a.test/two words/é/(x)'y'?q=two words&n='x'#a b", "", "https://a.test/two%20words/%C3%A9/(x)'y'?q=two%20words&n=%27x%27#a%20b"},
		{"https://a.test/?", "", "https://a.test/?"},
		{"https://a.test/%2e%2E/b/%2e", "", "https://a.test/b/"},
		{"https://bücher.example/", "", "https://xn--bcher-kva.example/"},
		{"https://FAß.de./x", "", "https://xn--fa-hia.de./x"},
		{"https://ａ。test/", "", "https://a.test/"},
		{"http://0x7f.1:080/", "", "http://127.0.0.1/"},
		{"http://010.1.256/", "", "http://8.1.1.0/"},
		{"http://[2001:DB8:0:0:1:0:0:1]:80/", "", "http://[2001:db8::1:0:0:1]/"},
		{"http://[::ffff:1.2.3.4]/", "", "http://[::ffff:102:304]/"},
		{"mailto:ann@a.test?subject=two words", "", "mailto:ann@a.test?subject=two%20words"},
		{"data:text/plain,a b", "", "data:text/plain,a b"},
		{"postgres://u:p@db:5432/app?sslmode=disable", "", "postgres://u:p@db:5432/app?sslmode=disable"},
		{"file:///C|/a/../../b", "", "file:///C:/b"},
		{"users", "https://a.test/api/v1/", "https://a.test/api/v1/users"},
		{"users", "https://a.test/api/v1", "https://a.test/api/users"},
		{"./users?page=2", "https://a.test:8443/api/v1/?x=1#y", "https://a.test:8443/api/v1/users?page=2"},
		{"../c", "https://a.test/b/d/e", "https://a.test/b/c"},
		{"../../../..", "https://a.test/b/d/e", "https://a.test/"},
		{"a:b/c", "https://a.test/b/", "a:b/c"},
		{"./a:b", "https://a.test/b/", "https://a.test/b/a:b"},
		{"/c", "https://u:p@a.test/b/d", "https://u:p@a.test/c"},
		{"//b.test/c", "http://a.test/b", "http://b.test/c"},
		{"?q=1", "https://a.test/b/d?x#y", "https://a.test/b/d?q=1"},
		{"#z", "https://a.test/b/d?x#y", "https://a.test/b/d?x#z"},
		{"", "https://a.test/b/d?x#y", "https://a.test/b/d?x"},
		{"https:c", "https://a.test/b/d", "https://a.test/b/c"},
		{"#z", "mailto:a@b", "mailto:a@b#z"},
		{"https://b.test", "not a url", invalid},
		{"b", "mailto:a@b", invalid},
		{"b", "", invalid},
		{"", "", invalid},
		{"https://", "", invalid},
		{"https://a b/", "", invalid},
		{"https://a%2Fb/", "", invalid},
		{"https://a.test:65536/", "", invalid},
		{"https://a.test:x/", "", invalid},
		{"http://1.2.3.256/", "", invalid},
		{"http://[1::2::3]/", "", invalid},
		{"https://user@/", "", invalid},
	}
	rows := make([]string, len(cases))
	for index, one := range cases {
		address, _ := json.Marshal(one[0])
		rows[index] = "new URL(" + string(address) + ")"
		if one[1] != "" {
			base, _ := json.Marshal(one[1])
			rows[index] = "new URL(" + string(address) + ", " + string(base) + ")"
		}
	}
	for index, got := range evaluated(t, rows) {
		if got != cases[index][2] {
			t.Errorf("%s = %s, want %s", rows[index], got, cases[index][2])
		}
	}
}

func TestURLPartsAndTheirChanges(t *testing.T) {
	const url = "new URL('https://u:p@a.test:8443/b/c?x=1&y=2#z')"
	change := func(what string) string { return "((u) => { " + what + "; return u.href })(" + url + ")" }
	cases := [][2]string{
		{"((u) => [u.origin, u.protocol, u.username, u.password, u.host, u.hostname, u.port, u.pathname, u.search, u.hash].join(' '))(" + url + ")",
			"https://a.test:8443 https: u p a.test:8443 a.test 8443 /b/c ?x=1&y=2 #z"},
		{"new URL('mailto:a@b').origin + new URL('file:///a').origin", "nullnull"},
		{"JSON.stringify({ u: new URL('https://a.test') })", `{"u":"https://a.test/"}`},
		// What searchParams change is in every text of the address.
		{change("u.searchParams.append('phone', '+62 812&é')"), "https://u:p@a.test:8443/b/c?x=1&y=2&phone=%2B62+812%26%C3%A9#z"},
		{"((u) => { u.searchParams.set('x', 'a b'); return [String(u), u.search, u.toJSON()].join(' ') })(new URL('https://a.test/?x=1&x=2'))",
			"https://a.test/?x=a+b ?x=a+b https://a.test/?x=a+b"},
		{change("u.searchParams.delete('x'); u.searchParams.delete('y')"), "https://u:p@a.test:8443/b/c#z"},
		{change("const p = u.searchParams; u.search = '?q=3'; p.append('r', 4)"), "https://u:p@a.test:8443/b/c?q=3&r=4#z"},
		{change("const p = u.searchParams; u.href = 'http://b.test/?n=5'; p.append('m', 6); if (p !== u.searchParams) throw 1"), "http://b.test/?n=5&m=6"},
		{change("u.port = 443"), "https://u:p@a.test/b/c?x=1&y=2#z"},
		{change("u.port = 'x'; u.port = 99999"), "https://u:p@a.test:8443/b/c?x=1&y=2#z"},
		{change("u.host = 'B.test:81'"), "https://u:p@b.test:81/b/c?x=1&y=2#z"},
		{change("u.hostname = 'ü.test'; u.hostname = ''"), "https://u:p@xn--tda.test:8443/b/c?x=1&y=2#z"},
		{change("u.protocol = 'http'; u.protocol = 'mailto'"), "http://u:p@a.test:8443/b/c?x=1&y=2#z"},
		{change("u.username = 'a@b'; u.password = ''"), "https://a%40b@a.test:8443/b/c?x=1&y=2#z"},
		{change("u.pathname = 'd e/../f?g'"), "https://u:p@a.test:8443/f%3Fg?x=1&y=2#z"},
		{change("u.hash = ''; u.search = ''"), "https://u:p@a.test:8443/b/c"},
		{change("u.hash = 'n o'"), "https://u:p@a.test:8443/b/c?x=1&y=2#n%20o"},
		{change("u.href = 'x'"), "TypeError ERR_INVALID_URL"},
		{"((u) => (u.constructor === URL) + ' ' + (u instanceof URL) + ' ' + Object.keys(u).length)(new (class extends URL {})('https://a.test'))", "false true 0"},
	}
	rows := make([]string, len(cases))
	for index, one := range cases {
		rows[index] = one[0]
	}
	for index, got := range evaluated(t, rows) {
		if got != cases[index][1] {
			t.Errorf("%s = %s, want %s", rows[index], got, cases[index][1])
		}
	}
}

func TestURLSearchParamsFollowsNode(t *testing.T) {
	const params = "new URLSearchParams('b=2&a=1&b=3&a=%C3%A9+x')"
	cases := [][2]string{
		{"new URLSearchParams({ q: 'a b', phone: '+62', n: 1, z: \"~*-._!'()\" })", "q=a+b&phone=%2B62&n=1&z=%7E*-._%21%27%28%29"},
		{"new URLSearchParams([['a', '1'], new Set(['b', '2'])])", "a=1&b=2"},
		{"new URLSearchParams(new Map([['a', 1]]))", "a=1"},
		{"new URLSearchParams([['a']])", "TypeError ERR_INVALID_TUPLE"},
		{"new URLSearchParams('?a=%zz&&b&=c&d=%E9&e=1=2')", "a=%25zz&b=&=c&d=%EF%BF%BD&e=1%3D2"},
		{"new URLSearchParams().size + String(new URLSearchParams())", "0"},
		{"((p) => { const out = []; p.forEach((value, name, all) => out.push(name + ':' + value + (all === p))); return out })(" + params + ")", "b:2true,a:1true,b:3true,a:é xtrue"},
		{"((p) => { p.sort(); return p })(" + params + ")", "a=1&a=%C3%A9+x&b=2&b=3"},
		{"((p) => { p.delete('b', 2); return p.getAll('b') + p.has('a', 1) + p.has('a', 5) + p.get('a') + p.get('c') })(" + params + ")", "3truefalse1null"},
		{"((p) => { p.set('b', 9); p.set('c', 8); return p })(" + params + ")", "b=9&a=1&a=%C3%A9+x&c=8"},
		// A loop goes by position over what is there at that moment.
		{"((p) => { let n = 0; for (const [name] of p) { if (n++ < 2) p.append('new', n); p.delete(name) } return p + ' ' + n })(new URLSearchParams('a=1&b=2&c=3'))", "b=2 3"},
		{"[[..." + params + ".keys()], [..." + params + ".values()], [..." + params + ".entries()].length].join(' ')", "b,a,b,a 2,1,3,é x 4"},
		{"new URLSearchParams().append('a')", "TypeError ERR_MISSING_ARGS"},
		{"URLSearchParams.prototype.toString.call({})", "TypeError ERR_INVALID_THIS"},
	}
	rows := make([]string, len(cases))
	for index, one := range cases {
		rows[index] = one[0]
	}
	for index, got := range evaluated(t, rows) {
		if got != cases[index][1] {
			t.Errorf("%s = %s, want %s", rows[index], got, cases[index][1])
		}
	}
}

// Reading a long host is bounded, and so is what the rest of an address costs.
func TestALongAddressIsReadInOneGo(t *testing.T) {
	gojaOnly(t, "the bound on a host is url.go's")
	got := evaluated(t, []string{
		"new URL('https://' + 'ü'.repeat(1e6) + '.test/')",
		"new URL('https://a.test/' + '../a%/'.repeat(2e5)).pathname.length",
		"new URL('https://a.test/?' + 'é=1&'.repeat(1e5)).searchParams.size",
	})
	if want := "TypeError ERR_INVALID_URL|4|100000"; strings.Join(got, "|") != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

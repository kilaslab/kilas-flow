package goja

import "testing"

func TestAMarkStaysWithItsObject(t *testing.T) {
	r := New()
	value, err := r.RunString(`var rows = JSON.parse('[{"json":{"a":1}},{"json":{"a":2}},{"json":{"a":3}}]'); rows`)
	if err != nil {
		t.Fatal(err)
	}
	if !MarkElements(value, "json") {
		t.Fatal("not marked")
	}
	for _, step := range []struct {
		code string
		want int
	}{
		{`rows.reverse(); rows[0]`, 2},
		{`rows[0].json`, 2},
		{`rows[2].json.b = 5; Object.freeze(rows[2].json)`, 0},
		{`for (let i = 0; i < 20; i++) rows[1]['k' + i] = i; rows[1]`, 1},
		{`({ ...rows[0] })`, -1},
		{`Object.assign({}, rows[0].json)`, -1},
		{`structured = JSON.parse(JSON.stringify(rows))[0]`, -1},
		{`new Proxy(rows[0], {})`, -1},
		{`rows`, -1},
		{`7`, -1},
	} {
		value, err := r.RunString(step.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := Marked(value); got != step.want {
			t.Errorf("%s: %d, want %d", step.code, got, step.want)
		}
	}
	for _, code := range []string{`[1]`, `[{}]`, `[{ json: 1 }]`, `[{ json: [] }]`, `[new Proxy({ json: {} }, {})]`, `[, { json: {} }]`, `({})`, `'x'`} {
		value, err := r.RunString(code)
		if err != nil {
			t.Fatal(err)
		}
		if MarkElements(value, "json") {
			t.Errorf("%s is marked", code)
		}
	}
	twice, _ := r.RunString(`var one = { json: {} }; [{ json: {} }, one, one]`)
	if one := r.Get("one"); !MarkElements(twice, "json") || Marked(one) != 1 {
		t.Errorf("an object that is there twice has mark %d, want its first place", Marked(one))
	}
}

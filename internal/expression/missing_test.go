package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// What a value is made of: of data that is there, of data that is not, of both, or only of
// what the expression says itself.
func TestWhatAValueIsMadeOfIsKnown(t *testing.T) {
	t.Parallel()
	const own, there, missing, both = "its own", "there", "missing", "both"
	fields := map[string]any{
		"region": "eu", "none": nil, "blank": " ", "empty": "", "list": []any{}, "tags": []any{"a"}, "count": 0.0, "no": false, "plan": nil,
		"gap": []any{"a", nil}, "map": map[string]any{"a": nil, "b": "x"}, "rows": []any{map[string]any{"id": "1", "note": nil}, map[string]any{"id": "2"}},
	}
	for _, table := range []struct {
		what  string
		cases map[string]string
	}{
		{"a value in a text", map[string]string{
			"docs-{{ $json.region }}":                                 there,
			"docs-{{ $json.count }}":                                  there,
			"docs-{{ $json.no }}":                                     there,
			"{{ 'docs-' + $json.region + ' ' + $json.count }}":        there,
			"{{ 'docs-' + $json.no }}":                                there,
			"{{ 'docs-' + $json.region.replace('e', '') }}":           there,
			"{{ 'wa-' + $itemIndex }}":                                there,
			"docs-{{ $json.region }}-{{ $json.tenant }}":              both,
			"docs-{{ $json.none }}":                                   missing,
			"docs-{{ $json.blank }}":                                  missing,
			"{{ 'docs-' + $json.tenant }}":                            missing,
			"{{ $json.tenant + '-docs' }}":                            missing,
			"{{ 'docs-' + $json.region + '-' + $json.blank.trim() }}": both,
			"{{ 'docs-' + $json.region + $json.list.join('') }}":      both,
			"{{ 'docs-' + $json.region.replace('eu', '') }}":          missing,
			"{{ `docs-${$json.tenant}` }}":                            missing,
			"{{ `docs-${$json.tenant * 2}` }}":                        missing,
			"{{ 'docs-' + $json.gap.join('-') }}":                     both,
			"{{ 'docs-' + $json.gap }}":                               both,
			"{{ `docs-${[$json.tenant]}` }}":                          missing,
			"{{ 'docs-' + [].join('') + ({}).a }}":                    missing,
			"{{ 'docs-' + ($json.region ? null : 'x') }}":             missing,
			"wa-{{ 'all' }}":                                          own,
			"{{ 'wa-' + 1 * 2 }}":                                     own,
			"{{ 'wa-' + $now.toFormat('yyyy') }}":                     own,
		}},
		{"a text that a function makes", map[string]string{
			"{{ 'docs-'.concat($json.tenant) }}":                                     missing,
			"{{ ['docs', $json.tenant].join('-') }}":                                 missing,
			"{{ ['docs', $json.tenant].concat(['x']).join('-') }}":                   missing,
			"{{ ['docs', $json.region, $json.lang].join('-') }}":                     both,
			"{{ 'docs-X'.replace('X', $json.tenant) }}":                              missing,
			"{{ 'docs-X'.replace(/X/, $json.tenant) }}":                              missing,
			"{{ 'docs-X'.replace('X', () => $json.tenant) }}":                        missing,
			"{{ 'docs-X'.replace(/X/, () => $json.tenant) }}":                        missing,
			"{{ 'docs-X'.replace(/X/, () => $json.region) }}":                        there,
			"{{ encodeURIComponent($json.tenant) }}":                                 missing,
			"docs-{{ String($json.tenant) }}":                                        missing,
			"{{ 'docs-' + Number($json.plan) }}":                                     missing,
			"{{ 'docs-' + ('x' + $json.tenant).hash() }}":                            missing,
			"{{ ('wa-' + $json.phone).toLowerCase() }}":                              missing,
			"{{ `wa-${$json.phone}`.trim() }}":                                       missing,
			"{{ 'wa-' + $json.phone + '-' + 1 * 2 }}":                                missing,
			"{{ 'wa-' + $json.phone + '-' + ($json.vip === true) }}":                 missing,
			"{{ [$json.phone].map(phone => 'wa-' + phone)[0] }}":                     missing,
			"{{ [$json.phone].map(String).join() }}":                                 missing,
			"{{ [$json.phone, $json.mobile].map(p => `${p}`).join('-') }}":           missing,
			"{{ [$json.region, $json.phone].map(p => `${p}`).join('-') }}":           both,
			"{{ ['wa', $json.phone].reduce((text, part) => text + part) }}":          missing,
			"{{ (() => { const p = $json.phone; return 'wa-' + p })() }}":            missing,
			"{{ 'wa-' + (() => { if ($json.region) { return $json.phone } })() }}":   missing,
			"{{ (({ region: [first] }) => 'wa-' + first)($json) }}":                  there,
			"{{ (({ phone }) => 'wa-' + phone)($json) }}":                            missing,
			"{{ (() => { const { phone } = $json; return `wa-${phone}` })() }}":      missing,
			"{{ (() => { const wa = p => 'wa-' + p; return wa($json.phone) })() }}":  missing,
			"{{ (() => { const wa = p => 'wa-' + p; return wa($json.region) })() }}": there,
			"{{ $json.rows.map(row => 'n-' + row.note).join() }}":                    missing,
			"{{ $json.rows.map(row => row.id).join() }}":                             there,
			"{{ 'docs-' + $jmespath($json, 'region') }}":                             there,
			"{{ 'docs-' + $jmespath($json, 'tenant') }}":                             missing,
		}},
		{"what to use instead", map[string]string{
			"docs-{{ $json.region }}{{ $json.lang || '' }}":                                           there,
			"docs-{{ $json.region }}{{ $json.lang ?? '' }}":                                           there,
			"docs-{{ $json.region }}{{ ($json.lang || '').toLowerCase() }}":                           there,
			"docs-{{ $json.region }}{{ $if($json.lang, '-' + $json.lang, '') }}":                      there,
			"docs-{{ $json.region }}{{ $ifEmpty($json.lang, '') }}":                                   there,
			"docs-{{ $ifEmpty($json.region, 'none') }}":                                               there,
			"{{ 'docs-' + $json.region + ($json.lang || '') }}":                                       there,
			"{{ 'docs-' + $json.region + ($json.lang ? '-' + $json.lang : '') }}":                     there,
			"{{ 'docs-' + $json.region + ($json.lang && '-' + $json.lang || '') }}":                   there,
			"{{ 'docs-' + $json.region + ($json.lang && '-' + $json.lang) }}":                         both,
			"{{ (() => { const lang = $json.lang || ''; return 'docs-' + $json.region + lang })() }}": there,
			"{{ (lang => 'docs-' + (lang || 'en'))($json.lang) }}":                                    own,
			"{{ 'docs-' + ($json.tenant || 'none') }}":                                                own,
			"{{ `docs-${$json.tenant ?? 'none'}` }}":                                                  own,
			"{{ 'docs-' + ($json.tenant ?? null) }}":                                                  missing,
			"docs{{ $json.draft ? '-draft' : '' }}":                                                   own,
			"docs-{{ parseInt($json.version) || 1 }}":                                                 own,
			"docs-{{ $json.list[$json.at] || 'none' }}":                                               own,
			"{{ 'A2:B' + ($json.last || '') }}":                                                       own,
			"{{ $json.phone || $json.mobile || $json.region }}":                                       there,
			"wa-{{ $json.phone || $json.mobile }}":                                                    missing,
			"{{ $json.phone ? 'wa-' + $json.phone : 'wa-' + $json.mobile }}":                          missing,
			"{{ $json.region + ':' + $json.thread }}":                                                 both,
			"{{ ['docs', $json.region, $json.lang].filter(Boolean).join('-') }}":                      there,
			"{{ ['docs', $json.region, $json.lang].filter(part => part).join('-') }}":                 there,
			"{{ [$json.lang, $json.region].find(Boolean) }}":                                          there,
			"{{ [$json.lang, 'docs'].filter(Boolean)[0] }}":                                           own,
			"{{ 'docs-' + $json.region + $json.tags.map(x => x === 'b' ? '-b' : '').join('') }}":      there,
		}},
		{"a value that only decides", map[string]string{
			"{{ String($json.plan) === 'pro' ? 'docs-pro' : 'docs-free' }}":        own,
			"{{ `${$json.plan}` === 'pro' ? 'docs-pro' : 'docs-free' }}":           own,
			"{{ ($json.plan + '').startsWith('pro') ? 'docs-pro' : 'docs-free' }}": own,
			"{{ ($json.plan + '').includes('pro') ? 'docs-pro' : 'docs-free' }}":   own,
			"{{ ($json.plan + '').length > 9 ? 'docs-pro' : 'docs-free' }}":        own,
			"{{ $if(String($json.plan) === 'pro', 'docs-pro', 'docs-free') }}":     own,
			"{{ !$json.plan && 'docs-free' }}":                                     own,
			"{{ typeof $json.plan === 'string' ? 'docs-pro' : 'docs-free' }}":      own,
			"{{ /pro/.test($json.plan + '') ? 'docs-pro' : 'docs-free' }}":         own,
			"{{ { eu: 'docs-eu' }[$json.region] }}":                                own,
			"{{ { eu: 'docs-eu' }[$json.tenant] || 'docs' }}":                      own,
			"docs-{{ { eu: 'a' }[$json.tenant] }}":                                 missing,
			"{{ $json.rows.find(row => row.id === '2' && !row.note).id }}":         there,
			"{{ String($json.plan) === 'pro' ? 'docs-pro' : 'docs-' + $json.x }}":  missing,
		}},
		{"an object", map[string]string{
			"{{ { customer: $json.tenant } }}":                                                               missing,
			"{{ { a: 1, b: [{ customer: $json.tenant }] } }}":                                                missing,
			"{{ { region: $json.region, customer: $json.none } }}":                                           both,
			"{{ { region: $json.region, customer: $json.blank } }}":                                          both,
			"{{ { region: $json.region, customer: 'c-' + $json.tenant } }}":                                  both,
			"{{ { region: $json.region, customer: $json.tenant || null } }}":                                 both,
			"{{ { region: $json.region, nested: $json.map } }}":                                              both,
			"{{ { region: $json.region, ...$json.extra } }}":                                                 both,
			"{{ { [$json.tenant]: 1 } }}":                                                                    missing,
			"{{ $json.map }}":                                                                                both,
			"{{ JSON.stringify({ a: 1, customer: $json.tenant }) }}":                                         missing,
			"{{ ({ a: 1, customer: $json.tenant }).toJsonString() }}":                                        missing,
			"{{ { region: $json.region, deletedAt: null } }}":                                                there,
			"{{ JSON.stringify({ region: $json.region, deletedAt: null }) }}":                                there,
			"{{ { region: $json.region, tags: $json.list } }}":                                               there,
			"{{ { region: $json.region, active: $json.no, n: $json.count } }}":                               there,
			"{{ { region: $json.region, ...($json.tenant && { a: 1 }) } }}":                                  there,
			"{{ { region: $json.region, ...($json.lang ? { lang: $json.lang } : {}) } }}":                    there,
			"{{ { region: $json.region, ...($json.extra || {}) } }}":                                         there,
			"{{ ({ ...$json, a: 1 }).region }}":                                                              there,
			"{{ $json.lang ? { lang: $json.lang } : {} }}":                                                   own,
			"{{ Object.fromEntries(Object.entries({ a: $json.a }).filter(([, v]) => v)) }}":                  own,
			"{{ Object.fromEntries(Object.entries({ a: $json.region, b: $json.b }).filter(([, v]) => v)) }}": there,
			"{{ Object.entries({ a: $json.a }).map(([k, v]) => k + '=' + v).join('&') }}":                    missing,
		}},
	} {
		for template, want := range table.cases {
			ctx := expression.Context{JSON: fields}
			if _, err := expression.Evaluate(template, ctx); err != nil {
				t.Errorf("%s: %s: %v", table.what, template, err)
				continue
			}
			var isThere, isMissing bool
			for _, origin := range expression.Origins(template, ctx) {
				isThere, isMissing = isThere || origin.Present, isMissing || origin.Missing
			}
			got := own
			switch {
			case isThere && isMissing:
				got = both
			case isThere:
				got = there
			case isMissing:
				got = missing
			}
			if got != want {
				t.Errorf("%s: %s is made of what is %s, want %s", table.what, template, got, want)
			}
		}
	}
}

// What an expression left out without a word still counts as asked for.
func TestAnExpressionThatAskedForDataIsKnown(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{"region": "eu", "filter": map[string]any{}}}
	for template, want := range map[string]expression.Origin{
		"{{ $json.lang || '' }}":           {Asked: true, Blank: true},
		"{{ ($json.lang ?? '').trim() }}":  {Asked: true, Blank: true},
		"{{ $json.draft ? 'draft' : '' }}": {Blank: true},
		"{{ '' }}":                         {Blank: true},
		"{{ {} }}":                         {},
		"{{ $json.filter }}":               {Asked: true, Present: true},
		"{{ { ...($json.lang && { lang: $json.lang }) } }}":                             {Asked: true},
		"{{ Object.fromEntries(Object.entries({ a: $json.a }).filter(([, v]) => v)) }}": {Asked: true},
		"{{ $json.nobody.name.first() }}":                                               {Asked: true, Missing: true},
	} {
		if got := expression.Origins(template, ctx); len(got) != 1 || got[0] != want {
			t.Errorf("%s = %+v, want %+v", template, got, want)
		}
	}
	if got := expression.Origins("no expression", ctx); len(got) != 0 {
		t.Errorf("a text without an expression = %+v", got)
	}
}

// What it takes to look through a list counts as steps, as it does for the expression.
func TestLookingForWhatIsMissingHasAnEnd(t *testing.T) {
	t.Parallel()
	rows := make([]any, 20_000)
	for index := range rows {
		rows[index] = "x"
	}
	ctx := expression.Context{JSON: map[string]any{"rows": rows}}
	template := "{{ [...$json.rows, $json.none].map((row, index, all) => all[index] && all[0] && all[1] && row).length }}"
	if _, err := expression.Evaluate(template, ctx); err != nil {
		t.Fatal(err)
	}
	if got := expression.Origins(template, ctx); len(got) != 1 || !got[0].Missing {
		t.Errorf("a list looked through for each of its entries = %+v", got)
	}
}

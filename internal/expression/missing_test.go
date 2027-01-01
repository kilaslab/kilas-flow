package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// A caller is told that a text or an object was made with a value that is not there. What
// the author wrote for that case is a value.
func TestAValueThatIsNotThereIsNoted(t *testing.T) {
	t.Parallel()
	fields := map[string]any{"region": "eu", "none": nil, "blank": " ", "list": []any{"a"}, "count": 0.0}
	for template, want := range map[string]bool{
		"docs-{{ $json.region }}-{{ $json.tenant }}":              true,
		"docs-{{ $json.none }}":                                   true,
		"docs-{{ $json.blank }}":                                  true,
		"{{ 'docs-' + $json.tenant }}":                            true,
		"{{ $json.tenant + '-docs' }}":                            true,
		"{{ 'docs-' + $json.region + '-' + $json.blank.trim() }}": true,
		"{{ `docs-${$json.tenant}` }}":                            true,
		"{{ `docs-${$json.tenant * 2}` }}":                        true,
		"{{ 'docs-'.concat($json.tenant) }}":                      true,
		"{{ ['docs', $json.tenant].join('-') }}":                  true,
		"{{ 'docs-X'.replace('X', $json.tenant) }}":               true,
		"{{ 'docs-X'.replace(/X/, $json.tenant) }}":               true,
		"{{ 'docs-X'.replace(/X/, () => $json.tenant) }}":         true,
		"{{ encodeURIComponent($json.tenant) }}":                  true,
		"docs-{{ $json.tenant || '' }}":                           true,
		"{{ { customer: $json.tenant } }}":                        true,
		"{{ { a: 1, b: [{ customer: $json.tenant }] } }}":         true,
		"{{ JSON.stringify({ a: 1, customer: $json.tenant }) }}":  true,
		"{{ ({ a: 1, customer: $json.tenant }).toJsonString() }}": true,

		"docs-{{ $json.region }}":                                                       false,
		"{{ 'docs-' + $json.region + ' ' + $json.count }}":                              false,
		"{{ 'docs-' + ($json.tenant || 'none') }}":                                      false,
		"{{ `docs-${$json.tenant ?? 'none'}` }}":                                        false,
		"docs{{ $json.draft ? '-draft' : '' }}":                                         false,
		"{{ 'docs' + ($json.draft ? '-draft' : '') }}":                                  false,
		"docs-{{ parseInt($json.version) || 1 }}":                                       false,
		"docs-{{ $json.list[$json.at] || 'none' }}":                                     false,
		"{{ 'docs-' + $json.region.replace('e', '') }}":                                 false,
		"{{ { region: $json.region, ...($json.tenant && { a: 1 }) } }}":                 false,
		"{{ Object.fromEntries(Object.entries({ a: $json.a }).filter(([, v]) => v)) }}": false,
	} {
		missing := false
		if _, err := expression.Evaluate(template, expression.Context{JSON: fields, Missing: &missing}); err != nil {
			t.Errorf("%s: %v", template, err)
		} else if missing != want {
			t.Errorf("%s: missing = %v, want %v", template, missing, want)
		}
	}
}

func TestATextWithNoValueInItIsTold(t *testing.T) {
	t.Parallel()
	context := expression.Context{JSON: map[string]any{"channel": "C1", "blank": " ", "none": nil}}
	for body, want := range map[string]bool{
		"'wa-' + $json.phone":                          true,
		"`wa-${$json.phone}:${$json.none}`":            true,
		"'wa-' + ($json.blank + '-x')":                 true,
		"'wa-' + $json.phone + ($json.vip ? 'v' : '')": true,
		"$json.channel + ':' + $json.thread":           false,
		"`${$json.channel}:${$json.thread}`":           false,
		"'wa-' + 'all'":                                false,
		"$json.channel":                                false,
		"$json.phone || 'none'":                        false,
		"'wa-' + ($json.phone || 'none')":              false,
		"'A2:B' + ($json.last || '')":                  false,
		"'wa-' + $json.blank":                          true,
	} {
		if got := expression.OnlyText(body, context); got != want {
			t.Errorf("OnlyText(%s) = %v, want %v", body, got, want)
		}
	}
}

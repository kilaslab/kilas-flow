package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// What most fields hold, as a node evaluates it: the same few texts for each item.
func BenchmarkOrdinaryExpressions(b *testing.B) {
	ctx := fuzzContext()
	for _, c := range []struct{ name, template string }{
		{"field", "{{ $json.name }}"},
		{"path", "{{ $json.nested.deep.value }}"},
		{"text", "Hello {{ $json.name }}, you have {{ $json.count }} items"},
		{"arithmetic", "{{ $json.count * $json.price / 100 }}"},
		{"conditional", "{{ $json.count > 2 ? $json.name.toUpperCase() : 'none' }}"},
		{"node", "{{ $('Get User').first().json.id }}"},
		{"map", "{{ $json.rows.map(row => row.n * 2).join(',') }}"},
		{"object", "{{ { id: $json.count, name: $json.name, tags: $json.tags } }}"},
		{"template", "{{ `${$json.name} (${$json.count})` }}"},
		{"date", "{{ $now.plus({ days: 1 }).toFormat('yyyy-MM-dd') }}"},
		{"replace", "{{ $json.html.replace('<b>', '').replaceAll('x', 'y') }}"},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if _, err := expression.Evaluate(c.template, ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Reading an expression, which happens once for each text that is new.
func BenchmarkReadingExpressions(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		if _, err := expression.Inspect("{{ $json.rows.filter(row => row.n > 1 && row.name !== 'x').map(row => `${row.n / 2}: ${row.name}`).join(', ') }}"); err != nil {
			b.Fatal(err)
		}
	}
}

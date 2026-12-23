package expression_test

import (
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func manyItems(count int) []map[string]any {
	items := make([]map[string]any, count)
	for index := range items {
		items[index] = map[string]any{"n": float64(index), "tags": []any{"a", "b"}}
	}
	return items
}

func listContext(items []map[string]any, index int, lists *expression.Lists) expression.Context {
	return expression.Context{
		JSON: items[index], Input: map[string][]map[string]any{"main": items, "other": items[:3]}, ItemIndex: index, Lists: lists,
		NodeItems:    map[string]expression.NodeItem{"Up": {Items: items, OutputLengths: []int{4, len(items) - 4}}},
		NodeBranches: map[string]int{"Up": 1},
	}
}

// What an expression says does not depend on whether another item has already
// made the list it reads, nor on what that item did with it.
func TestSharedListsReadAsOwnOnes(t *testing.T) {
	items := manyItems(12)
	var lists expression.Lists
	templates := []string{
		`{{ $input.all().length }}`, `{{ $input.all() }}`, `{{ $input.all }}`, `{{ $input.main }}`, `{{ $input.other.length }}`,
		`{{ $input.all().reverse()[0].json.n }}`, `{{ $input.all().map(i => i.json.n).join() }}`, `{{ $input.first().json.n }}`, `{{ $input.last().json.n }}`,
		`{{ $input.all().concat([1]).length }}`, `{{ $input.all().filter(i => i.json.n > $json.n) }}`,
		`{{ $('Up').all().length }}`, `{{ $('Up').all(0) }}`, `{{ $('Up').all[0].json.n }}`, `{{ $('Up').all(1).sort((a, b) => b.json.n - a.json.n)[0].json.n }}`,
	}
	for range 2 {
		for _, template := range templates {
			for _, index := range []int{0, 7} {
				want, wantErr := expression.Evaluate(template, listContext(items, index, nil))
				got, err := expression.Evaluate(template, listContext(items, index, &lists))
				if fmt.Sprint(err) != fmt.Sprint(wantErr) || !reflect.DeepEqual(got, want) {
					t.Errorf("%s for item %d = %v, %v; alone it is %v, %v", template, index, got, err, want, wantErr)
				}
			}
		}
	}
}

// A node may change what an expression gave it, which is its own.
func TestAChangedResultLeavesTheSharedList(t *testing.T) {
	items := manyItems(8)
	var lists expression.Lists
	resolve := func() []any {
		value, err := expression.Resolve(map[string]any{"v": map[string]any{"mode": "expression", "value": `{{ $input.all() }}`}}, listContext(items, 0, &lists))
		if err != nil {
			t.Fatal(err)
		}
		return value["v"].([]any)
	}
	first := resolve()
	first[1].(map[string]any)["json"].(map[string]any)["n"] = "changed"
	first[2] = nil
	if second := resolve(); second[1].(map[string]any)["json"].(map[string]any)["n"] != float64(1) || second[2] == nil || items[1]["n"] != float64(1) {
		t.Errorf("a changed result shows in the next one: %v", second)
	}
}

// The list is made once for all the items that read it.
func TestReadingEveryItemForEachItemIsNotTheSquare(t *testing.T) {
	items := manyItems(2000)
	var lists expression.Lists
	for _, template := range []string{`{{ $input.all().length }}`, `{{ $('Up').all().length }}`, `{{ $('Up').all.length }}`} {
		read := func() {
			if _, err := expression.Evaluate(template, listContext(items, 5, &lists)); err != nil {
				t.Fatal(err)
			}
		}
		read()
		if allocations := testing.AllocsPerRun(20, read); allocations > 300 {
			t.Errorf("%s made %.0f allocations for a second item, so it wraps the whole list again", template, allocations)
		}
	}
}

func TestSharedListsServeSeveralGoroutines(t *testing.T) {
	items := manyItems(50)
	var lists expression.Lists
	var group sync.WaitGroup
	for index := range items {
		group.Go(func() {
			if got, err := expression.Evaluate(`{{ $input.all().length + $('Up').all(0).length }}`, listContext(items, index, &lists)); err != nil || got != float64(54) {
				t.Errorf("item %d read %v, %v", index, got, err)
			}
		})
	}
	group.Wait()
}

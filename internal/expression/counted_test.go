package expression

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Every function there is counts the work it does, or neither the step budget
// nor the time of the node ends an expression that calls it again and again. So
// each is called with everything large it could be given, and the time it takes
// has to be in its steps. A function that is added is in here by itself.
func TestEveryFunctionCountsItsWork(t *testing.T) {
	const size = 2 << 20
	var (
		plain  = strings.Repeat("Xx", size/2)
		spaces = strings.Repeat(" ", size)
		digits = strings.Repeat("1", size)
		wide   = strings.Repeat("é", size/2)
		date   = dateValue{at: time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)}
		many   = make([]any, 20_000)
		names  = map[string]any{}
		one    = map[string]any{plain: 1.0}
		self   = closure{params: []string{"x"}, body: identNode{name: "x"}}
	)
	for index := range many {
		many[index] = float64(index % 1000)
	}
	for index := range 16 {
		names[plain[:size/16]+fmt.Sprint(index)] = float64(index)
	}
	values := map[string]any{
		"a text": plain, "spaces": spaces, "digits": digits, "a wide text": wide, "long names": names, "one long name": one,
		"a list": many, "texts": []any{plain, plain}, "pairs": []any{[]any{plain, 1.0}, []any{digits, 2.0}}, "a date": date, "a number": 3.0,
		"a length of time": &duration{map[string]float64{"day": 1.5}}, "a stretch of time": &interval{date, date.moved(date.at.AddDate(1, 0, 0))},
		"JSON": `{"` + plain + `": 1}`, "short": "ab", "a function": self,
	}
	// check calls something until it was quick once, or too long for its steps
	// every time. It waits longer before each new try, as a busy machine is slow
	// for a while.
	check := func(what string, call func(*evaluator)) {
		var worst string
		for try := range 10 {
			time.Sleep(time.Duration(try*try) * 5 * time.Millisecond)
			all := newEvaluation(&Context{JSON: map[string]any{"text": plain, "names": names}, Now: date.at})
			all.engine.ctx = &all.ctx
			started := time.Now()
			call(&all.engine)
			took := time.Since(started)
			all.leave()
			if took < 100*time.Microsecond || took/time.Duration(all.engine.steps+1) < 3*time.Microsecond {
				return
			}
			worst = fmt.Sprintf("%s in %d steps", took, all.engine.steps)
		}
		t.Errorf("%s took %s", what, worst)
	}
	arguments := func(bounds arity, each func(string, []any)) {
		if bounds.min == 0 {
			each("", nil)
		}
		if bounds.max == 0 {
			return
		}
		for name, value := range values {
			if bounds.min <= 1 {
				each(name, []any{value})
			}
			if bounds.max >= 2 || bounds.max < 0 {
				each("short, "+name, []any{"ab", value})
				each(name+" twice", []any{value, value})
			}
		}
	}
	for name, method := range methods {
		for kind, receiver := range values {
			arguments(method.bounds, func(given string, args []any) {
				check(fmt.Sprintf("%s.%s(%s)", kind, name, given), func(e *evaluator) { _, _ = e.method(name, receiver, args) })
			})
		}
	}
	functions := func(prefix string, all map[string]builtinFunc) {
		for name, function := range all {
			if function.call == nil {
				continue
			}
			arguments(function.bounds, func(given string, args []any) {
				check(fmt.Sprintf("%s%s(%s)", prefix, name, given), func(e *evaluator) { _, _ = e.run(function, args) })
			})
		}
	}
	functions("", builtins)
	for namespace, members := range namespaceFuncs {
		functions(namespace+".", members)
	}
	// What is written without a function.
	scoped := &scope{params: []string{"a", "b"}}
	for left, a := range values {
		for right, b := range values {
			for _, body := range []string{"a + b", "a - b", "a == b", "a === b", "a < b", "a[b]", "`${a}${b}`", "[...a, b]", "$json[a]", "$node[a]", "$env[a]", "!a", "-a", "a ? 1 : 2", "a && b", "$items(a)", "$(a)",
				"({ ...a })", "({ [a]: 1 })", "[...new Set(a)]", "typeof a", "(([c, ...d]) => d)(a)", "(({ c, ...d }) => d)(a)", "new Date(a)", "new RegExp(a)",
				"a.replace(/x(x)?/gi, 'c$1')", "'c'.replace(/c/, a)", "a.split(/(X)/)", "a.match(/x/g)", "[...a.matchAll(/xX/g)]", "a.search(/\\d$/)", "/\\Wé$/.test(a)"} {
				if !strings.Contains(body, "b") && right != "short" {
					continue
				}
				tree, err := parsed.get(body)
				if err != nil {
					continue
				}
				check(fmt.Sprintf("%s with %s and %s", body, left, right), func(e *evaluator) {
					here := *scoped
					here.args = []any{a, b}
					e.vars = &here
					_, _ = e.eval(tree)
				})
			}
		}
	}
}

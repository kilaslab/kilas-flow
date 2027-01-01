package jsrun_test

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/jsmath"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// Expressions and the Code node give the same powers: the engine has a copy of its own of
// what internal/jsmath has.
func TestPowersAreThoseOfExpressions(t *testing.T) {
	gojaOnly(t, "Node.js 24 has a power and a logarithm of its own, which differ in the last digit of some")
	random := rand.New(rand.NewPCG(1, 2))
	pairs := [][2]float64{{8, 1.0 / 3}, {9, 1.5}, {1.0075, 360}, {-8, 1.0 / 3}, {0, -1}, {1e300, 1.1}, {1e-300, 1.1}, {2, -1074}}
	for range 1000 {
		pairs = append(pairs, [2]float64{random.Float64() * 100, random.Float64()*40 - 20}, [2]float64{1 + random.Float64()/10, float64(random.IntN(400))})
	}
	var source strings.Builder
	source.WriteString("return [{ json: { said: [")
	for _, pair := range pairs {
		fmt.Fprintf(&source, "[%g,%g],", pair[0], pair[1])
	}
	source.WriteString("].map(([x, y]) => `${x ** y} ${Math.pow(x, y)} ${Math.log10(Math.abs(x))}`) } }]")
	result, err := newRunner().Run(context.Background(), jsrun.Task{Source: source.String()})
	if err != nil {
		t.Fatal(err)
	}
	said := result.Items[0].JSON["said"].([]any)
	different := 0
	for index, pair := range pairs {
		var power, called, log float64
		text := strings.ReplaceAll(strings.ReplaceAll(said[index].(string), "Infinity", "Inf"), "+Inf", "Inf")
		if _, err := fmt.Sscan(text, &power, &called, &log); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		want := jsmath.Pow(pair[0], pair[1])
		if !same(power, want) || !same(called, want) || !same(log, jsmath.Log10(math.Abs(pair[0]))) {
			if different++; different < 5 {
				t.Errorf("%g to the power of %g: the engine says %s, internal/jsmath %g", pair[0], pair[1], text, want)
			}
		}
	}
}

func same(a, b float64) bool { return a == b || math.IsNaN(a) && math.IsNaN(b) }

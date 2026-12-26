package goja

import "testing"

func TestSortKeepsEqualOnesInOrder(t *testing.T) {
	for _, compare := range []string{
		`(a, b) => b.n - a.n`,
		`(a, b) => (a.n - b.n) * -1`,
		`(a, b) => -(a.n - b.n)`,
		`(a, b) => a.n === b.n ? -0 : b.n - a.n`,
		`(a, b) => a.n === b.n ? NaN : b.n - a.n`,
		`(a, b) => a.n === b.n ? undefined : b.n - a.n`,
		`(a, b) => a.n === b.n ? "" : String(b.n - a.n)`,
		`(a, b) => a.n < b.n || (a.n > b.n ? -Infinity : false)`,
	} {
		for _, call := range []string{"slice().sort", "toSorted"} {
			// Longer than what is sorted by insertion alone.
			script := `
			const rows = Array.from({length: 1000}, (_, i) => ({n: i * 7 % 5, i}));
			const sorted = rows.` + call + `(` + compare + `);
			let wrong = 0;
			for (let i = 1; i < sorted.length; i++) {
				const a = sorted[i - 1], b = sorted[i];
				if (a.n < b.n || a.n === b.n && a.i > b.i) wrong++;
			}
			wrong`
			if v, err := New().RunString(script); err != nil || v.ToInteger() != 0 {
				t.Errorf("%s with %s: %v out of place (%v)", call, compare, v, err)
			}
		}
	}
}

func TestSortTypedArrayComparator(t *testing.T) {
	testScript(`
	const a = new Float64Array([3, 1, 2]);
	[a.sort((x, y) => -0), a.toSorted((x, y) => NaN), a.toSorted((x, y) => (x - y) * -1), a.toSorted((x, y) => x > y)].join(" ")`,
		asciiString("3,1,2 3,1,2 3,2,1 3,1,2"), t)
}

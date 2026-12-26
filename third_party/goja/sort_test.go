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

// What the comparator does to the array has no part in the result, and an
// array whose comparator throws stays as it was.
func TestSortWhileTheArrayChanges(t *testing.T) {
	for src, want := range map[string]string{
		`const a = [3, 1, 2, 5, 4]; a.sort((x, y) => { a.length = 2; return x - y; }); a.join()`:                                                                "1,2,3,4,5",
		`const a = [3, 1, 2]; a.sort((x, y) => { if (a.length < 4) a.push(0); return x - y; }); a.join()`:                                                       "1,2,3,0",
		`const a = [3, 1, 2]; a.sort((x, y) => { a[3000] = 1; return x - y; }); a.slice(0, 3).join() + " " + a.length`:                                          "1,2,3 3001",
		`const a = [3, 1, 2]; a.sort((x, y) => { a[0] = 9; delete a[1]; return x - y; }); a.join()`:                                                             "1,2,3",
		`const a = [3, 1, 2]; a.sort((x, y) => { a.sort((x, y) => y - x); return x - y; }); a.join()`:                                                           "1,2,3",
		`const a = [{ toString() { a.length = 0; return "b"; } }, "a", "c"]; String(a.sort()[0]) + a.length`:                                                    "a3",
		`const a = [3, , 1, undefined]; a.sort((x, y) => { a.length = 0; return x - y; }); a.join() + a.length`:                                                 "1,3,3",
		`const a = [3, 1, 2]; try { a.sort((x, y) => { Object.freeze(a); return x - y; }); } catch (e) { a.join() + " " + e.name }`:                             "3,1,2 TypeError",
		`const a = [3, 1, 2, 5, 4]; let n = 0; try { a.sort((x, y) => { if (++n === 4) throw 1; return x - y; }); } catch {} a.join()`:                          "3,1,2,5,4",
		`const a = [2, 1]; try { a.sort(() => 1n); } catch (e) { e.name + a.join() }`:                                                                           "TypeError2,1",
		`const a = new Uint8Array([3, 1, 2]); a.sort((x, y) => { a.fill(9); return x - y; }); a.join()`:                                                         "1,2,3",
		`const a = new Uint8Array([5, 3, 1, 2]).subarray(1); let n = 0; try { a.sort((x, y) => { if (++n === 2) throw 1; return x - y; }); } catch {} a.join()`: "3,1,2",
	} {
		v, err := New().RunString(src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if got := v.String(); got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
}

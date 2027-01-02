# goja: provenance

The JavaScript engine of the Code node, with KilasFlow's changes. `go.mod` replaces `github.com/dop251/goja` with this directory, so `goja_nodejs` uses it too.

## Upstream

| | |
| --- | --- |
| Repository | <https://github.com/dop251/goja> |
| Commit | `793a2a65c13b` (module version `v0.0.0-20260917113740-793a2a65c13b`) |
| Licence | MIT. See `LICENSE` in this directory |

The module as published is the commit before the first change here: `git log -- third_party/goja`. Left out: upstream's GitHub workflows, its command line program and two code generators.

## Changes

- **Hot loops run on registers.** `fast.go` says how and why it gives the same results; `fast_translate.go` and `fast_run.go` do it. Hooks: `compileAST` in `runtime.go`, `throw` and `run` in `vm.go`, and `fastMethodProp` on the built-ins a loop calls directly.
- **The parser stops at 1,500 levels** (`deeper` in `parser/parser.go`), before a deep source takes the process's stack, and when arrow functions in the parameters of others make it read the same text again and again (`readAgain`).
- **Small objects keep their properties in a list,** not a map (`object_props.go`), and a function holds room for its usual ones (`func.go`).
- **JSON is read straight into values,** not token by token through encoding/json (`json_read.go`), which still gets what is malformed or very deep, and says what is wrong with it. Plain arrays and objects are written without a list of keys or a text per index (`builtin_json.go`), into a buffer that takes less room (`json_buffer.go`).
- **Arrays grow faster.** Filling one by one copied it five times over and asked the prototypes by a text for every element. The room now doubles up to a megabyte (`growArray` in `array.go`), and a new element goes straight in where nothing else has a say (`addNew`, `isPlainArrayPrototype`).
- **`MarkElements` and `Marked`** (`mark.go`) tell a script's input items apart without a WeakMap entry each.
- **Fixed: `JSON.stringify` with indentation** lost count after an empty array or object, and cut an indentation that isn't ASCII in the middle of a character.
- **Fixed: `break` and `continue` in code that never runs,** such as `if (false) { break; }` in a loop, overwrote other instructions (`enterDummyMode` in `compiler.go`).
- **Fixed: `"\u{10FFFF}"`** made the parser panic (`scanEscape` in `parser/lexer.go`).
- **Fixed: a label that is there already** is one error, not one for every statement around that has it (`parseStatement` in `parser/statement.go`).
- **Fixed: `arguments` first named in an arrow function** made the engine fail (`lookupName` in `compiler.go`).
- **Fixed: what `finally` throws** no longer reaches the `catch` of the same statement (`enterFinally` in `vm.go`).
- **Fixed: bit operations and integer arrays** given numbers of 2^63 and more (`wrapFloat` in `runtime.go`).
- **Fixed: zero times a negative number is `-0`** (`_mul` in `vm.go`).
- **Fixed: a comparator that returns `-0`** counted as "smaller", so sorting with `(a - b) * -1` turned the order of equal items around (`sortCompare` in `builtin_array.go`, `Less` in `builtin_typedarrays.go`). `TestSortComparatorReturnValueNegZero` and its twin for typed arrays asked for that; they now ask for what ECMAScript says.
- **Fixed: a comparator that changes the array** made the engine fail when it got shorter, and one that throws left it half sorted. A copy is sorted and written back (`arrayproto_sort`, `sortTypedArray`).
- **Fixed: a direct `eval` in a `switch` that declares variables** made the engine ask for 64 GB (`compileSwitchStatement` in `compiler_stmt.go`).
- **Fixed: `a < b < c`** and the like, with `in` and `instanceof` too, were read from right to left (`parseRelationalExpression` in `parser/expression.go`).
- **Fixed: `includes(0)` finds `-0`,** and in arrays of floats `indexOf` and `lastIndexOf` do too (`arrayproto_includes`, `rawForms`).
- **Fixed: `x++` on `-0`** gave a 1 that `includes`, `Map` and `Set` did not find (`_inc` and `_dec` in `vm.go`).
- **Fixed: `Math.sign`** of something that is no number, such as `false` or `"x"`, gave it back as it was (`math_sign` in `builtin_math.go`).
- **Fixed: `**`, `Math.pow` and `Math.log10`** were off in the last digit for many fractions: `8 ** (1 / 3)` gave 1.9999999999999998 (`floatPow` and `log10` in `builtin_math.go`). `fdlibm_pow.go` is written after `e_pow.c` of FreeBSD's msun and keeps its notice: Copyright (C) 2004 by Sun Microsystems, Inc., free to use, copy, modify and distribute with that notice.
- **Fixed: a proxy among the prototypes of its own target** let a read, a write or a walk along the prototypes go on without an end. After 10,000 proxies it now ends like a recursion that is too deep (`enter` and `prototypes` in `proxy.go`).
- **Fixed: a built-in function that comes back to itself** with no function of the script in between, such as `o.toString = String.bind(null, o)`, went on until the memory was gone. It ends the same way, and the two are counted together (`enterNative` in `vm.go`, `callFromNative` in `func.go`).
- **Fixed: `Date.parse` and `new Date(text)`** took phone numbers, amounts and codes for dates, and read "Agustus 7, 1999" as the 1st of July. `date_parser_node.go` reads them as Node.js does. `Runtime.SetLooseDates` keeps the old way.
- **Fixed: regular expressions.** `\p{…}` with the flag `u` matched nothing: `regexp_properties.go` writes out the characters of each property, with Go's Unicode tables and the emoji of Unicode 17. With `g`, `match` and `replace` left out an empty match right behind another one, `split` gave an empty text between two such matches, and `replace` with `u` but without `g` could replace every match (`regexp.go`, `builtin_regexp.go`).
- **Taken from upstream since,** with their tests: views of a detached buffer (`35fdc4b`), `'é'.replaceAll('', …)` that never ended (`188d7fe`), `BigInt.asIntN` and `asUintN` that made room for 2^bits (`82fa4bf`), and the error for an element of a sparse array that can't be deleted, which wrote out the whole array (`6b43ee2`). Looked through up to `7afbd42` of January 1, 2027.
- **`go.mod` and `go.sum`** name the versions that the server ships, so that the tests here run with them.
- `parser/parser_test.go`: a made-up path without a home directory in it.

## Tests

`make goja-test` runs upstream's tests, ours and the ECMAScript conformance suite, which it downloads, once as usual and once with every loop translated at its first pass. `TestTranslatedLoopsAtRandom` compares random programs with the interpreter; `FAST_SEEDS=1-100000` runs more of them.

## Taking a newer upstream

Watch the repository above by hand: `govulncheck` cannot match an advisory for a module that is replaced. Put the new files over these, carry the changes above over, and run `make goja-test`.

## Files

Go files are covered by the tests above. The others are upstream's, but for `go.mod` and `go.sum`:

| Vendored path | Upstream path | SHA-256 |
| --- | --- | --- |
| `LICENSE` | `LICENSE` | `8a1266c1dd7d22027455bea83b92087f606c8d5fc701b269a8411f008ed49a99` |
| `README.md` | `README.md` | `d69c75f2aaa000602de737534077e8df89ffae14057bed3b5395870f2a77c0ff` |
| `.gitignore` | `.gitignore` | `4272013a4cba8a4baa7d638ed1731cfff6fbfb97a92786e8882e3f036feed62e` |
| `.tc39_test262_checkout.sh` | `.tc39_test262_checkout.sh` | `1c8eb1aa04c7507830cf65af4ac28550eab2624ff92aa1c4cad70889e83952a6` |
| `go.mod` | `go.mod` | `c6259bbe76295e9bd4280e04780047612307c8d3c833d23543b7d7e361ec581b` |
| `go.sum` | `go.sum` | `bae0c03a80cc80f1b10038db3200e1a8ac9f37e1b059f5b1098a5b46057ffc4c` |
| `staticcheck.conf` | `staticcheck.conf` | `a4cb7afa162754e49104845bfde17fc63d1901a0febd6be020abfe682a0fecb1` |

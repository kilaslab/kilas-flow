package goja

import (
	"errors"
	"testing"
)

// A built-in function that comes back to itself ends like a recursion that is too
// deep, and not with the memory of the process.
func TestBuiltInFunctionsThatCallThemselves(t *testing.T) {
	for name, script := range map[string]string{
		"a getter":           `Object.defineProperty(o, 'x', {get: Reflect.get.bind(null, o, 'x')}); o.x`,
		"a setter":           `Object.defineProperty(o, 'x', {set: Reflect.set.bind(null, o, 'x')}); o.x = 1`,
		"toString":           `o.toString = String.bind(null, o); String(o)`,
		"valueOf":            `o.valueOf = Number.bind(null, o); +o`,
		"Symbol.toPrimitive": `o[Symbol.toPrimitive] = Number.bind(null, o); +o`,
		"toJSON":             `o.toJSON = JSON.stringify.bind(JSON, o); JSON.stringify(o)`,
		"an iterator":        `o[Symbol.iterator] = Array.from.bind(null, o); Array.from(o)`,
		"a replacement":      `o.toString = String.prototype.replace.bind('a', 'a', o); o.toString()`,
		"apply":              `const f = Reflect.apply.bind(null, Reflect.apply, null); const args = []; args.push(Reflect.apply, null, args); Reflect.apply(...args)`,
		"bound a lot":        `let f = () => 1; for (let i = 0; i < 12000; i++) f = f.bind(null); f()`,
		"getters in a row":   `let p = {x: 1}; for (let i = 0; i < 12000; i++) { const n = {}; Object.defineProperty(n, 'x', {get: Reflect.get.bind(null, p, 'x')}); p = n } p.x`,
	} {
		t.Run(name, func(t *testing.T) {
			vm := New()
			_, err := vm.RunString(`const o = {}; try { ` + script + ` } catch (e) { 'caught' }`)
			var overflow *StackOverflowError
			if !errors.As(err, &overflow) || vm.vm.natives != 0 || len(vm.vm.callStack) != 0 {
				t.Errorf("error = %v, %d and %d calls stay", err, vm.vm.natives, len(vm.vm.callStack))
			}
		})
	}
	vm := New()
	if got, err := vm.RunString(`
		const inner = {toString: () => { throw new Error('no') }};
		let caught = 0;
		for (let i = 0; i < 20000; i++) try { [1].map(String.bind(null, inner)) } catch { caught++ }
		caught + [1, 2].map(String).join('') + [0, 1].filter(Boolean).length`); err != nil || got.String() != "20000121" || vm.vm.natives != 0 {
		t.Errorf("after errors: %v, %v, %d calls stay", got, err, vm.vm.natives)
	}
}

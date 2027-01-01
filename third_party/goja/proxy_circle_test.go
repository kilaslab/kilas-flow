package goja

import (
	"errors"
	"testing"
	"time"
)

// A proxy that is the prototype of its own target has no end: what goes along the
// prototypes ends like a recursion without an end, and does not take the process along.
func TestProxyInItsOwnPrototypes(t *testing.T) {
	for _, use := range []string{
		`p.x`, `o.x`, `o[7]`, `o[Symbol.iterator]`, `"x" in p`, `7 in o`, `Symbol.iterator in o`,
		`o.x = 1`, `o[7] = 1`, `o[Symbol.iterator] = 1`, `Reflect.set(p, "x", 1, {})`,
		`o instanceof Array`, `Array.prototype.isPrototypeOf(o)`, `for (const name in o) {}`,
		`String(o)`, `(function f() { return o.x })()`,
	} {
		vm := New()
		vm.SetMaxCallStackSize(200)
		setUp := `const o = Object.create(null); const p = new Proxy(o, {}); Object.setPrototypeOf(o, p); `
		if _, err := vm.RunString(setUp + `let caught = false`); err != nil {
			t.Fatal(err)
		}
		over := make(chan error, 1)
		go func() { _, err := vm.RunString(use); over <- err }()
		select {
		case err := <-over:
			var overflow *StackOverflowError
			if !errors.As(err, &overflow) {
				t.Errorf("%s: %v", use, err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s has no end", use)
		}
		if vm.vm.natives != 0 {
			t.Errorf("%s: %d proxies stay counted", use, vm.vm.natives)
		}
		// The engine goes on, and what is there is found as before.
		value, err := vm.RunString(`Object.setPrototypeOf(o, { y: 2 }); p.y + ("y" in p ? 1 : 0)`)
		if err != nil || value.ToInteger() != 3 {
			t.Errorf("after %s: %v, %v", use, value, err)
		}
	}
}

// Proxies of proxies are no circle, and an error on the way leaves nothing counted.
func TestProxiesOfProxies(t *testing.T) {
	vm := New()
	value, err := vm.RunString(`
		let p = { x: 1, get bad() { throw new Error("no") } };
		class A {}
		Object.setPrototypeOf(p, A.prototype);
		for (let i = 0; i < 5000; i++) p = new Proxy(p, {});
		let caught = 0;
		for (let i = 0; i < 5; i++) { try { p.bad } catch (e) { caught++ } }
		p.x = 2;
		[p.x, "x" in p, p instanceof A, caught].join()`)
	if err != nil || value.String() != "2,true,true,5" {
		t.Errorf("%v, %v", value, err)
	}
	if vm.vm.natives != 0 {
		t.Errorf("%d proxies stay counted", vm.vm.natives)
	}
}

// The same where the handler itself is asked on the way.
func TestProxyWhoseHandlerIsInTheCircle(t *testing.T) {
	for _, setUp := range []string{
		`const o = Object.create(null); const p = new Proxy(o, Reflect); Object.setPrototypeOf(o, p);`,
		`const o = {}; const p = new Proxy({}, o); Object.setPrototypeOf(o, p);`, // the handler among its own prototypes
	} {
		for _, use := range []string{`p.x`, `p[7]`, `p[Symbol.iterator]`, `"x" in p`, `p.x = 1`, `String(p)`, `Reflect.set(p, "x", 1, {})`} {
			vm := New()
			vm.SetMaxCallStackSize(200)
			_, err := vm.RunString(setUp + use)
			var overflow *StackOverflowError
			if !errors.As(err, &overflow) || vm.vm.natives != 0 || len(vm.vm.callStack) != 0 {
				t.Errorf("%s %s: %v, %d proxies and %d calls stay", setUp, use, err, vm.vm.natives, len(vm.vm.callStack))
			}
			if value, err := vm.RunString(`Object.setPrototypeOf(o, null); 1 + 1`); err != nil || value.ToInteger() != 2 {
				t.Errorf("after %s %s: %v, %v", setUp, use, value, err)
			}
		}
	}
}

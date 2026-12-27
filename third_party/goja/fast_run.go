package goja

import (
	"math"
	"math/bits"
	"sync/atomic"
)

// fast_run.go runs a translated loop. See fast.go for what it is.

// fastFrame holds the registers of one run of a translated loop. The numbers
// and the values lie apart, so that arithmetic never writes a pointer.
type fastFrame struct {
	n [fastMaxRegs]fastNum
	v [fastMaxRegs]Value
}

func fastSplit(v Value) (fastNum, Value) {
	switch x := v.(type) {
	case valueInt:
		return fastNum{uint64(x), fastInt}, nil
	case valueFloat:
		return fastFloatOf(float64(x)), nil
	case valueBool:
		return fastBoolOf(bool(x)), nil
	}
	return fastNum{0, fastRef}, v
}

func (f *fastFrame) set(reg uint8, v Value) {
	switch x := v.(type) {
	case valueInt:
		f.n[reg] = fastNum{uint64(x), fastInt}
	case valueFloat:
		f.n[reg] = fastFloatOf(float64(x))
	case valueBool:
		f.n[reg] = fastBoolOf(bool(x))
	default:
		f.n[reg].kind = fastRef
		f.v[reg] = v
	}
}

// box returns a register as the value the rest of the engine knows.
func (f *fastFrame) box(reg uint8) Value {
	n := &f.n[reg]
	switch n.kind {
	case fastInt:
		return intToValue(int64(n.bits))
	case fastFloat:
		return floatToValue(math.Float64frombits(n.bits))
	case fastBool:
		if n.bits != 0 {
			return valueTrue
		}
		return valueFalse
	}
	return f.v[reg]
}

func (n *fastNum) float() float64 {
	if n.kind == fastInt {
		return float64(int64(n.bits))
	}
	return math.Float64frombits(n.bits)
}

// truthy is ToBoolean.
func (f *fastFrame) truthy(reg uint8) bool {
	n := &f.n[reg]
	switch n.kind {
	case fastInt, fastBool:
		return n.bits != 0
	case fastFloat:
		x := math.Float64frombits(n.bits)
		return x != 0 && x == x
	}
	return f.v[reg].ToBoolean()
}

// index returns a register as an array index, if it is one.
func (n *fastNum) index() (int, bool) {
	if n.kind == fastInt {
		return int(int64(n.bits)), int64(n.bits) >= 0
	}
	if n.kind == fastFloat {
		if i, ok := floatToInt(math.Float64frombits(n.bits)); ok && i >= 0 {
			return int(i), true
		}
	}
	return 0, false
}

// acquireFast returns the registers for a loop about to run, or nil when too
// many run inside each other.
func (vm *vm) acquireFast() *fastFrame {
	if vm.fastDepth == len(vm.fastFrames) {
		if vm.fastDepth == fastMaxDepth {
			return nil
		}
		vm.fastFrames = append(vm.fastFrames, new(fastFrame))
	}
	vm.fastDepth++
	return vm.fastFrames[vm.fastDepth-1]
}

// enter runs the loop from point, or returns false when it can't be entered
// with the frame as it is. It leaves vm at the instruction to go on with.
func (r *fastRegion) enter(vm *vm, point fastPoint) bool {
	if r.off.Load() || r.maxArg > vm.args {
		return false
	}
	origin := vm.sb
	if !r.argsInStash {
		origin += vm.args
	}
	depth := int(point.depth)
	if vm.sp-origin != r.base+depth {
		return false
	}
	for _, p := range r.must {
		if vm.stack[origin+int(p)] == nil {
			return false
		}
	}
	for i := range depth {
		if p := r.base + i; point.sure.has(p) && vm.stack[origin+p] == nil {
			return false
		}
	}
	f := vm.acquireFast()
	if f == nil {
		return false
	}
	vm.stack.expand(origin + r.top + 4)
	stack := vm.stack
	if r.usesThis {
		f.set(0, stack[vm.sb])
	}
	for _, p := range r.vars {
		f.set(p, stack[origin+int(p)])
	}
	for _, p := range r.plain {
		if f.n[p].kind == fastRef && f.v[p] == nil {
			f.v[p] = _undefined
		}
	}
	for i := range depth {
		p := r.base + i
		f.set(uint8(p), stack[origin+p])
	}
	for _, arg := range r.args {
		f.set(arg.reg, stack[vm.sb+arg.arg])
	}
	for i := range r.consts {
		c := &r.consts[i]
		f.n[c.reg], f.v[c.reg] = c.num, c.ref
	}
	// The stack would keep what the loop overwrites; store puts it back.
	for _, p := range r.stored {
		stack[origin+int(p)] = nil
	}
	for _, arg := range r.storedArgs {
		stack[vm.sb+arg.arg] = nil
	}
	vm.sp = origin + r.top
	run := fastRun{vm: vm, r: r, f: f, origin: origin, sb: vm.sb, outer: vm.fastPanics}
	defer run.leave()
	run.run(int(point.op))
	run.done = true
	// A loop that is always left at once costs more than it saves.
	if run.passes < 2 {
		if r.short.Add(1) > 2000 {
			r.off.Store(true)
		}
	} else if run.passes > 8 && r.short.Load() > 0 {
		r.short.Add(-4)
	}
	if run.again != nil {
		vm.fastPanics = 0
		run.again.exec(vm)
	}
	return true
}

// fastRun is one run of a loop.
type fastRun struct {
	vm     *vm
	r      *fastRegion
	f      *fastFrame
	origin int // of the positions in vm.stack
	sb     int
	passes int
	done   bool
	outer  int
	// again is the instruction to run after leaving.
	again instruction
}

// store writes the locals the loop may have changed back to the frame.
func (run *fastRun) store() {
	stack, f := run.vm.stack, run.f
	for _, p := range run.r.stored {
		stack[run.origin+int(p)] = f.box(p)
	}
	for _, arg := range run.r.storedArgs {
		stack[run.sb+arg.arg] = f.box(arg.reg)
	}
}

// leave gives the registers back. After a panic it stores the locals first:
// the exception may be caught in this very frame. Those from the loop's own
// blocks are gone by then.
func (run *fastRun) leave() {
	vm := run.vm
	vm.fastPanics = run.outer
	if !run.done {
		run.store()
	}
	clear(run.f.v[:run.r.top+1])
	clear(run.f.v[run.r.low:])
	vm.fastDepth--
}

// forget drops the values of registers that hold a number by now, which would
// keep them from being collected for as long as the loop runs.
func (run *fastRun) forget() {
	f := run.f
	for i := range f.v {
		if f.n[i].kind != fastRef {
			f.v[i] = nil
		}
	}
}

// exit stores the whole frame and goes on at the instruction pc.
func (run *fastRun) exit(pc, depth int) {
	vm, f := run.vm, run.f
	run.store()
	at := run.origin + run.r.base
	for i := range depth {
		vm.stack[at+i] = f.box(uint8(run.r.base + i))
	}
	vm.sp = at + depth
	vm.pc = pc
}

// exec runs an instruction of the program with the operands given, on top of
// everything the loop uses, and returns its result.
func (run *fastRun) exec(pc int32, operands ...uint8) Value {
	vm := run.vm
	for _, reg := range operands {
		vm.push(run.f.box(reg))
	}
	vm.pc = int(pc)
	vm.fastPanics = len(vm.callStack) + 1
	fastUnwrap(run.r.prg.code[pc]).exec(vm)
	top := vm.stack[vm.sp-1]
	vm.sp = run.origin + run.r.top
	return top
}

// compare is the slow side of a comparison: ordered operators run the original
// instruction, equality asks the values.
func (run *fastRun) compare(op *fastOp) bool {
	f := run.f
	switch op.code {
	case fastIfSeq, fastIfNotSeq, fastSeq, fastSneq:
		return f.box(op.a).StrictEquals(f.box(op.b))
	case fastIfEq, fastIfNotEq, fastEq, fastNeq:
		equal := run.exec(op.pc, op.a, op.b) == Value(valueTrue)
		if _, differs := fastUnwrap(run.r.prg.code[op.pc]).(_op_neq); differs {
			return !equal
		}
		return equal
	}
	return run.exec(op.pc, op.a, op.b) == Value(valueTrue)
}

func (run *fastRun) interrupted(pc int32) {
	vm := run.vm
	vm.pc = int(pc)
	vm.interruptLock.Lock()
	v := &InterruptedError{iface: vm.interruptVal}
	v.stack = vm.captureStack(nil, 0)
	vm.interruptLock.Unlock()
	panic(v)
}

// fastSafe is whether an integer is one a float64 holds exactly, as valueInt
// requires.
func fastSafe(i int64) bool { return uint64(i+maxInt) <= 2*maxInt }

// fastSmall is whether the product of two integers fits an int64 with room.
func fastSmall(a, b int64) bool {
	return uint64(a+1<<31)|uint64(b+1<<31) < 1<<32
}

func fastProduct(x, y *fastNum) fastNum {
	if x.kind&y.kind == fastInt {
		a, b := int64(x.bits), int64(y.bits)
		if a != 0 && b != 0 || a|b >= 0 {
			if fastSmall(a, b) {
				if p := a * b; fastSafe(p) {
					return fastNum{uint64(p), fastInt}
				}
			} else if hi, lo := bits.Mul64(uint64(max(a, -a)), uint64(max(b, -b))); hi == 0 && lo <= maxInt {
				return fastNum{uint64(a * b), fastInt}
			}
		}
	}
	return fastFloatOf(x.float() * y.float())
}

func fastQuotient(x, y *fastNum) fastNum {
	if x.kind&y.kind == fastInt {
		a, b := int64(x.bits), int64(y.bits)
		if a > 0 && b > 0 {
			if a|b < 1<<32 {
				if q, rest := uint32(a)/uint32(b), uint32(a)%uint32(b); rest == 0 {
					return fastNum{uint64(q), fastInt}
				}
			}
		}
	}
	return fastFloatOf(x.float() / y.float())
}

func fastRemainder(x, y *fastNum) (fastNum, bool) {
	a, b := int64(x.bits), int64(y.bits)
	if x.kind&y.kind != fastInt {
		i, ok := floatToInt(x.float())
		j, ok2 := floatToInt(y.float())
		if !ok || !ok2 {
			return fastFloatOf(math.Mod(x.float(), y.float())), true
		}
		a, b = i, j
	}
	switch {
	case b == 0:
		return fastFloatOf(math.NaN()), true
	case a >= 0 && b > 0:
		if a|b < 1<<32 {
			return fastNum{uint64(uint32(a) % uint32(b)), fastInt}, true
		}
		return fastNum{uint64(a % b), fastInt}, true
	}
	rest := a % b
	if rest == 0 && a < 0 {
		return fastFloatOf(math.Copysign(0, -1)), true
	}
	return fastNum{uint64(rest), fastInt}, true
}

// fastElement reads an element of an ordinary array or a character, when that
// takes no more than looking it up.
func (f *fastFrame) element(object Value, key *fastNum, reg uint8) bool {
	i, ok := key.index()
	if !ok {
		return false
	}
	switch o := object.(type) {
	case *Object:
		switch a := o.self.(type) {
		case *arrayObject:
			if i < len(a.values) {
				v := a.values[i]
				if x, isInt := v.(valueInt); isInt {
					f.n[reg] = fastNum{uint64(x), fastInt}
					return true
				}
				if v == nil {
					return false
				}
				if _, special := v.(*valueProperty); special {
					return false
				}
				f.set(reg, v)
				return true
			}
		case *typedArrayObject:
			if i < a.length && !a.viewedArrayBuf.detached {
				f.set(reg, a.typedArray.get(a.offset+i))
				return true
			}
		}
	case asciiString:
		if i < len(o) {
			f.n[reg].kind = fastRef
			f.v[reg] = asciiChars[o[i]&0x7f]
			return true
		}
	}
	return false
}

// setElement gives an ordinary array an element, where no code of the script has a say.
func (f *fastFrame) setElement(object Value, key *fastNum, value uint8) bool {
	i, ok := key.index()
	if !ok {
		return false
	}
	o, ok := object.(*Object)
	if !ok {
		return false
	}
	a, ok := o.self.(*arrayObject)
	if !ok {
		return false
	}
	if i >= len(a.values) || a.values[i] == nil {
		return i < math.MaxUint32 && a.prototype != nil && a.prototype.isPlainArrayPrototype() && a.addNew(uint32(i), f.box(value))
	}
	if _, special := a.values[i].(*valueProperty); special {
		return false
	}
	a.values[i] = f.box(value)
	return true
}

// asciiChars are the strings of one ASCII character.
var asciiChars = func() (chars [128]Value) {
	for i := range chars {
		chars[i] = asciiString([]byte{byte(i)})
	}
	return chars
}()

func fastLength(v Value) (int, bool) {
	switch o := v.(type) {
	case asciiString:
		return len(o), true
	case unicodeString:
		return o.Length(), true
	case *Object:
		if a, ok := o.self.(*arrayObject); ok {
			return int(a.length), true
		}
	}
	return 0, false
}

func (vm *vm) fastStash(ref int32) *stash {
	s := vm.stash
	for level := uint32(ref) >> 24; level > 0; level-- {
		s = s.outer
	}
	return s
}

func (run *fastRun) run(pc int) {
	vm, r, f := run.vm, run.r, run.f
	ops, n, v := r.ops, &f.n, &f.v
	for {
		op := &ops[pc]
		pc++
		switch op.code {
		case fastMove:
			n[op.c] = n[op.a]
			if n[op.a].kind == fastRef {
				v[op.c] = v[op.a]
			}

		case fastCheck:
			if n[op.a].kind == fastRef && v[op.a] == nil {
				vm.pc = int(op.pc)
				vm.fastPanics = len(vm.callStack) + 1
				vm.throw(errAccessBeforeInit)
			}

		case fastClear:
			for reg := op.a; reg < op.b; reg++ {
				n[reg].kind, v[reg] = fastRef, nil
			}

		case fastAdd:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				if s := int64(x.bits) + int64(y.bits); fastSafe(s) {
					n[op.c] = fastNum{uint64(s), fastInt}
				} else {
					n[op.c] = fastFloatOf(float64(s))
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastFloatOf(x.float() + y.float())
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastSub:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				if s := int64(x.bits) - int64(y.bits); fastSafe(s) {
					n[op.c] = fastNum{uint64(s), fastInt}
				} else {
					n[op.c] = fastFloatOf(float64(s))
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastFloatOf(x.float() - y.float())
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastMul:
			x, y := &n[op.a], &n[op.b]
			if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastProduct(x, y)
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastDiv:
			x, y := &n[op.a], &n[op.b]
			if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastQuotient(x, y)
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastMod:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt && x.bits>>32 == 0 && y.bits>>32 == 0 && y.bits != 0 {
				n[op.c] = fastNum{uint64(uint32(x.bits) % uint32(y.bits)), fastInt}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c], _ = fastRemainder(x, y)
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastAnd:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				n[op.c] = fastIntOf(int64(int32(x.bits) & int32(y.bits)))
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastOr:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				n[op.c] = fastIntOf(int64(int32(x.bits) | int32(y.bits)))
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastXor:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				n[op.c] = fastIntOf(int64(int32(x.bits) ^ int32(y.bits)))
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastShl:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				n[op.c] = fastIntOf(int64(int32(x.bits) << (uint32(y.bits) & 31)))
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastSar:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				n[op.c] = fastIntOf(int64(int32(x.bits) >> (uint32(y.bits) & 31)))
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastShr:
			x, y := &n[op.a], &n[op.b]
			if x.kind&y.kind == fastInt {
				n[op.c] = fastIntOf(int64(uint32(x.bits) >> (uint32(y.bits) & 31)))
			} else {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastInc:
			if x := &n[op.a]; x.kind == fastInt && x.bits != maxInt {
				n[op.c] = fastNum{x.bits + 1, fastInt}
			} else if x.kind == fastInt || x.kind == fastFloat {
				n[op.c] = fastFloatOf(x.float() + 1)
			} else {
				f.set(op.c, run.exec(op.pc, op.a))
			}

		case fastDec:
			if x := &n[op.a]; x.kind == fastInt && int64(x.bits) != -maxInt {
				n[op.c] = fastNum{x.bits - 1, fastInt}
			} else if x.kind == fastInt || x.kind == fastFloat {
				n[op.c] = fastFloatOf(x.float() - 1)
			} else {
				f.set(op.c, run.exec(op.pc, op.a))
			}

		case fastNeg:
			if x := &n[op.a]; x.kind == fastInt && x.bits != 0 {
				n[op.c] = fastNum{-x.bits, fastInt}
			} else if x.kind == fastInt || x.kind == fastFloat {
				n[op.c] = fastFloatOf(-x.float())
			} else {
				f.set(op.c, run.exec(op.pc, op.a))
			}

		case fastNot:
			n[op.c] = fastBoolOf(!f.truthy(op.a))

		case fastNumber:
			if n[op.a].kind&(fastInt|fastFloat) != 0 {
				n[op.c] = n[op.a]
			} else {
				f.set(op.c, run.exec(op.pc, op.a))
			}

		case fastLt:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				n[op.c] = fastBoolOf(int64(x.bits) < int64(y.bits))
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastBoolOf(x.float() < y.float())
			} else {
				n[op.c] = fastBoolOf(run.compare(op))
			}

		case fastLte:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				n[op.c] = fastBoolOf(int64(x.bits) <= int64(y.bits))
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastBoolOf(x.float() <= y.float())
			} else {
				n[op.c] = fastBoolOf(run.compare(op))
			}

		case fastGt:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				n[op.c] = fastBoolOf(int64(x.bits) > int64(y.bits))
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastBoolOf(x.float() > y.float())
			} else {
				n[op.c] = fastBoolOf(run.compare(op))
			}

		case fastGte:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				n[op.c] = fastBoolOf(int64(x.bits) >= int64(y.bits))
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastBoolOf(x.float() >= y.float())
			} else {
				n[op.c] = fastBoolOf(run.compare(op))
			}

		case fastSeq, fastEq:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind&(fastInt|fastBool) != 0 {
				n[op.c] = fastBoolOf(x.bits == y.bits)
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastBoolOf(x.float() == y.float())
			} else {
				n[op.c] = fastBoolOf(run.compare(op))
			}

		case fastSneq, fastNeq:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind&(fastInt|fastBool) != 0 {
				n[op.c] = fastBoolOf(x.bits != y.bits)
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				n[op.c] = fastBoolOf(x.float() != y.float())
			} else {
				n[op.c] = fastBoolOf(!run.compare(op))
			}

		case fastJump_:
			if int(op.t) < pc {
				run.passes++
				if atomic.LoadUint32(&vm.interrupted) != 0 {
					run.interrupted(op.pc)
				}
			}
			pc = int(op.t)

		case fastTrue:
			if f.truthy(op.a) {
				goto jump
			}

		case fastFalse:
			if !f.truthy(op.a) {
				goto jump
			}

		case fastIfLt:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) < int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if x.float() < y.float() {
					goto jump
				}
			} else if run.compare(op) {
				goto jump
			}

		case fastIfNotLt:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) >= int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if !(x.float() < y.float()) {
					goto jump
				}
			} else if !run.compare(op) {
				goto jump
			}

		case fastIfLte:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) <= int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if x.float() <= y.float() {
					goto jump
				}
			} else if run.compare(op) {
				goto jump
			}

		case fastIfNotLte:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) > int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if !(x.float() <= y.float()) {
					goto jump
				}
			} else if !run.compare(op) {
				goto jump
			}

		case fastIfGt:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) > int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if x.float() > y.float() {
					goto jump
				}
			} else if run.compare(op) {
				goto jump
			}

		case fastIfNotGt:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) <= int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if !(x.float() > y.float()) {
					goto jump
				}
			} else if !run.compare(op) {
				goto jump
			}

		case fastIfGte:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) >= int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if x.float() >= y.float() {
					goto jump
				}
			} else if run.compare(op) {
				goto jump
			}

		case fastIfNotGte:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind == fastInt {
				if int64(x.bits) < int64(y.bits) {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if !(x.float() >= y.float()) {
					goto jump
				}
			} else if !run.compare(op) {
				goto jump
			}

		case fastIfSeq, fastIfEq:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind&(fastInt|fastBool) != 0 {
				if x.bits == y.bits {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if x.float() == y.float() {
					goto jump
				}
			} else if run.compare(op) {
				goto jump
			}

		case fastIfNotSeq, fastIfNotEq:
			if x, y := &n[op.a], &n[op.b]; x.kind&y.kind&(fastInt|fastBool) != 0 {
				if x.bits != y.bits {
					goto jump
				}
			} else if (x.kind|y.kind)&^(fastInt|fastFloat) == 0 {
				if x.float() != y.float() {
					goto jump
				}
			} else if !run.compare(op) {
				goto jump
			}

		case fastGet:
			if n[op.a].kind != fastRef || !f.element(v[op.a], &n[op.b], op.c) {
				f.set(op.c, run.exec(op.pc, op.a, op.b))
			}

		case fastSet:
			if n[op.a].kind != fastRef || !f.setElement(v[op.a], &n[op.b], op.c) {
				run.exec(op.pc, op.a, op.b, op.c)
			}

		case fastProp:
			if n[op.a].kind == fastRef {
				if op.t < 0 {
					if length, ok := fastLength(v[op.a]); ok {
						n[op.c] = fastIntOf(int64(length))
						continue
					}
				} else if object, ok := v[op.a].(*Object); ok {
					vm.pc = int(op.pc)
					f.set(op.c, nilSafe(object.self.getStr(r.names[op.t], object)))
					continue
				}
			}
			f.set(op.c, run.exec(op.pc, op.a))

		case fastSetProp:
			run.exec(op.pc, op.a, op.b)

		case fastStashGet:
			f.set(op.c, nilSafe(vm.fastStash(op.t).values[op.t&0xFFFFFF]))

		case fastStashGetLex:
			value := vm.fastStash(op.t).values[op.t&0xFFFFFF]
			if value == nil {
				vm.pc = int(op.pc)
				vm.fastPanics = len(vm.callStack) + 1
				vm.throw(errAccessBeforeInit)
			}
			f.set(op.c, value)

		case fastStashSet, fastStashSetLex:
			run.exec(op.pc, op.a)

		case fastInstr:
			run.instr(op)

		case fastInstrJump:
			if run.instrJump(op) {
				goto jump
			}

		case fastCall:
			if !run.call(op) {
				return
			}

		case fastExit:
			run.exit(int(op.t), int(op.a))
			return

		case fastExitRun:
			run.exit(int(op.t), int(op.a))
			run.again = fastUnwrap(r.prg.code[op.t])
			return
		}
		continue

	jump:
		if int(op.t) < pc {
			run.passes++
			if run.passes&0xFFF == 0 {
				run.forget()
			}
			if atomic.LoadUint32(&vm.interrupted) != 0 {
				run.interrupted(op.pc)
			}
		}
		pc = int(op.t)
	}
}

// instr runs an instruction that takes op.a operands and leaves op.b, with
// op.t below them.
func (run *fastRun) instr(op *fastOp) {
	vm, f := run.vm, run.f
	ins := fastUnwrap(run.r.prg.code[op.pc])
	switch op.c {
	case 1:
		block := ins.(*enterBlock)
		vm.newStash()
		vm.stash.values = make([]Value, block.stashSize)
		if len(block.names) > 0 {
			vm.stash.names = block.names
		}
		return
	case 2:
		vm.stash = vm.stash.outer
		return
	}
	first := uint8(run.r.base + int(op.t))
	for i := range op.a {
		vm.push(f.box(first + i))
	}
	vm.pc = int(op.pc)
	vm.fastPanics = len(vm.callStack) + 1
	ins.exec(vm)
	at := vm.sp - int(op.b)
	for i := range op.b {
		f.set(first+i, vm.stack[at+int(i)])
	}
	vm.sp = run.origin + run.r.top
}

// instrJump runs a jump that looks at op.a operands, the last of op.b, and
// returns whether it jumped.
func (run *fastRun) instrJump(op *fastOp) bool {
	vm, f := run.vm, run.f
	first := uint8(run.r.base + int(op.b) - int(op.a))
	for i := range op.a {
		vm.push(f.box(first + i))
	}
	vm.pc = int(op.pc)
	vm.fastPanics = len(vm.callStack) + 1
	fastUnwrap(run.r.prg.code[op.pc]).exec(vm)
	at := run.origin + run.r.top
	for i := at; i < vm.sp; i++ {
		f.set(first+uint8(i-at), vm.stack[i])
	}
	vm.sp = at
	return vm.pc != int(op.pc)+1
}

// call makes a call and returns whether the loop goes on: a JavaScript
// function runs in the interpreter, which comes back at the instruction after.
func (run *fastRun) call(op *fastOp) bool {
	vm, f, r := run.vm, run.f, run.r
	this := op.c
	callee := this + 1
	if f.n[callee].kind == fastRef {
		if o, ok := f.v[callee].(*Object); ok {
			if native, ok := o.self.(*nativeFuncObject); ok {
				if native.fast != fastNone && run.known(native.fast, this, op.a, op.pc) {
					return true
				}
				for i := range int(op.a) + 2 {
					vm.push(f.box(this + uint8(i)))
				}
				vm.pc = int(op.pc)
				vm.fastPanics = len(vm.callStack) + 1
				native.vmCall(vm, int(op.a))
				f.set(this, vm.stack[vm.sp-1])
				vm.sp = run.origin + r.top
				return true
			}
		}
	}
	run.exit(int(op.pc), int(op.t)+int(op.a)+2)
	run.again = fastUnwrap(r.prg.code[op.pc])
	return false
}

// The native functions a loop computes without a call.
const (
	fastNone uint8 = iota
	fastMathFloor
	fastMathCeil
	fastMathTrunc
	fastMathRound
	fastMathAbs
	fastMathSqrt
	fastMathMin
	fastMathMax
	fastMathImul
	fastCharCodeAt
	fastPush
)

// known computes a call to one of them, if the arguments are plain numbers.
func (run *fastRun) known(which uint8, this, args uint8, pc int32) bool {
	f := run.f
	run.vm.pc = int(pc)
	n := &f.n
	first := this + 2
	switch which {
	case fastCharCodeAt:
		if args != 1 || n[this].kind != fastRef {
			return false
		}
		text, ok := f.v[this].(asciiString)
		if !ok {
			return false
		}
		i, ok := n[first].index()
		if !ok || i >= len(text) {
			return false
		}
		n[this] = fastIntOf(int64(text[i]))
		return true
	case fastPush:
		if args != 1 || n[this].kind != fastRef {
			return false
		}
		o, ok := f.v[this].(*Object)
		if !ok {
			return false
		}
		a, ok := o.self.(*arrayObject)
		if !ok || !a.lengthProp.writable || a.length >= 1<<30 {
			return false
		}
		length := a.length + 1
		if a.prototype != nil && a.prototype.isPlainArrayPrototype() && a.addNew(a.length, f.box(first)) {
			n[this] = fastIntOf(int64(length))
			return true
		}
		a._setOwnIdx(a.length, f.box(first), true)
		if a.length != length {
			// A setter on the prototype took the element; push sets length all the same.
			o.self.setOwnStr("length", intToValue(int64(length)), true)
		}
		n[this] = fastIntOf(int64(length))
		return true
	case fastMathMin, fastMathMax:
		if args != 2 || (n[first].kind|n[first+1].kind)&^(fastInt|fastFloat) != 0 {
			return false
		}
		x, y := &n[first], &n[first+1]
		if x.kind&y.kind == fastInt {
			if (int64(x.bits) < int64(y.bits)) == (which == fastMathMin) {
				n[this] = *x
			} else {
				n[this] = *y
			}
			return true
		}
		// math.Min and Max prefer an infinity to NaN.
		a, b := x.float(), y.float()
		switch {
		case a != a || b != b:
			n[this] = fastFloatOf(math.NaN())
		case which == fastMathMin:
			n[this] = fastFloatOf(math.Min(a, b))
		default:
			n[this] = fastFloatOf(math.Max(a, b))
		}
		return true
	case fastMathImul:
		if args != 2 || n[first].kind&n[first+1].kind != fastInt {
			return false
		}
		n[this] = fastIntOf(int64(int32(n[first].bits) * int32(n[first+1].bits)))
		return true
	}
	if args != 1 {
		return false
	}
	x := n[first]
	switch x.kind {
	case fastInt:
		i := int64(x.bits)
		switch which {
		case fastMathFloor, fastMathCeil, fastMathTrunc, fastMathRound:
			n[this] = x
			return true
		case fastMathAbs:
			n[this] = fastIntOf(max(i, -i))
			return true
		case fastMathSqrt:
			n[this] = fastFloatOf(math.Sqrt(float64(i)))
			return true
		}
	case fastFloat:
		value := x.float()
		switch which {
		case fastMathFloor:
			value = math.Floor(value)
		case fastMathCeil:
			value = math.Ceil(value)
		case fastMathTrunc:
			value = math.Trunc(value)
		case fastMathAbs:
			value = math.Abs(value)
		case fastMathSqrt:
			value = math.Sqrt(value)
		default:
			return false
		}
		if i, ok := floatToInt(value); ok {
			n[this] = fastNum{uint64(i), fastInt}
		} else {
			n[this] = fastFloatOf(value)
		}
		return true
	}
	return false
}

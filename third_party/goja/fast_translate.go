package goja

import "github.com/dop251/goja/unistring"

// fast_translate.go turns the instructions of a loop into fastOps.
//
// Two passes. flow follows the instructions from the loop's head and notes,
// for each it can reach, how many operands lie on the stack and which locals
// are certainly initialised. emit then goes through them in order, keeping for
// each operand the register its value is in. A local or a constant that is
// pushed costs nothing: the operand is that register until something needs it
// in its own place, a jump for one.

// fastPlain lists, for the instructions a translated loop runs as they are,
// how many operands they take and leave. An instruction belongs here only if
// it touches nothing of the frame but those operands, goes on at the next one
// and, when it fails, does so before it changed the frame.
func fastPlain(ins instruction) (pop, push int, ok bool) {
	switch ins := ins.(type) {
	case loadVal, _loadUndef, _loadResult, _loadGlobalObject, _loadCallee,
		_newObject, newArray, *newRegexp, loadDynamic, _enumGet,
		*newFunc, *newArrowFunc, *newAsyncFunc, *newAsyncArrowFunc, *newGeneratorFunc:
		return 0, 1, true
	case _clearResult, copyStash, _enumPop, _enumPopClose:
		return 0, 0, true
	case loadDynamicCallee:
		return 0, 2, true
	case _saveResult, _pop, _iterateP, _enumerate:
		return 1, 0, true
	case _exp, _op_instanceof, _op_in, _getKey, _pushArrayItem, _pushArraySpread, _copySpread:
		return 2, 1, true
	case putProp:
		return 2, 1, true
	case _bnot, _plus, _typeof, _toPropertyKey, _toString:
		return 1, 1, true
	case getPropCallee:
		return 1, 2, true
	case _getElemCallee:
		return 2, 2, true
	case concatStrings:
		return int(ins), 1, true
	}
	return 0, 0, false
}

// fastBinaryOf returns the operation for an instruction with two operands and
// one result.
func fastBinaryOf(ins instruction) (code uint8, ok bool) {
	switch ins.(type) {
	case _add:
		return fastAdd, true
	case _sub:
		return fastSub, true
	case _mul:
		return fastMul, true
	case _div:
		return fastDiv, true
	case _mod:
		return fastMod, true
	case _and:
		return fastAnd, true
	case _or:
		return fastOr, true
	case _xor:
		return fastXor, true
	case _sal:
		return fastShl, true
	case _sar:
		return fastSar, true
	case _shr:
		return fastShr, true
	case _op_lt:
		return fastLt, true
	case _op_lte:
		return fastLte, true
	case _op_gt:
		return fastGt, true
	case _op_gte:
		return fastGte, true
	case _op_strict_eq:
		return fastSeq, true
	case _op_strict_neq:
		return fastSneq, true
	case _op_eq:
		return fastEq, true
	case _op_neq:
		return fastNeq, true
	}
	return 0, false
}

// fastBranches are the jumps a comparison and the jump after it become: to
// jump when it holds, and when it does not.
var fastBranches = map[uint8][2]uint8{
	fastLt:   {fastIfLt, fastIfNotLt},
	fastLte:  {fastIfLte, fastIfNotLte},
	fastGt:   {fastIfGt, fastIfNotGt},
	fastGte:  {fastIfGte, fastIfNotGte},
	fastSeq:  {fastIfSeq, fastIfNotSeq},
	fastSneq: {fastIfNotSeq, fastIfSeq},
	fastEq:   {fastIfEq, fastIfNotEq},
	fastNeq:  {fastIfNotEq, fastIfEq},
}

// fastJumpEffect gives, for a jump that looks at the top operand, how the
// depth changes when it jumps and when it does not.
func fastJumpEffect(ins instruction) (pop, jumped, stayed int, ok bool) {
	switch ins.(type) {
	case iterNext, enumNext:
		return 0, 0, 0, true
	case jcoalesc, jdef:
		return 1, 0, -1, true
	case jcoalescP, jdefP:
		return 1, -1, -1, true
	case jopt:
		return 1, 0, 0, true
	case joptc:
		return 2, -1, 0, true
	}
	return 0, 0, 0, false
}

// fastSetElem is how many operands an assignment to an element leaves, for the
// kinds that keep nothing else on the stack.
func fastSetElem(ins instruction) (push int, ok bool) {
	switch ins.(type) {
	case _setElem, _setElemStrict:
		return 1, true
	case _setElemP, _setElemStrictP:
		return 0, true
	}
	return 0, false
}

func fastSetPropOf(ins instruction) (name unistring.String, push int, ok bool) {
	switch p := ins.(type) {
	case setProp:
		return unistring.String(p), 1, true
	case setPropStrict:
		return unistring.String(p), 1, true
	case setPropP:
		return unistring.String(p), 0, true
	case setPropStrictP:
		return unistring.String(p), 0, true
	}
	return "", 0, false
}

// A local, as a loadStack or storeStack instruction names it.
type fastLocal struct {
	index int
	// stash is set when the arguments are in the stash, so that positions
	// count from vm.sb. anchored is false for "this", which is at vm.sb
	// either way.
	stash, anchored   bool
	load, store, init bool
	checked, keep     bool
}

func fastLocalOf(ins instruction) (l fastLocal, ok bool) {
	switch i := ins.(type) {
	case loadStack:
		return fastLocal{index: int(i), load: true, anchored: i != 0}, i >= 0
	case loadStack1:
		return fastLocal{index: int(i), load: true, stash: true, anchored: i != 0}, i >= 0
	case loadStackLex:
		return fastLocal{index: int(i), load: true, checked: i > 0, anchored: i != 0}, true
	case loadStack1Lex:
		return fastLocal{index: int(i), load: true, checked: true, stash: true, anchored: true}, i > 0
	case storeStack:
		return fastLocal{index: int(i), store: true, keep: true, anchored: true}, i > 0
	case storeStackP:
		return fastLocal{index: int(i), store: true, anchored: true}, i > 0
	case storeStack1:
		return fastLocal{index: int(i), store: true, keep: true, stash: true, anchored: true}, i > 0
	case storeStack1P:
		return fastLocal{index: int(i), store: true, stash: true, anchored: true}, i > 0
	case storeStackLex:
		return fastLocal{index: int(i), store: true, keep: true, checked: true, anchored: true}, i != 0
	case storeStackLexP:
		return fastLocal{index: int(i), store: true, checked: true, anchored: true}, i != 0
	case storeStack1Lex:
		return fastLocal{index: int(i), store: true, keep: true, checked: true, stash: true, anchored: true}, i > 0
	case storeStack1LexP:
		return fastLocal{index: int(i), store: true, checked: true, stash: true, anchored: true}, i > 0
	case initStack:
		return fastLocal{index: int(i), store: true, init: true, keep: true, anchored: true}, i != 0
	case initStackP:
		return fastLocal{index: int(i), store: true, init: true, anchored: true}, i != 0
	case initStack1:
		return fastLocal{index: int(i), store: true, init: true, keep: true, stash: true, anchored: true}, i > 0
	case initStack1P:
		return fastLocal{index: int(i), store: true, init: true, stash: true, anchored: true}, i > 0
	}
	return fastLocal{}, false
}

type fastTranslator struct {
	prg        *Program
	head, last int
	region     *fastRegion

	// depth is the number of operands at each instruction, or -1 where the
	// flow does not lead. sure are the positions initialised there.
	depth  []int
	sure   []fastBits
	leader []bool

	// stack holds the register of each operand.
	stack []uint8
	// retarget is whether the last operation is one whose result may go
	// straight to a local.
	retarget bool

	opAt   map[int]int32 // the operation an instruction that is jumped to begins with
	fixups []fastFixup
	exits  map[int]int32

	vars, must, stored fastBits
	argRegs            map[int]uint8
	argStored          map[int]bool
	consts             map[fastNum]uint8
	next               int // the next register from the top
	failed             bool
}

type fastFixup struct {
	op     int
	target int // the instruction
}

// translateLoop translates a loop whose head is about to run in vm, or
// returns nil.
func translateLoop(loop *fastLoop, vm *vm) *fastRegion {
	prg := loop.prg
	argsInStash, mixed := false, false
	anchored := false
	for pc := loop.head; pc <= loop.last; pc++ {
		if l, ok := fastLocalOf(fastUnwrap(prg.code[pc])); ok && l.anchored {
			if anchored && l.stash != argsInStash {
				mixed = true
			}
			anchored, argsInStash = true, l.stash
		}
	}
	if mixed {
		return nil
	}
	base := vm.sp - vm.sb
	if !argsInStash {
		base -= vm.args
	}
	if base < 1 || base > 200 || vm.sb < 0 {
		return nil
	}
	size := loop.last - loop.head + 1
	t := &fastTranslator{
		prg: prg, head: loop.head, last: loop.last,
		region: &fastRegion{prg: prg, base: base, argsInStash: argsInStash, points: map[int]fastPoint{}},
		depth:  make([]int, size), sure: make([]fastBits, size), leader: make([]bool, size),
		opAt: map[int]int32{}, exits: map[int]int32{},
		argRegs: map[int]uint8{}, argStored: map[int]bool{}, consts: map[fastNum]uint8{}, next: fastMaxRegs - 1,
	}
	if !t.flow() || !t.emit() {
		return nil
	}
	return t.finish()
}

func (t *fastTranslator) inside(pc int) bool { return pc >= t.head && pc <= t.last }

func (t *fastTranslator) ins(pc int) instruction { return fastUnwrap(t.prg.code[pc]) }

// flow fills in depth, sure and leader.
func (t *fastTranslator) flow() bool {
	for i := range t.depth {
		t.depth[i] = -1
	}
	var work []int
	reach := func(pc, depth int, sure fastBits) bool {
		if !t.inside(pc) {
			return true
		}
		i := pc - t.head
		if t.depth[i] < 0 {
			t.depth[i], t.sure[i] = depth, sure
			work = append(work, pc)
			return true
		}
		if t.depth[i] != depth {
			return false
		}
		if t.sure[i].intersect(sure) {
			work = append(work, pc)
		}
		return true
	}
	var start fastBits
	for p := range t.region.base {
		start.add(p)
	}
	t.depth[0], t.sure[0], t.leader[0] = 0, start, true
	work = append(work, t.head)
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		depth, sure := t.depth[pc-t.head], t.sure[pc-t.head]
		if t.region.base+depth > 220 {
			return false
		}
		ins := t.ins(pc)
		if target, ok := fastJump(ins, pc); ok && t.inside(target) {
			t.leader[target-t.head] = true
		}
		next := func(change int) bool {
			if _, block := ins.(*enterBlock); !block {
				for i := range change {
					sure.add(t.region.base + depth + i)
				}
			}
			return depth+change >= 0 && reach(pc+1, depth+change, sure)
		}
		ok := true
		if l, is := fastLocalOf(ins); is {
			switch {
			case l.load:
				ok = next(1)
			default:
				if l.init && l.index > 0 {
					sure.add(l.index)
				}
				if l.keep {
					ok = depth >= 1 && next(0)
				} else {
					ok = next(-1)
				}
			}
		} else if _, is := fastBinaryOf(ins); is {
			ok = next(-1)
		} else if pop, push, is := fastPlain(ins); is {
			ok = depth >= pop && next(push-pop)
		} else if push, is := fastSetElem(ins); is {
			ok = next(push - 3)
		} else if _, push, is := fastSetPropOf(ins); is {
			ok = next(push - 2)
		} else if pop, jumped, stayed, is := fastJumpEffect(ins); is {
			target, _ := fastJump(ins, pc)
			ok = depth >= pop && reach(target, depth+jumped, sure) && next(stayed)
		} else {
			switch ins := ins.(type) {
			case jump:
				ok = reach(pc+int(ins), depth, sure)
			case jneP:
				ok = next(-1) && reach(pc+int(ins), depth-1, sure)
			case jeqP:
				ok = next(-1) && reach(pc+int(ins), depth-1, sure)
			case jne:
				ok = next(-1) && reach(pc+int(ins), depth, sure)
			case jeq:
				ok = next(-1) && reach(pc+int(ins), depth, sure)
			case _inc, _dec, _neg, _not, _toNumber, getProp:
				ok = depth >= 1 && next(0)
			case _getElem:
				ok = next(-1)
			case _dup:
				ok = depth >= 1 && next(1)
			case dupN:
				ok = depth > int(ins) && next(1)
			case dupLast:
				ok = depth >= int(ins) && next(int(ins))
			case rdupN:
				ok = depth > int(ins) && next(0)
			case loadStash, loadStashLex:
				ok = next(1)
			case storeStash, storeStashLex, initStash:
				ok = depth >= 1 && next(0)
			case storeStashP, storeStashLexP, initStashP:
				ok = next(-1)
			case *enterBlock:
				for i := range int(ins.stackSize) {
					if at := t.region.base + depth + i; at < fastMaxRegs {
						sure.del(at)
					}
				}
				ok = next(int(ins.stackSize))
			case *leaveBlock:
				ok = next(-int(ins.stackSize))
			case call:
				if ok = next(-int(ins) - 1); ok && t.inside(pc+1) {
					t.leader[pc+1-t.head] = true
				}
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func (t *fastTranslator) at(operand int) uint8 { return uint8(t.region.base + operand) }

func (t *fastTranslator) add(code, a, b, c uint8, pc int) int {
	t.region.ops = append(t.region.ops, fastOp{code: code, a: a, b: b, c: c, pc: int32(pc)})
	t.retarget = false
	return len(t.region.ops) - 1
}

// push notes a result that was written to the operand's own register.
func (t *fastTranslator) push(reg uint8) {
	t.stack = append(t.stack, reg)
	if top := t.region.base + len(t.stack); top > t.region.top {
		t.region.top = top
	}
}

func (t *fastTranslator) pop() uint8 {
	reg := t.stack[len(t.stack)-1]
	t.stack = t.stack[:len(t.stack)-1]
	return reg
}

// settle puts the operands from index from on into their own registers.
func (t *fastTranslator) settle(from, pc int) {
	for i := from; i < len(t.stack); i++ {
		if own := t.at(i); t.stack[i] != own {
			t.add(fastMove, t.stack[i], 0, own, pc)
			t.stack[i] = own
		}
	}
}

// detach moves operands that stand for a register about to be written.
func (t *fastTranslator) detach(reg uint8, pc int) {
	for i := range t.stack {
		if own := t.at(i); t.stack[i] == reg && own != reg {
			t.add(fastMove, reg, 0, own, pc)
			t.stack[i] = own
		}
	}
}

func (t *fastTranslator) aliased(reg uint8) bool {
	for i := range t.stack {
		if t.stack[i] == reg && t.at(i) != reg {
			return true
		}
	}
	return false
}

func (t *fastTranslator) register() uint8 {
	if t.next < 230 {
		t.failed = true
		return fastMaxRegs - 1
	}
	t.next--
	return uint8(t.next + 1)
}

// constant returns the register a constant is in.
func (t *fastTranslator) constant(v Value) uint8 {
	num, ref := fastSplit(v)
	if num.kind != fastRef {
		if reg, ok := t.consts[num]; ok {
			return reg
		}
	} else {
		for _, c := range t.region.consts {
			if c.num.kind == fastRef && ref != nil && c.ref.StrictEquals(ref) {
				return c.reg
			}
		}
	}
	// A loop with more constants than registers for them loads the rest.
	if t.next < 238 {
		return 0
	}
	reg := t.register()
	if num.kind != fastRef {
		t.consts[num] = reg
	}
	t.region.consts = append(t.region.consts, fastConst{reg: reg, num: num, ref: ref})
	return reg
}

// local returns the register of a local that is not "this".
func (t *fastTranslator) local(index, pc int) uint8 {
	if index > 0 {
		operand := index - t.region.base
		switch {
		case operand < 0:
			t.vars.add(index)
		case operand >= len(t.stack):
			t.failed = true
		case t.stack[operand] != uint8(index):
			// What a switch looks at is pushed and then read as a local.
			t.add(fastMove, t.stack[operand], 0, uint8(index), pc)
			t.stack[operand] = uint8(index)
		}
		return uint8(index)
	}
	arg := -index
	reg, ok := t.argRegs[arg]
	if !ok {
		reg = t.register()
		t.argRegs[arg] = reg
		t.region.args = append(t.region.args, fastArg{arg: arg, reg: reg})
		t.region.maxArg = max(t.region.maxArg, arg)
	}
	return reg
}

func (t *fastTranslator) jumpTo(op, target int) {
	t.fixups = append(t.fixups, fastFixup{op: op, target: target})
}

// next is the instruction after pc if nothing else leads there.
func (t *fastTranslator) follows(pc int) instruction {
	if !t.inside(pc+1) || t.leader[pc+1-t.head] || t.depth[pc+1-t.head] < 0 {
		return nil
	}
	return t.ins(pc + 1)
}

// branchAfter fuses a condition with the jump that follows it: it returns the
// jump's target and whether it jumps when the condition holds.
func (t *fastTranslator) branchAfter(pc int) (target, last int, holds, ok bool) {
	holds = true
	next := t.follows(pc)
	if _, not := next.(_not); not {
		pc, holds = pc+1, false
		next = t.follows(pc)
	}
	switch j := next.(type) {
	case jneP:
		return pc + 1 + int(j), pc + 1, !holds, true
	case jeqP:
		return pc + 1 + int(j), pc + 1, holds, true
	}
	return 0, 0, false, false
}

func (t *fastTranslator) leave(code uint8, pc int) {
	t.settle(0, pc)
	op := t.add(code, uint8(len(t.stack)), 0, 0, pc)
	t.region.ops[op].t = int32(pc)
}

func (t *fastTranslator) emit() bool {
	dead := true
	useful := 0
	for pc := t.head; pc <= t.last && !t.failed; pc++ {
		i := pc - t.head
		if t.depth[i] < 0 {
			dead = true
			continue
		}
		if t.leader[i] {
			if !dead {
				t.settle(0, pc)
				if len(t.stack) != t.depth[i] {
					return false
				}
			}
			t.stack = t.stack[:0]
			for operand := range t.depth[i] {
				t.push(t.at(operand))
			}
			t.opAt[pc] = int32(len(t.region.ops))
			t.retarget = false
			dead = false
		} else if dead {
			// Reached only by falling out of an instruction that left.
			return false
		}
		if len(t.stack) != t.depth[i] {
			return false
		}
		ins := t.ins(pc)
		if l, ok := fastLocalOf(ins); ok {
			t.emitLocal(l, pc, t.sure[i])
			continue
		}
		if code, ok := fastBinaryOf(ins); ok {
			b, a := t.pop(), t.pop()
			if branches, compares := fastBranches[code]; compares {
				if target, last, holds, ok := t.branchAfter(pc); ok {
					t.settle(0, pc)
					code = branches[1]
					if holds {
						code = branches[0]
					}
					t.jumpTo(t.add(code, a, b, 0, pc), target)
					pc = last
					useful++
					continue
				}
			}
			own := t.at(len(t.stack))
			t.add(code, a, b, own, pc)
			t.push(own)
			t.retarget = true
			useful++
			continue
		}
		if push, ok := fastSetElem(ins); ok {
			value, key, object := t.pop(), t.pop(), t.pop()
			t.add(fastSet, object, key, value, pc)
			t.keepValue(push, value, pc)
			useful++
			continue
		}
		if name, push, ok := fastSetPropOf(ins); ok {
			value, object := t.pop(), t.pop()
			op := t.add(fastSetProp, object, value, 0, pc)
			t.region.ops[op].t = t.name(name)
			t.keepValue(push, value, pc)
			continue
		}
		if pop, jumped, stayed, ok := fastJumpEffect(ins); ok {
			_, _ = jumped, stayed
			t.settle(0, pc)
			op := t.add(fastInstrJump, uint8(pop), uint8(len(t.stack)), 0, pc)
			target, _ := fastJump(ins, pc)
			t.jumpTo(op, target)
			// What it left is where it would be for the instruction after.
			if t.inside(pc + 1) {
				t.leader[pc+1-t.head] = true
				dead = true
				t.stack = t.stack[:0]
				continue
			}
			return false
		}
		switch ins := ins.(type) {
		case jump:
			if int(ins) != 1 {
				t.settle(0, pc)
				t.jumpTo(t.add(fastJump_, 0, 0, 0, pc), pc+int(ins))
				dead = true
			}
		case jneP, jeqP:
			target, _ := fastJump(ins, pc)
			a := t.pop()
			t.settle(0, pc)
			code := fastFalse
			if _, truthy := ins.(jeqP); truthy {
				code = fastTrue
			}
			t.jumpTo(t.add(code, a, 0, 0, pc), target)
		case jne, jeq:
			target, _ := fastJump(ins, pc)
			t.settle(0, pc)
			code := fastFalse
			if _, truthy := ins.(jeq); truthy {
				code = fastTrue
			}
			t.jumpTo(t.add(code, t.at(len(t.stack)-1), 0, 0, pc), target)
			t.pop()
		case _inc, _dec, _neg, _toNumber:
			a := t.pop()
			own := t.at(len(t.stack))
			code := fastInc
			switch ins.(type) {
			case _dec:
				code = fastDec
			case _neg:
				code = fastNeg
			case _toNumber:
				code = fastNumber
			}
			t.add(code, a, 0, own, pc)
			t.push(own)
			t.retarget = true
		case _not:
			a := t.pop()
			switch j := t.follows(pc).(type) {
			case jneP:
				t.settle(0, pc)
				t.jumpTo(t.add(fastTrue, a, 0, 0, pc), pc+1+int(j))
				pc++
				continue
			case jeqP:
				t.settle(0, pc)
				t.jumpTo(t.add(fastFalse, a, 0, 0, pc), pc+1+int(j))
				pc++
				continue
			}
			own := t.at(len(t.stack))
			t.add(fastNot, a, 0, own, pc)
			t.push(own)
			t.retarget = true
		case getProp:
			a := t.pop()
			own := t.at(len(t.stack))
			op := t.add(fastProp, a, 0, own, pc)
			if ins == "length" {
				t.region.ops[op].t = -1
			} else {
				t.region.ops[op].t = t.name(unistring.String(ins))
			}
			t.push(own)
			t.retarget = true
		case _getElem:
			b, a := t.pop(), t.pop()
			own := t.at(len(t.stack))
			t.add(fastGet, a, b, own, pc)
			t.push(own)
			t.retarget = true
			useful++
		case _pop:
			t.pop()
		case _dup:
			t.push(t.stack[len(t.stack)-1])
		case dupN:
			t.push(t.stack[len(t.stack)-1-int(ins)])
		case dupLast:
			from := len(t.stack) - int(ins)
			for i := range int(ins) {
				t.push(t.stack[from+i])
			}
		case rdupN:
			operand := len(t.stack) - 1 - int(ins)
			own, value := t.at(operand), t.stack[len(t.stack)-1]
			if value != own {
				t.detach(own, pc)
				t.add(fastMove, value, 0, own, pc)
				t.stack[operand] = own
			}
		case loadStash, loadStashLex:
			own := t.at(len(t.stack))
			code, ref := fastStashGet, int32(0)
			switch s := ins.(type) {
			case loadStash:
				ref = int32(s)
			case loadStashLex:
				code, ref = fastStashGetLex, int32(s)
			}
			t.region.ops[t.add(code, 0, 0, own, pc)].t = ref
			t.push(own)
			t.retarget = true
		case storeStash, initStash, storeStashLex, storeStashP, initStashP, storeStashLexP:
			code, ref, keep := fastStashSet, int32(0), false
			switch s := ins.(type) {
			case storeStash:
				ref, keep = int32(s), true
			case initStash:
				ref, keep = int32(s), true
			case storeStashP:
				ref = int32(s)
			case initStashP:
				ref = int32(s)
			case storeStashLex:
				code, ref, keep = fastStashSetLex, int32(s), true
			case storeStashLexP:
				code, ref = fastStashSetLex, int32(s)
			}
			t.region.ops[t.add(code, t.stack[len(t.stack)-1], 0, 0, pc)].t = ref
			if !keep {
				t.pop()
			}
		case *enterBlock:
			from := len(t.stack)
			if ins.stashSize > 0 {
				// Only its stash: its locals are registers.
				t.region.ops[t.add(fastInstr, 0, 0, 1, pc)].t = int32(from)
			}
			for range int(ins.stackSize) {
				t.push(t.at(len(t.stack)))
			}
			if ins.stackSize > 0 {
				t.add(fastClear, t.at(from), uint8(int(t.at(from))+int(ins.stackSize)), 0, pc)
			}
		case *leaveBlock:
			for range int(ins.stackSize) {
				t.pop()
			}
			if ins.popStash {
				t.region.ops[t.add(fastInstr, 0, 0, 2, pc)].t = int32(len(t.stack))
			}
		case call:
			t.settle(0, pc)
			n := int(ins)
			depth := len(t.stack) - n - 2
			op := t.add(fastCall, uint8(n), 0, t.at(depth), pc)
			t.region.ops[op].t = int32(depth)
			t.stack = t.stack[:depth]
			t.push(t.at(depth))
			useful++
		case loadVal:
			if reg := t.constant(ins.v); reg != 0 {
				t.push(reg)
			} else {
				t.plain(ins, 0, 1, pc)
			}
		case _loadUndef:
			if reg := t.constant(_undefined); reg != 0 {
				t.push(reg)
			} else {
				t.plain(ins, 0, 1, pc)
			}
		default:
			if pop, push, ok := fastPlain(ins); ok {
				t.plain(ins, pop, push, pc)
				continue
			}
			t.leave(fastExitRun, pc)
			dead = true
		}
	}
	if !t.failed && !dead {
		// A do-while loop ends by falling out of its last instruction.
		t.settle(0, t.last)
		op := t.add(fastExit, uint8(len(t.stack)), 0, 0, t.last+1)
		t.region.ops[op].t = int32(t.last + 1)
	}
	return !t.failed && useful > 0
}

// keepValue leaves an assigned value on the stack, for an assignment used as
// an expression.
func (t *fastTranslator) keepValue(push int, value uint8, pc int) {
	if push == 0 {
		return
	}
	own := t.at(len(t.stack))
	if int(value) > int(own) && int(value) < t.region.top {
		// It was in the register of an operand that is gone.
		t.add(fastMove, value, 0, own, pc)
		value = own
	}
	t.push(value)
}

func (t *fastTranslator) plain(_ instruction, pop, push, pc int) {
	from := len(t.stack) - pop
	t.settle(from, pc)
	t.region.ops[t.add(fastInstr, uint8(pop), uint8(push), 0, pc)].t = int32(from)
	t.stack = t.stack[:from]
	for range push {
		t.push(t.at(len(t.stack)))
	}
}

func (t *fastTranslator) name(name unistring.String) int32 {
	for i, known := range t.region.names {
		if known == name {
			return int32(i)
		}
	}
	t.region.names = append(t.region.names, name)
	return int32(len(t.region.names) - 1)
}

func (t *fastTranslator) emitLocal(l fastLocal, pc int, sure fastBits) {
	if l.load {
		if l.index == 0 {
			t.region.usesThis = true
			t.push(0)
			return
		}
		reg := t.local(l.index, pc)
		if l.index > 0 {
			if l.index < t.region.base {
				if l.checked {
					t.must.add(l.index)
				}
			} else if !sure.has(l.index) {
				if !l.checked {
					// An uninitialised var reads as undefined.
					t.failed = true
				}
				t.add(fastCheck, reg, 0, 0, pc)
			}
			if !l.checked && l.index < t.region.base {
				t.region.plain = append(t.region.plain, reg)
			}
		}
		t.push(reg)
		return
	}
	reg := t.local(l.index, pc)
	if l.index > 0 {
		if l.index < t.region.base {
			t.stored.add(l.index)
			if l.checked {
				t.must.add(l.index)
			}
		} else {
			if l.checked && !sure.has(l.index) {
				t.add(fastCheck, reg, 0, 0, pc)
			}
		}
	} else {
		t.argStored[-l.index] = true
	}
	value := t.pop()
	if value != reg {
		last := len(t.region.ops) - 1
		if t.retarget && t.region.ops[last].c == value && value == t.at(len(t.stack)) && !t.aliased(reg) {
			t.region.ops[last].c = reg
			t.retarget = false
		} else {
			t.detach(reg, pc)
			t.add(fastMove, value, 0, reg, pc)
		}
	}
	if l.keep {
		t.push(reg)
	}
}

// finish points the jumps at their operations and turns the loop around.
func (t *fastTranslator) finish() *fastRegion {
	r := t.region
	if t.next <= r.top+1 {
		return nil
	}
	target := func(pc int) int32 {
		if op, ok := t.opAt[pc]; ok {
			return op
		}
		if op, ok := t.exits[pc]; ok {
			return op
		}
		op := int32(len(r.ops))
		t.exits[pc] = op
		return op
	}
	jumps := t.fixups
	// The jump back to a head whose first operations decide whether to go on
	// takes a copy of them along, which saves the jump there.
	for _, fix := range jumps {
		depth := 0
		if !t.inside(fix.target) || t.depthOf(fix.target) < 0 {
			depth = t.exitDepth(fix)
		}
		op := target(fix.target)
		if int(op) == len(r.ops) {
			r.ops = append(r.ops, fastOp{code: fastExit, a: uint8(depth), t: int32(fix.target), pc: int32(fix.target)})
		}
		r.ops[fix.op].t = op
	}
	r.rotate()
	for pc, op := range t.opAt {
		if _, ok := t.prg.code[pc].(*fastEntry); ok {
			r.points[pc] = fastPoint{op: op, depth: int32(t.depth[pc-t.head]), sure: t.sure[pc-t.head]}
		}
	}
	for p := range fastMaxRegs {
		if t.vars.has(p) && p > 0 {
			r.vars = append(r.vars, uint8(p))
		}
	}
	r.must, r.stored = t.must.list(), t.stored.list()
	for _, arg := range r.args {
		if t.argStored[arg.arg] {
			r.storedArgs = append(r.storedArgs, arg)
		}
	}
	r.low = uint8(t.next + 1)
	return r
}

func (t *fastTranslator) depthOf(pc int) int {
	if !t.inside(pc) {
		return -1
	}
	return t.depth[pc-t.head]
}

// exitDepth is how many operands lie on the stack when a jump leaves.
func (t *fastTranslator) exitDepth(fix fastFixup) int {
	from := int(t.region.ops[fix.op].pc)
	depth := t.depth[from-t.head]
	switch ins := t.ins(from).(type) {
	case jump, jne, jeq:
		return depth
	case jneP, jeqP, _not:
		return depth - 1
	default:
		if _, ok := fastBinaryOf(ins); ok {
			return depth - 2
		}
		if _, jumped, _, ok := fastJumpEffect(ins); ok {
			return depth + jumped
		}
	}
	return depth
}

// rotate gives each jump back to a head that begins with a few operations and
// a conditional jump a copy of those, so that a pass costs one jump less.
func (r *fastRegion) rotate() {
	const most = 6
	size := len(r.ops)
	for i := range size {
		op := r.ops[i]
		if op.code != fastJump_ || int(op.t) > i {
			continue
		}
		head := int(op.t)
		end := head
		for end < head+most && end < size && fastStraight(r.ops[end].code) {
			end++
		}
		if end >= size || end >= head+most || r.ops[end].code < fastTrue || r.ops[end].code > fastIfNotEq {
			continue
		}
		at := len(r.ops)
		r.ops = append(r.ops, r.ops[head:end]...)
		branch := r.ops[end]
		// Go on when the condition says so, with one jump, and out with two.
		stay, leave := int32(end+1), branch.t
		if opposite, ok := fastOpposite(branch.code); ok {
			branch.code, branch.t = opposite, stay
			r.ops = append(r.ops, branch, fastOp{code: fastJump_, t: leave, pc: branch.pc})
		} else {
			r.ops = append(r.ops, branch, fastOp{code: fastJump_, t: stay, pc: branch.pc})
		}
		r.ops[i].t = int32(at)
	}
	// A jump to a jump, and a conditional jump over one, go straight there.
	for i := range r.ops {
		op := &r.ops[i]
		if op.code >= fastJump_ && op.code <= fastIfNotEq {
			for hops := 0; hops < 4 && r.ops[op.t].code == fastJump_ && int(r.ops[op.t].t) != i; hops++ {
				op.t = r.ops[op.t].t
			}
		}
	}
}

// fastStraight is whether an operation has nothing to do with the flow.
func fastStraight(code uint8) bool {
	return code <= fastNeq || code >= fastGet && code <= fastStashSetLex
}

func fastOpposite(code uint8) (uint8, bool) {
	switch {
	case code == fastTrue:
		return fastFalse, true
	case code == fastFalse:
		return fastTrue, true
	case code >= fastIfLt && code <= fastIfNotEq:
		// They come in pairs.
		return fastIfLt + ((code - fastIfLt) ^ 1), true
	}
	return 0, false
}

package goja

// fast.go runs hot loops on registers instead of on the operand stack.
//
// The interpreter in vm.go is a stack machine whose values are interfaces, so
// "d * d <= n" is five instructions, an allocation for the product and a type
// switch in each step. For a loop that runs often enough this file translates
// its instructions, once, into operations on registers that hold numbers and
// booleans as they are (fastNum), and runs those (fast_run.go). It is still an
// interpreter: no machine code is generated and nothing unsafe is used.
//
// What keeps it exact is that the translation is only ever a detour:
//
//   - prg.code keeps its length, offsets and source map. Only the instruction
//     at a loop's head, and the one after a call inside it, is wrapped in a
//     fastEntry, which either enters the translated loop or runs the original.
//   - An operation that meets anything but plain numbers and booleans boxes its
//     operands and runs the original instruction, so conversions, getters,
//     errors and their messages come from the same code as always.
//   - An instruction the translation does not know, a call to a JavaScript
//     function, and every way out of the loop store the registers back into
//     vm.stack and go on in the interpreter at that instruction.
//   - When an instruction throws, the registers are stored back before the
//     exception is handled (fastRegion.leave), so a catch block sees them.
//
// Terms: a position is a slot of the frame's part of vm.stack counted from
// its origin, which is vm.sb+vm.args, or vm.sb when the arguments live in the
// stash. Locals come first and the operand stack follows, so both are
// positions, and position p has register p. Arguments and constants take
// registers from the top down.

import (
	"math"
	"slices"
	"sync/atomic"

	"github.com/dop251/goja/unistring"
)

const (
	// fastAfter is how often the head of a loop is reached before the loop is
	// translated. A loop of a few passes is over before that would pay.
	fastAfter = 24
	// fastMaxRegs is the number of registers, so that a uint8 is always one.
	fastMaxRegs = 256
	// fastMaxCode bounds the instructions one translation covers.
	fastMaxCode = 1 << 14
	// fastMaxLoops bounds the loops around an instruction that it can be
	// entered through, the innermost ones.
	fastMaxLoops = 12
	// fastMaxDepth bounds the translated loops that run inside each other,
	// through native functions that call back. Each holds its registers.
	fastMaxDepth = 16
)

// fastOff turns the translation off. For tests, which compare both.
var fastOff atomic.Bool

// fastEager translates a loop at its first pass. For tests.
var fastEager atomic.Bool

// fastLoop is one loop of a program: the instructions from its head to the
// last jump back to it.
type fastLoop struct {
	prg        *Program
	head, last int
	// state is nil until the loop was hot once.
	state atomic.Pointer[fastState]
}

// fastState is what became of a loop: its translation, or nil when there is
// none.
type fastState struct {
	region *fastRegion
}

// fastEntry stands in prg.code at an instruction where a translated loop can
// be entered.
type fastEntry struct {
	orig instruction
	// loops are the loops the instruction is in, outermost first.
	loops []*fastLoop
	pc    int
	count atomic.Uint32
	// bound is the translation to enter, nil for none yet.
	bound atomic.Pointer[fastBound]
}

type fastBound struct {
	region *fastRegion
	point  fastPoint
	loop   int // index in loops
}

// fastPoint is a place a translation can be entered: the operation to begin
// with and how many operands lie on the stack there.
type fastPoint struct {
	op    int32
	depth int32
	sure  fastBits
}

// fastUnwrap returns the instruction the compiler emitted.
func fastUnwrap(ins instruction) instruction {
	if e, ok := ins.(*fastEntry); ok {
		return e.orig
	}
	return ins
}

func (e *fastEntry) exec(vm *vm) {
	b := e.bound.Load()
	if b == nil && !fastOff.Load() {
		if n := e.count.Add(1); n%fastAfter == 0 || fastEager.Load() {
			e.bind(vm)
			b = e.bound.Load()
		}
	}
	if b != nil && b.region.enter(vm, b.point) {
		return
	}
	e.orig.exec(vm)
}

// bind finds the outermost translated loop that can be entered here, and
// translates the loop this instruction is the head of when there is none.
func (e *fastEntry) bind(vm *vm) {
	for i, loop := range e.loops {
		state := loop.state.Load()
		if state == nil {
			if loop.head != e.pc {
				continue
			}
			state = &fastState{region: translateLoop(loop, vm)}
			loop.state.Store(state)
			if state.region != nil {
				// Entries inside, bound to an inner loop so far, come over.
				for pc, point := range state.region.points {
					if inner, ok := loop.prg.code[pc].(*fastEntry); ok && inner != e {
						for at, candidate := range inner.loops {
							if candidate != loop {
								continue
							}
							if old := inner.bound.Load(); old == nil || old.loop > at {
								inner.bound.Store(&fastBound{region: state.region, point: point, loop: at})
							}
						}
					}
				}
			}
		}
		if state.region == nil || state.region.off.Load() {
			continue
		}
		if point, ok := state.region.points[e.pc]; ok {
			e.bound.Store(&fastBound{region: state.region, point: point, loop: i})
			return
		}
	}
}

// fastJump returns where a jump instruction at pc leads.
func fastJump(ins instruction, pc int) (target int, ok bool) {
	switch j := ins.(type) {
	case jump:
		return pc + int(j), true
	case jneP:
		return pc + int(j), true
	case jeqP:
		return pc + int(j), true
	case jne:
		return pc + int(j), true
	case jeq:
		return pc + int(j), true
	case iterNext:
		return pc + int(j), true
	case enumNext:
		return pc + int(j), true
	case jcoalesc:
		return pc + int(j), true
	case jcoalescP:
		return pc + int(j), true
	case jdef:
		return pc + int(j), true
	case jdefP:
		return pc + int(j), true
	case jopt:
		return pc + int(j), true
	case joptc:
		return pc + int(j), true
	}
	return 0, false
}

// installFast finds the loops of a freshly compiled program and of the
// functions in it. The program is not shared yet.
func installFast(p *Program) {
	seen := map[*Program]bool{}
	var visit func(p *Program)
	visit = func(p *Program) {
		if p == nil || seen[p] {
			return
		}
		seen[p] = true
		for _, ins := range p.code {
			switch ins := ins.(type) {
			case newFuncInstruction:
				visit(ins.getPrg())
			case *newDerivedClass:
				visit(ins.ctor)
				visit(ins.initFields)
			case *newClass:
				visit(ins.ctor)
				visit(ins.initFields)
			case *newStaticFieldInit:
				visit(ins.initFields)
			}
		}
		p.installLoops()
	}
	visit(p)
}

func (p *Program) installLoops() {
	// The last jump back to each head. A continue in a do-while or a for loop
	// jumps forward, so one loop has one head.
	var loops []*fastLoop
	byHead := map[int]*fastLoop{}
	for pc, ins := range p.code {
		target, ok := fastJump(ins, pc)
		if !ok || target > pc || target < 0 {
			continue
		}
		loop := byHead[target]
		if loop == nil {
			loop = &fastLoop{prg: p, head: target}
			byHead[target] = loop
			loops = append(loops, loop)
		}
		loop.last = pc
	}
	if len(loops) == 0 {
		return
	}
	// One walk over the code, with the loops around each instruction at hand,
	// outermost first.
	slices.SortFunc(loops, func(a, b *fastLoop) int { return a.head - b.head })
	var around, shared []*fastLoop
	afterCall := false
	for pc, ins := range p.code {
		changed := false
		if slices.ContainsFunc(around, func(loop *fastLoop) bool { return loop.last < pc }) {
			around = slices.DeleteFunc(around, func(loop *fastLoop) bool { return loop.last < pc })
			changed = true
		}
		isHead := len(loops) > 0 && loops[0].head == pc
		if isHead {
			if loops[0].last-pc < fastMaxCode {
				around = append(around, loops[0])
				changed = true
			}
			loops = loops[1:]
		}
		if changed {
			shared = slices.Clone(around[max(0, len(around)-fastMaxLoops):])
		}
		if (isHead || afterCall) && len(shared) > 0 {
			p.code[pc] = &fastEntry{orig: ins, loops: shared, pc: pc}
		}
		_, afterCall = ins.(call)
	}
}

// The operations. a and b are the registers read, c the one written, and t
// where a jump leads, unless said otherwise.
const (
	fastMove        uint8 = iota // c = a
	fastCheck                    // throws unless a is initialised
	fastClear                    // registers a up to b are uninitialised
	fastAdd                      // c = a + b
	fastSub                      //
	fastMul                      //
	fastDiv                      //
	fastMod                      //
	fastAnd                      //
	fastOr                       //
	fastXor                      //
	fastShl                      //
	fastSar                      //
	fastShr                      //
	fastBinary                   // c = a <original instruction> b, for the rest
	fastInc                      // c = a + 1
	fastDec                      //
	fastNeg                      //
	fastNot                      // c = !a
	fastNumber                   // c = a as a number (or bigint), like postfix ++ reads it
	fastUnary                    // c = <original instruction> a, for the rest
	fastLt                       // c = a < b
	fastLte                      //
	fastGt                       //
	fastGte                      //
	fastSeq                      // c = a === b
	fastSneq                     //
	fastEq                       // c = a == b
	fastNeq                      //
	fastJump_                    // to t
	fastTrue                     // to t if a is truthy
	fastFalse                    //
	fastIfLt                     // to t if a < b
	fastIfNotLt                  // to t unless a < b, so also for NaN
	fastIfLte                    //
	fastIfNotLte                 //
	fastIfGt                     //
	fastIfNotGt                  //
	fastIfGte                    //
	fastIfNotGte                 //
	fastIfSeq                    //
	fastIfNotSeq                 //
	fastIfEq                     //
	fastIfNotEq                  //
	fastGet                      // c = a[b]
	fastSet                      // a[b] = c, a is an object position chain, see run
	fastProp                     // c = a.<name>
	fastSetProp                  // a.<name> = b
	fastStashGet                 // c = the stash variable t
	fastStashGetLex              //
	fastStashSet                 // the stash variable t = a
	fastStashSetLex              //
	fastInstr                    // runs the original instruction: pops a, pushes b, with t operands before it
	fastInstrJump                // the same, for an instruction that jumps: c says where it may lead
	fastCall                     // a call with a arguments and t operands before it
	fastExit                     // leaves for the instruction t with a operands
	fastExitRun                  // the same, and runs that instruction
)

// fastOp is one operation. pc is the instruction it came from.
type fastOp struct {
	code, a, b, c uint8
	t             int32
	pc            int32
}

// fastRegion is a translated loop. It does not change once it is made and is
// shared by every VM that runs the program.
type fastRegion struct {
	prg *Program
	ops []fastOp
	// points are the places it can be entered, by instruction.
	points map[int]fastPoint
	// base is the position of the first operand at the head.
	base int
	// top is the position above every one it uses.
	top int
	// argsInStash is whether positions count from vm.sb.
	argsInStash bool
	// vars are the positions below base it reads or writes, and must those
	// of them that have to be initialised already.
	vars, must []uint8
	// stored are the positions below base, and storedArgs the arguments, it
	// writes.
	stored []uint8
	// plain are the vars whose nil reads as undefined.
	plain      []uint8
	args       []fastArg
	storedArgs []fastArg
	maxArg     int
	usesThis   bool
	consts     []fastConst
	names      []unistring.String
	// low is the lowest register an argument or a constant is in.
	low uint8

	// short counts the entries that did not last, against those that did.
	short atomic.Int32
	off   atomic.Bool
}

type fastArg struct {
	arg int
	reg uint8
}

type fastConst struct {
	reg uint8
	num fastNum
	ref Value
}

// The kinds a register can hold, one bit each. fastRef is any value that is
// neither a number nor a boolean, and an uninitialised variable (a nil Value).
const (
	fastInt uint8 = 1 << iota
	fastFloat
	fastBool
	fastRef
)

// fastNum is a register's number or boolean. A float may hold an integer,
// which the rest of the engine never sees: fastFrame.box puts it right.
type fastNum struct {
	bits uint64
	kind uint8
}

func fastIntOf(i int64) fastNum { return fastNum{uint64(i), fastInt} }

func fastFloatOf(f float64) fastNum { return fastNum{math.Float64bits(f), fastFloat} }

func fastBoolOf(b bool) fastNum {
	if b {
		return fastNum{1, fastBool}
	}
	return fastNum{0, fastBool}
}

// fastSet of positions or registers.
type fastBits [4]uint64

func (s *fastBits) add(i int)      { s[i>>6] |= 1 << (i & 63) }
func (s *fastBits) del(i int)      { s[i>>6] &^= 1 << (i & 63) }
func (s *fastBits) has(i int) bool { return s[i>>6]&(1<<(i&63)) != 0 }

func (s *fastBits) intersect(o fastBits) (changed bool) {
	for i := range s {
		if n := s[i] & o[i]; n != s[i] {
			s[i], changed = n, true
		}
	}
	return changed
}

func (s *fastBits) list() (out []uint8) {
	for i := range fastMaxRegs {
		if s.has(i) {
			out = append(out, uint8(i))
		}
	}
	return out
}

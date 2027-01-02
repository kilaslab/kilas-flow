package main

// The arm64 half: the assembly is followed instruction by instruction, with what
// each register and stack slot can hold, and every operand is judged by it.
//
// A value is a range of numbers, the memory's base plus a range, or one of the few
// other things the compiler keeps in a register: the module, the function table, a
// type word, a jump table. What is not known is no good as an address, so a form
// this file has never seen is reported, not passed over.

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type kind uint8

const (
	top kind = iota
	num
	mem      // the linear memory's base plus [lo, hi]
	module   // the *Module
	tabPtr   // T0's data
	tabLen   // T0's length
	tabIdx   // below T0's length
	slotPtr  // &T0[i]
	slotType // its type word
	slotData // its data word
	okData   // its data word, type compared
	typeWord // a gcasmType
	code     // what may be called
	itab
	static  // a known read-only symbol
	jtab    // a jump table, lo is its length
	jtarget // an entry of one
	frame
)

type val struct {
	k      kind
	lo, hi int64
}

const big = int64(1) << 40

func n(lo, hi int64) val {
	if lo < -big || hi > big || lo > hi {
		return val{}
	}
	return val{num, lo, hi}
}

var u32, s32 = n(0, 1<<32-1), n(-1<<31, 1<<31-1)

func join(a, b val) val {
	if a == b {
		return a
	}
	if a.k == b.k && (a.k == num || a.k == mem) {
		a.lo, a.hi = min(a.lo, b.lo), max(a.hi, b.hi)
		return a
	}
	if a.k == tabIdx && b.k == num || b.k == tabIdx && a.k == num {
		return s32
	}
	return val{}
}

type state struct {
	r   [32]val
	s   map[int64]val
	cmp [2]string
	w   bool // the comparison was 32 bits wide
}

func (s *state) clone() *state {
	c := *s
	c.s = make(map[int64]val, len(s.s))
	for k, v := range s.s {
		c.s[k] = v
	}
	return &c
}

type ins struct {
	line int
	op   string
	a    []string
	raw  bool // written by the call marshaller
}

func split(s string) []string {
	var out []string
	d, p := 0, 0
	for i, c := range s {
		switch c {
		case '(':
			d++
		case ')':
			d--
		case ',':
			if d == 0 {
				out = append(out, strings.TrimSpace(s[p:i]))
				p = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[p:]))
}

var (
	widest      int64
	moduleSize  = int64(200)
	counts      = map[string]int{}
	problems    []string
	mu          sync.Mutex
	jumpTables  = map[string]int64{}
	tableNames  []string
	tableIndex  = map[string]int64{}
	tableSigs   = map[string][]uint64{}
	frameRef    = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*\+)?(-?\d*)\((FP|RSP)\)$`)
	regMem      = regexp.MustCompile(`^(-?\d+)?\((R\d+)\)(?:\((R\d+)(?:\.(UXTW|SXTW))?(?:<<(\d+))?\)|\(ZR\))?$`)
	shifted     = regexp.MustCompile(`^(R\d+|ZR)(<<|>>|->|@>)(\d+)$`)
	conditional = map[string]bool{"BNE": true, "BEQ": true, "BGT": true, "BGE": true, "BLT": true, "BLE": true, "BHI": true, "BHS": true, "BLO": true, "BLS": true, "BMI": true, "BPL": true, "BVS": true, "BVC": true, "CBZ": true, "CBNZ": true, "CBZW": true, "CBNZW": true, "TBZ": true, "TBNZ": true}
)

func size(op string) int64 {
	switch op {
	case "MOVB", "MOVBU":
		return 1
	case "MOVH", "MOVHU":
		return 2
	case "MOVW", "MOVWU", "FMOVS", "LDARW":
		return 4
	case "MOVD", "FMOVD", "STPW", "LDAR":
		return 8
	}
	return 16
}
func loaded(op string) val {
	switch op {
	case "MOVB":
		return n(-128, 127)
	case "MOVBU":
		return n(0, 255)
	case "MOVH":
		return n(-32768, 32767)
	case "MOVHU":
		return n(0, 65535)
	case "MOVW":
		return s32
	case "MOVWU":
		return u32
	}
	return val{}
}

type fn struct {
	name string
	code []ins
	at   map[string]int
	stub map[uint64]int
}

type walker struct {
	*fn
	in     []*state
	visits []int
	report bool
	wide   int64
	counts map[string]int
	bad    []string
}

func reg(s string) int {
	if s == "ZR" {
		return 31
	}
	if len(s) > 1 && s[0] == 'R' {
		if i, err := strconv.Atoi(s[1:]); err == nil && i < 31 {
			return i
		}
	}
	return -1
}
func (w *walker) get(s *state, a string) val {
	if a == "ZR" {
		return n(0, 0)
	}
	if strings.HasPrefix(a, "$") {
		if v, err := strconv.ParseInt(a[1:], 0, 64); err == nil {
			return n(v, v)
		}
		return val{}
	}
	if m := shifted.FindStringSubmatch(a); m != nil {
		v := w.get(s, m[1])
		k, _ := strconv.Atoi(m[3])
		if v.k == num && m[2] == "<<" && k < 20 && v.hi <= big>>k && v.lo >= -(big>>k) {
			return n(v.lo<<k, v.hi<<k)
		}
		if m[2] == ">>" {
			if v.k == num && v.lo >= 0 {
				return n(v.lo>>k, v.hi>>k)
			}
			if k >= 24 {
				return n(0, 1<<(64-k)-1)
			}
		}
		return val{}
	}
	if i := reg(a); i >= 0 {
		return s.r[i]
	}
	return val{}
}
func set(s *state, a string, v val) {
	if i := reg(a); i >= 0 && i < 31 {
		s.r[i] = v
		if s.cmp[0] == a || s.cmp[1] == a {
			s.cmp = [2]string{}
		}
	}
}
func (w *walker) bump(k string) {
	if w.report {
		w.counts[k]++
	}
}
func (w *walker) fail(i ins, why string) {
	if w.report {
		w.bad = append(w.bad, fmt.Sprintf("%s:%d %s %v: %s", w.name, i.line, i.op, i.a, why))
	}
}

// address judges one memory operand and says what it refers to.
func (w *walker) address(s *state, i ins, a string, bytes int64) (ref val, slot int64, isFrame bool) {
	if strings.HasSuffix(a, "(SB)") {
		w.bump("static")
		switch {
		case strings.Contains(a, "·_consts+"), strings.Contains(a, "·_consts("):
			return val{static, 0, 1 << 27}, 0, false
		case strings.Contains(a, "gcasmType"):
			return val{k: typeWord}, 0, false
		}
		return val{}, 0, false
	}
	if m := frameRef.FindStringSubmatch(a); m != nil {
		o, _ := strconv.ParseInt(m[1], 10, 64)
		if m[2] == "FP" {
			o += 1 << 40
		}
		w.bump("frame")
		return val{k: frame}, o, true
	}
	m := regMem.FindStringSubmatch(a)
	if m == nil {
		w.fail(i, "an address of an unknown form")
		return val{}, 0, false
	}
	off, _ := strconv.ParseInt(m[1], 10, 64)
	b := w.get(s, m[2])
	x := n(off, off)
	if m[3] != "" {
		x = w.get(s, m[3])
		if m[4] == "UXTW" {
			if x.k != num || x.lo < 0 || x.hi >= 1<<32 {
				x = u32
			}
		} else if m[4] == "SXTW" {
			x = s32
		}
		if m[5] != "" {
			k, _ := strconv.Atoi(m[5])
			if x.k == num {
				x = n(x.lo<<k, x.hi<<k)
			}
		}
		if b.k != mem && b.k != jtab && x.k == mem {
			b, x = x, b
		}
		x = plus(x, off)
	}
	switch b.k {
	case mem:
		if x.k != num {
			w.fail(i, "memory base with an unbounded index")
			return val{}, 0, false
		}
		lo, hi := b.lo+x.lo, b.hi+x.hi+bytes
		if lo < 0 {
			w.fail(i, fmt.Sprintf("may reach %d below the memory", lo))
		}
		w.wide = max(w.wide, hi)
		w.bump("memory")
		return val{k: mem}, 0, false
	case module:
		if x.k != num || x.lo != x.hi || x.lo < 0 || x.hi+bytes > moduleSize {
			w.fail(i, "outside the module")
		}
		w.bump("module")
		return val{module, x.lo, x.hi}, 0, false
	case slotPtr:
		if x != n(0, 0) {
			w.fail(i, "table slot with an offset")
		}
		w.bump("table")
		return val{k: slotPtr}, 0, false
	case okData:
		if x != n(0, 0) {
			w.fail(i, "func value with an offset")
		}
		w.bump("func value")
		return val{k: code}, 0, false
	case slotData:
		w.fail(i, "a table entry used before its type was compared")
		return val{}, 0, false
	case itab:
		if x.k != num || x.lo != x.hi || x.lo < 24 || x.lo > 24+8*64 {
			w.fail(i, "itab offset")
		}
		w.bump("itab")
		return val{k: code}, 0, false
	case jtab:
		if x.k != num || x.lo < 0 || x.hi+bytes > b.lo*8 {
			w.fail(i, fmt.Sprintf("jump table of %d read at %v", b.lo, x))
		}
		w.bump("jump table")
		return val{jtarget, b.hi, b.hi}, 0, false
	case static:
		w.bump("static by register")
		if x.k != num || x.lo < 0 || x.hi+bytes > 1<<20 {
			w.fail(i, fmt.Sprintf("static at %v", x))
		}
		return val{}, 0, false
	}
	w.fail(i, fmt.Sprintf("a base that is not known (kind %d)", b.k))
	return val{}, 0, false
}
func plus(v val, d int64) val {
	if v.k == num || v.k == mem {
		r := n(v.lo+d, v.hi+d)
		if r.k == top {
			return r
		}
		r.k = v.k
		return r
	}
	if d == 0 {
		return v
	}
	return val{}
}

func isMem(a string) bool { return strings.HasSuffix(a, ")") && !strings.HasPrefix(a, "$") }

func field(off int64) val {
	switch off {
	case 32:
		return val{k: mem}
	case 40:
		return val{k: tabPtr}
	case 48:
		return val{k: tabLen}
	case 128:
		return val{k: static}
	}
	if off >= 72 && off < 120 && off%16 == 8 {
		return val{k: itab}
	}
	return val{}
}

func (w *walker) step(s *state, i ins) {
	op, a := i.op, i.a
	dest := ""
	if len(a) > 0 {
		dest = a[len(a)-1]
	}
	switch op {
	case "NO_LOCAL_POINTERS", "NOP", "HINT", "WORD", "RET", "PCALIGN":
		return
	case "MOVD", "MOVW", "MOVWU", "MOVB", "MOVBU", "MOVH", "MOVHU", "FMOVD", "FMOVS", "LDAR", "LDARW":
		src := a[0]
		switch {
		case isMem(src):
			ref, slot, fr := w.address(s, i, src, size(op))
			v := loaded(op)
			switch {
			case fr:
				held, ok := s.s[slot]
				if ok && op == "MOVD" {
					v = held
				}
				if ok && held.k == num && v.k == num && held.lo >= v.lo && held.hi <= v.hi {
					v = held
				}
			case op == "MOVD" && ref.k == module:
				v = field(ref.lo)
			case op == "MOVD" && (ref.k == code || ref.k == jtarget || ref.k == typeWord):
				v = ref
			case op == "MOVD" && ref.k == static:
				v = n(0, ref.hi)
			case ref.k == slotPtr:
				v = val{k: slotType}
			}
			set(s, dest, v)
		case isMem(dest):
			ref, slot, fr := w.address(s, i, dest, size(op))
			if fr {
				v := w.get(s, src)
				if op != "MOVD" {
					// What a narrower load reads back.
					t := loaded(op)
					if v.k != num || v.lo < t.lo || v.hi > t.hi {
						v = t
					}
				}
				if i.raw {
					v = val{}
				}
				s.s[slot] = v
			} else if ref.k != mem && !(ref.k == module && ref.lo >= 64 && ref.lo < 68) && ref.k != top {
				w.fail(i, "a write outside the memory")
			}
		default:
			v := w.get(s, src)
			if strings.HasPrefix(src, "$") && strings.HasSuffix(src, "(SB)") {
				v = val{k: static}
				if nme := strings.TrimSuffix(strings.TrimPrefix(src, "$·"), "(SB)"); jumpTables[nme] > 0 {
					v = val{jtab, jumpTables[nme], tableIndex[nme]}
				}
			}
			if op != "MOVD" && op != "FMOVD" && op != "FMOVS" {
				t := loaded(op)
				if v.k != num || v.lo < t.lo || v.hi > t.hi {
					v = t
				}
			}
			set(s, dest, v)
		}
		return
	case "LDP":
		r := split(strings.Trim(dest, "()"))
		if strings.HasSuffix(a[0], "(SB)") {
			w.bump("static")
			set(s, r[0], n(0, 1<<27))
			set(s, r[1], n(0, 1<<27))
			return
		}
		ref, slot, fr := w.address(s, i, a[0], 16)
		var x, y val
		switch {
		case fr:
			x, y = s.s[slot], s.s[slot+8]
		case ref.k == module:
			x, y = field(ref.lo), field(ref.lo+8)
		case ref.k == slotPtr:
			x, y = val{k: slotType}, val{k: slotData}
		}
		set(s, r[0], x)
		set(s, r[1], y)
		return
	case "STPW", "STP":
		if ref, slot, fr := w.address(s, i, dest, size(op)); fr {
			if op == "STPW" {
				s.s[slot], s.s[slot+4] = s32, s32
			} else {
				delete(s.s, slot)
				delete(s.s, slot+8)
			}
		} else if ref.k != mem {
			w.fail(i, "a write outside the memory")
		}
		return
	case "CMP", "CMPW", "CMN", "CMNW", "TST", "TSTW", "FCMPD", "FCMPS":
		s.cmp = [2]string{}
		if op == "CMP" || op == "CMPW" {
			s.cmp, s.w = [2]string{a[0], a[1]}, op == "CMPW"
		}
		return
	case "CALL":
		if strings.HasPrefix(a[0], "(") {
			if v := w.get(s, strings.Trim(a[0], "()")); v.k != code {
				w.fail(i, "a call to an unknown place")
			}
			w.bump("call by register")
		}
		keep := s.s
		*s = state{s: map[int64]val{}}
		for k, v := range keep {
			if v.k != top {
				s.s[k] = v
			}
		}
		return
	}
	// Arithmetic: only what addresses are made with is followed closely.
	var v val
	x, y := val{}, val{}
	if len(a) == 3 {
		y, x = w.get(s, a[0]), w.get(s, a[1]) // op y, x, d: d = x op y
	} else if len(a) == 2 {
		y, x = w.get(s, a[0]), w.get(s, a[1])
	}
	switch op {
	case "ADD":
		switch {
		case x.k == num && y.k == num:
			v = n(x.lo+y.lo, x.hi+y.hi)
		case x.k == mem && y.k == num:
			v = val{mem, x.lo + y.lo, x.hi + y.hi}
		case y.k == mem && x.k == num:
			v = val{mem, x.lo + y.lo, x.hi + y.hi}
		}
		for o, t := range map[int]int{0: 1, 1: 0} {
			if len(a) == 3 && w.get(s, a[t]).k == tabPtr {
				if m := shifted.FindStringSubmatch(a[o]); m != nil && m[2] == "<<" && m[3] == "4" && w.get(s, m[1]).k == tabIdx {
					v = val{k: slotPtr}
				}
			}
		}
	case "SUB":
		if x.k == num && y.k == num {
			v = n(x.lo-y.hi, x.hi-y.lo)
		}
	case "AND":
		if y.k == num && y.lo >= 0 {
			v = n(0, y.hi)
		} else if x.k == num && x.lo >= 0 {
			v = n(0, x.hi)
		}
	case "UBFX":
		k, _ := strconv.Atoi(a[2][1:])
		if k < 40 {
			v = n(0, 1<<k-1)
		}
	case "UBFIZ":
		l, _ := strconv.Atoi(a[0][1:])
		k, _ := strconv.Atoi(a[2][1:])
		if l+k < 40 {
			v = n(0, (1<<k-1)<<l)
		}
	case "SBFX", "SBFIZ":
		k, _ := strconv.Atoi(a[2][1:])
		l := 0
		if op == "SBFIZ" {
			l, _ = strconv.Atoi(a[0][1:])
		}
		if l+k < 39 {
			v = n(-(1 << (k - 1) << l), (1<<(k-1)-1)<<l)
		}
	case "LSR":
		if strings.HasPrefix(a[0], "$") {
			k, _ := strconv.Atoi(a[0][1:])
			if x.k == num && x.lo >= 0 {
				v = n(x.lo>>k, x.hi>>k)
			} else if k >= 24 {
				v = n(0, 1<<(64-k)-1)
			}
		}
	case "LSL":
		if strings.HasPrefix(a[0], "$") {
			k, _ := strconv.Atoi(a[0][1:])
			if x.k == num && k < 20 && x.hi <= big>>k && x.lo >= -(big>>k) {
				v = n(x.lo<<k, x.hi<<k)
			}
		}
	case "ORR", "EOR":
		if x.k == num && y.k == num && x.lo >= 0 && y.lo >= 0 {
			m := int64(1)
			for m <= max(x.hi, y.hi) {
				m <<= 1
			}
			v = n(0, m-1)
		}
	case "CSET":
		v = n(0, 1)
	case "CSEL":
		v = join(w.get(s, a[1]), w.get(s, a[2]))
	}
	if strings.HasSuffix(op, "W") && v.k != num {
		v = u32
	}
	if strings.HasPrefix(dest, "F") {
		return
	}
	// MUL with a long form writes two; the compiler prints none of those here.
	set(s, dest, v)
}

// refine narrows s for one side of a comparison: taken, or not.
func (w *walker) refine(s *state, op string, taken bool) {
	if s.cmp[0] == "" {
		return
	}
	// CMP b, a compares a with b: BHS is a >= b.
	b, a := s.cmp[0], s.cmp[1]
	vb, va := w.get(s, b), w.get(s, a)
	below := func(x string, limit val, strict bool) {
		i := reg(x)
		if i < 0 || i > 30 {
			return
		}
		if limit.k == tabLen && strict && !s.w {
			s.r[i] = val{k: tabIdx}
		}
		if limit.k == num && limit.lo >= 0 && !s.w {
			hi := limit.hi
			if strict {
				hi--
			}
			if c := s.r[i]; c.k != num || c.lo < 0 || c.hi > hi {
				s.r[i] = n(0, hi)
			}
		}
	}
	switch {
	case op == "BHS" && !taken, op == "BLO" && taken: // a < b
		below(a, vb, true)
	case op == "BHI" && !taken, op == "BLS" && taken: // a <= b
		below(a, vb, false)
	case op == "BHI" && taken, op == "BLS" && !taken: // b < a
		below(b, va, true)
	case op == "BHS" && taken, op == "BLO" && !taken: // b <= a
		below(b, va, false)
	case op == "BNE" && !taken, op == "BEQ" && taken:
		// Equal: what bounds one bounds the other, in the low half if that is
		// all that was compared.
		for _, p := range [][2]string{{a, b}, {b, a}} {
			one, other := w.get(s, p[0]), w.get(s, p[1])
			i := reg(p[1])
			if i >= 0 && i < 31 && one.k == num && one.lo >= 0 && one.hi < 1<<31 && other.k == num && other.lo >= -1<<31 && other.hi < 1<<31 && (other.lo < one.lo || other.hi > one.hi) {
				s.r[i] = n(one.lo, one.hi)
			}
		}
		if va.k == slotType && vb.k == typeWord || vb.k == slotType && va.k == typeWord {
			for i := range s.r {
				if s.r[i].k == slotData {
					s.r[i].k = okData
				}
			}
		}
	}
}

func (w *walker) run() {
	w.in = make([]*state, len(w.code)+1)
	w.visits = make([]int, len(w.code)+1)
	start := &state{s: map[int64]val{1 << 40: {k: module}}}
	heads := map[int]bool{0: true}
	for _, i := range w.at {
		heads[i] = true
	}
	for _, i := range w.stub {
		heads[i] = true
	}
	w.in[0] = start
	work := []int{0}
	queued := map[int]bool{0: true}
	flow := func(to int, s *state) {
		old := w.in[to]
		if old == nil {
			w.in[to] = s.clone()
		} else {
			changed := false
			w.visits[to]++
			for i := range old.r {
				j := join(old.r[i], s.r[i])
				if j != old.r[i] {
					if w.visits[to] > 12 {
						j = widen(j)
					}
					old.r[i], changed = j, true
				}
			}
			for k, v := range old.s {
				j := join(v, s.s[k])
				if j != v {
					if w.visits[to] > 12 {
						j = widen(j)
					}
					changed = true
					if j.k == top {
						delete(old.s, k)
					} else {
						old.s[k] = j
					}
				}
			}
			if old.cmp != s.cmp || old.w != s.w {
				old.cmp = [2]string{}
			}
			if !changed {
				return
			}
		}
		if !queued[to] {
			queued[to] = true
			work = append(work, to)
		}
	}
	walk := func(pc int, flow func(int, *state)) {
		s := w.in[pc].clone()
		for first := true; ; first = false {
			if pc >= len(w.code) {
				return
			}
			if !first && heads[pc] {
				flow(pc, s)
				return
			}
			i := w.code[pc]
			switch {
			case i.op == "JMP" || i.op == "B":
				if strings.HasSuffix(i.a[0], "(SB)") {
					w.bump("tail call")
					return
				}
				if strings.HasPrefix(i.a[0], "(") {
					v := w.get(s, strings.Trim(i.a[0], "()"))
					if v.k != jtarget {
						w.fail(i, "a jump to an unknown place")
						return
					}
					for _, sig := range tableSigs[tableNames[v.lo]] {
						to, ok := w.stub[sig]
						if !ok {
							w.fail(i, "a jump table entry without its place")
							continue
						}
						flow(to, s)
					}
					w.bump("jump by register")
					// Its targets are the signed stubs that follow; see parse.
					return
				}
				flow(w.label(i.a[0]), s)
				return
			case i.op == "RET":
				return
			case conditional[i.op]:
				t := s.clone()
				w.refine(t, i.op, true)
				w.refine(s, i.op, false)
				flow(w.label(i.a[len(i.a)-1]), t)
			default:
				w.step(s, i)
				if i.op == "CALL" && (strings.Contains(i.a[0], "gcasmTrap") || strings.Contains(i.a[0], "trap_unreachable")) {
					return
				}
			}
			pc++
		}
	}
	for len(work) > 0 {
		pc := work[0]
		work = work[1:]
		delete(queued, pc)
		walk(pc, flow)
	}
	w.report = true
	reached := 0
	for pc := range w.in {
		if w.in[pc] != nil && heads[pc] {
			reached++
			walk(pc, func(int, *state) {})
		}
	}
	w.counts["blocks"] += reached
	w.counts["blocks never reached"] += len(heads) - reached
}

func (w *walker) label(l string) int {
	i, ok := w.at[l]
	if !ok {
		panic(w.name + ": no label " + l)
	}
	return i
}

// assembly audits arm64.s and returns the furthest byte past the memory's start
// that an access can touch, and what it could not vouch for.
func assembly(root string) (int64, []string) {
	decl := regexp.MustCompile(`(?m)^var (Fn\d+_jt\d+) \[(\d+)\]uint64`)
	specs := regexp.MustCompile(`tab: (\w+)\[:\], entries: \[\]uint16\{[^}]*\}, sigs: \[\]uint64\{([^}]*)\}`)
	var fns []*fn
	for _, p := range []string{"p0", "p1", "p2"} {
		d, err := os.ReadFile(filepath.Join(root, p, "decls_arm64.go"))
		if err != nil {
			panic(err)
		}
		for _, m := range decl.FindAllStringSubmatch(string(d), -1) {
			jumpTables[m[1]], _ = strconv.ParseInt(m[2], 10, 64)
			tableIndex[m[1]] = int64(len(tableNames))
			tableNames = append(tableNames, m[1])
		}
		for _, m := range specs.FindAllStringSubmatch(string(d), -1) {
			for _, h := range strings.Split(m[2], ",") {
				v, err := strconv.ParseUint(strings.TrimSpace(h), 0, 64)
				if err != nil {
					panic(err)
				}
				tableSigs[m[1]] = append(tableSigs[m[1]], v)
			}
		}
		f, err := os.Open(filepath.Join(root, p, "arm64.s"))
		if err != nil {
			panic(err)
		}
		var cur *fn
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for l := 1; sc.Scan(); l++ {
			t := sc.Text()
			if strings.HasPrefix(t, "TEXT ") {
				cur = &fn{name: p + "/" + strings.Fields(t)[1], at: map[string]int{}}
				fns = append(fns, cur)
				continue
			}
			if cur == nil || t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "GLOBL") || strings.HasPrefix(t, "DATA") {
				continue
			}
			if t[0] != '\t' {
				if i := strings.IndexByte(t, ':'); i > 0 {
					cur.at[t[:i]] = len(cur.code)
				} else {
					panic(t)
				}
				continue
			}
			if i := strings.Index(t, "//"); i >= 0 {
				t = t[:i]
			}
			t = t[1:]
			i := strings.IndexAny(t, " \t")
			in := ins{line: l, op: strings.TrimSpace(t)}
			if i > 0 {
				in.op, in.raw = t[:i], t[i] == ' '
				in.a = split(t[i+1:])
			}
			cur.code = append(cur.code, in)
		}
		f.Close()
	}
	for _, f := range fns {
		f.stub = map[uint64]int{}
		word := func(i int) uint64 {
			if i >= len(f.code) || f.code[i].op != "WORD" {
				return 0
			}
			v, _ := strconv.ParseUint(f.code[i].a[0][1:], 0, 64)
			return v
		}
		for i := range f.code {
			if a, b, c := word(i), word(i+1), word(i+2); a&0xFFE00000 == 0xD2800000 && b&0xFFE00000 == 0xF2A00000 && c&0xFFE00000 == 0xF2C00000 {
				f.stub[a>>5&0xFFFF|(b>>5&0xFFFF)<<16|(c>>5&0xFFFF)<<32] = i
			}
		}
	}
	fmt.Println("functions", len(fns), "jump tables", len(jumpTables))
	var wg sync.WaitGroup
	next := make(chan *fn)
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range next {
				w := &walker{fn: f, counts: map[string]int{}}
				w.run()
				mu.Lock()
				widest = max(widest, w.wide)
				for k, v := range w.counts {
					counts[k] += v
				}
				problems = append(problems, w.bad...)
				mu.Unlock()
			}
		}()
	}
	for _, f := range fns {
		next <- f
	}
	close(next)
	wg.Wait()
	keys := []string{}
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Println(k, counts[k])
	}
	sort.Strings(problems)
	return widest, problems
}

// widen gives a value that keeps growing in a loop one of a few ranges.
func widen(v val) val {
	if v.k != num {
		return val{}
	}
	for _, t := range []val{n(0, 1<<31-1), s32, u32, n(-1<<33, 1<<33)} {
		if v.lo >= t.lo && v.hi <= t.hi {
			return t
		}
	}
	return val{}
}

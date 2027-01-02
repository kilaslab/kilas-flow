//go:build linux

package internal

// KilasFlow's addition: one booted interpreter kept as an image, and instances that
// start from a private copy-on-write map of it.
//
// As WebAssembly runtimes do, an instance's memory lies at the start of a reservation
// as large as any address its code can form, and what is past its ceiling is closed,
// so an access that goes wrong is an error of the instance and of nothing else.

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"syscall"
	"unsafe"

	wasm2go "github.com/goccy/pythonwasm2go"
	"github.com/goccy/pythonwasm2go/base"
)

// Reach is the size of the reservation: every address the generated code can form,
// and as much again. The command audit checks it.
const Reach = 8<<30 + 64<<10

// Snapshot is a booted interpreter at rest.
type Snapshot struct {
	file    *os.File
	size    uint64
	globals []uint64
	h       uint64
	ae, be  uint32
	ko      uint32
	sized   int
}

// NewSnapshot boots an instance and keeps it. Instances can grow to ceiling bytes.
func NewSnapshot(boot func() (*Python, error), ceiling int) (*Snapshot, error) {
	p, err := boot()
	if err != nil {
		return nil, err
	}
	name := []byte("kilasflow-python\x00")
	number := uintptr(319) // memfd_create
	if runtime.GOARCH == "arm64" {
		number = 279
	}
	fd, _, errno := syscall.Syscall(number, uintptr(unsafe.Pointer(&name[0])), 1|2, 0) // close on execution, allow seals
	if errno != 0 {
		return nil, fmt.Errorf("memfd_create: %w", errno)
	}
	s := &Snapshot{file: os.NewFile(fd, "snapshot"), h: p.h, ae: p.asyncExcAddr, be: p.breakerAddr, ko: p.kbdInterruptObj, sized: ceiling}
	s.size, s.globals = p.m.g.MemSize.Load(), base.SaveGlobals(p.m.g)
	if uint64(ceiling) < s.size {
		return nil, fmt.Errorf("the memory limit of %d bytes is below the interpreter's own %d", ceiling, s.size)
	}
	if err := s.file.Truncate(int64(ceiling)); err != nil {
		return nil, err
	}
	// Written past the zeros, so that the image holds only what is used.
	const page = 4096
	for at := uint64(0); at < s.size; at += page {
		part := p.m.g.Memory[at:min(at+page, s.size)]
		for _, b := range part {
			if b != 0 {
				if _, err := s.file.WriteAt(part, int64(at)); err != nil {
					return nil, err
				}
				break
			}
		}
	}
	// Nothing in this process can change the image any more.
	const addSeals, sealed = 1033, 1 | 2 | 4 | 8 // F_ADD_SEALS: seal, shrink, grow, write
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, s.file.Fd(), addSeals, sealed); errno != 0 {
		return nil, fmt.Errorf("sealing the image: %w", errno)
	}
	return s, nil
}

// New makes an instance from the image, which discard gives back. It is to be used on
// the goroutine that calls New: that is where a fault becomes an error.
func (s *Snapshot) New(opts InstanceOptions) (*Python, func(), error) {
	start, _, errno := syscall.Syscall6(syscall.SYS_MMAP, 0, Reach, syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANON|syscall.MAP_NORESERVE, ^uintptr(0), 0)
	if errno != 0 {
		return nil, nil, fmt.Errorf("reserving the instance's addresses: %w", errno)
	}
	release := func() { _, _, _ = syscall.Syscall(syscall.SYS_MUNMAP, start, Reach, 0) }
	if _, _, errno := syscall.Syscall6(syscall.SYS_MMAP, start, uintptr(s.sized), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_FIXED|syscall.MAP_NORESERVE, s.file.Fd(), 0); errno != 0 {
		release()
		return nil, nil, fmt.Errorf("mapping the image: %w", errno)
	}
	// The length is the guest's ceiling (MaxMem), so it never outgrows the mapping.
	mem := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&start))), s.sized)
	// A fault becomes a panic, which the generated entry points recover.
	debug.SetPanicOnFault(true)
	m := &Module{}
	wasi := buildWASI(opts)
	p := &Python{m: m, wasi: wasi, h: s.h, asyncExcAddr: s.ae, breakerAddr: s.be, kbdInterruptObj: s.ko}
	m.g = wasm2go.NewFromSnapshot(sealed{wasi}, envStubs{m: m}, wasmifyStubs{m: m}, mem, s.size, s.globals)
	// The slice's length is the guest's memory; what is mapped past it is room to grow.
	m.g.Memory = mem[:s.size]
	if m.g.MaxMem != uint64(s.sized) || uint64(cap(m.g.Memory)) != m.g.MaxMem {
		release()
		return nil, nil, fmt.Errorf("the instance could outgrow its %d bytes", s.sized)
	}
	return p, func() { p.closed.Store(true); release() }, nil
}

// sealed is the host as an instance started from an image sees it: with no process, no
// pipe and no socket, whatever the hooks say. The interpreter asks for none of these
// by itself.
type sealed struct{ *base.WasiStubs }

// Poll_oneoff makes a wait until a moment of the monotonic clock a wait for as long as
// that is from now. Upstream measures it against the time of day, so that time.sleep
// came back at once.
func (host sealed) Poll_oneoff(m *base.Module, in, out, count, events int32) int32 {
	const clock, monotonic, absolute = 0, 1, 1
	for i := range uint64(uint32(count)) {
		at := uint64(uint32(in)) + 48*i
		if at+48 > uint64(len(m.Memory)) || uint64(uint32(out))+8 > uint64(len(m.Memory)) {
			break // For upstream to refuse.
		}
		one := m.Memory[at : at+48]
		if one[8] != clock || binary.LittleEndian.Uint32(one[16:]) != monotonic || one[40]&absolute == 0 {
			continue
		}
		if failed := host.Clock_time_get(m, monotonic, 0, out); failed != 0 {
			return failed
		}
		until, now := binary.LittleEndian.Uint64(one[24:]), binary.LittleEndian.Uint64(m.Memory[uint32(out):])
		binary.LittleEndian.PutUint64(one[24:], max(until, now)-now)
		one[40] &^= absolute
	}
	return host.WasiStubs.Poll_oneoff(m, in, out, count, events)
}

const notPermitted = 63 // EPERM of wasi-libc; its own extensions answer with the negative.

func (sealed) Pipe(*base.Module, int32) int32 { return -notPermitted }
func (sealed) Proc_spawn(_ *base.Module, _, _, _, _, _, _, _, _ int32) int32 {
	return -notPermitted
}
func (sealed) Proc_wait(_ *base.Module, _, _, _ int32) int32          { return -notPermitted }
func (sealed) Sock_getaddrinfo(_ *base.Module, _, _, _ int32) int32   { return -notPermitted }
func (sealed) Sock_socket(_ *base.Module, _, _ int32) int32           { return -notPermitted }
func (sealed) Sock_connect(_ *base.Module, _, _, _ int32) int32       { return -notPermitted }
func (sealed) Sock_accept(_ *base.Module, _, _, _ int32) int32        { return notPermitted }
func (sealed) Sock_recv(_ *base.Module, _, _, _, _, _, _ int32) int32 { return notPermitted }
func (sealed) Sock_send(_ *base.Module, _, _, _, _, _ int32) int32    { return notPermitted }
func (sealed) Sock_shutdown(_ *base.Module, _, _ int32) int32         { return notPermitted }

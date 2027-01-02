//go:build linux

package internal

// KilasFlow's addition, for a benchmark: one booted interpreter kept as an
// image, and instances that start from a private copy-on-write map of it.
//
// As WebAssembly runtimes do, an instance's memory lies at the start of a
// reservation as large as any address it can form, and what is past its
// ceiling is closed, so an access there is an error of the instance.

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"syscall"
	"unsafe"

	wasm2go "github.com/goccy/pythonwasm2go"
	"github.com/goccy/pythonwasm2go/base"
)

// reach is how far past its memory's start a guest's access can land.
const reach = 8<<30 + 64<<10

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
	fd, _, errno := syscall.Syscall(number, uintptr(unsafe.Pointer(&name[0])), 1, 0)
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
	return s, nil
}

// New makes an instance from the image.
func (s *Snapshot) New(opts InstanceOptions) (*Python, func(), error) {
	start, _, errno := syscall.Syscall6(syscall.SYS_MMAP, 0, reach, syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANON|syscall.MAP_NORESERVE, ^uintptr(0), 0)
	if errno != 0 {
		return nil, nil, fmt.Errorf("reserving the instance's addresses: %w", errno)
	}
	release := func() { _, _, _ = syscall.Syscall(syscall.SYS_MUNMAP, start, reach, 0) }
	if _, _, errno := syscall.Syscall6(syscall.SYS_MMAP, start, uintptr(s.sized), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_FIXED|syscall.MAP_NORESERVE, s.file.Fd(), 0); errno != 0 {
		release()
		return nil, nil, fmt.Errorf("mapping the image: %w", errno)
	}
	mem := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&start))), s.sized)
	// A fault becomes a panic, which the generated entry points recover.
	debug.SetPanicOnFault(true)
	m := &Module{}
	wasi := buildWASI(opts)
	p := &Python{m: m, wasi: wasi, h: s.h, asyncExcAddr: s.ae, breakerAddr: s.be, kbdInterruptObj: s.ko}
	m.g = wasm2go.NewFromSnapshot(wasi, envStubs{m: m}, wasmifyStubs{m: m}, mem, s.size, s.globals)
	// The slice's length is the guest's memory; what is mapped past it is room to grow.
	m.g.Memory = mem[:s.size]
	return p, func() { p.closed.Store(true); release() }, nil
}

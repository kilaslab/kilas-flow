// The race detector keeps its own notes beside Go's memory, which this would measure.
//go:build !race

package runmemory

import (
	"runtime"
	"runtime/debug"
	"syscall"
	"testing"
)

// What Go has, or gave back, is not taken for memory of others.
func TestMemoryBesideGo(t *testing.T) {
	is := func(when string, from, to int64) {
		t.Helper()
		if beside := besideGo() / mb; beside < from || beside > to {
			t.Errorf("%s there are %d MB beside Go's, want %d to %d", when, beside, from, to)
		}
	}
	own := besideGo() / mb
	func() {
		heap := make([]byte, 200*mb)
		for at := range heap {
			heap[at] = 1
		}
		is("with 200 MB in use", 0, own+10)
		runtime.KeepAlive(heap)
	}()
	debug.FreeOSMemory()
	is("after they were given back", 0, own+10)
	pages, err := syscall.Mmap(-1, 0, 100*mb, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	for at := range pages {
		pages[at] = 1
	}
	is("with 100 MB of somebody else's", 90, own+110)
	if err := syscall.Munmap(pages); err != nil {
		t.Fatal(err)
	}
	is("without them", 0, own+10)
	if Private("nobody") != 0 {
		t.Error("a process that is not there has memory")
	}
}

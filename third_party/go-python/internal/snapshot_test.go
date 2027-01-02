//go:build linux

package internal

import (
	"strings"
	"testing"

	wasm2go "github.com/goccy/pythonwasm2go"

	"github.com/goccy/go-python/fs"
)

// TestAccessPastTheMemory has the generated code read at every distance a 32-bit
// address can name, past what an instance was given and past 4 GiB. Each is an error of
// that instance; the next one is as good as ever.
func TestAccessPastTheMemory(t *testing.T) {
	files, err := fs.NewStdlibMemFS()
	if err != nil {
		t.Fatal(err)
	}
	options := InstanceOptions{StdlibDir: "/", FS: files}
	const ceiling = 64 << 20
	image, err := NewSnapshot(func() (*Python, error) { return New(options) }, ceiling)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []uint32{ceiling, ceiling + 1<<16, 1 << 30, 1<<31 - 8, 1 << 31, 3 << 30, 1<<32 - 1<<16} {
		p, discard, err := image.New(options)
		if err != nil {
			t.Fatal(err)
		}
		// The entry point reads the request at the address it is given.
		if _, err := wasm2go.Inv_0_10(p.m.g, int32(address), 1<<10); err == nil || !strings.Contains(err.Error(), "memory address") {
			t.Errorf("at %#x: %v, want an error of its memory", address, err)
		}
		discard()
	}
	p, discard, err := image.New(options)
	if err != nil {
		t.Fatal(err)
	}
	defer discard()
	if _, _, err := p.EvalOp(t.Context(), "1 + 1"); err != nil {
		t.Error(err)
	}
	if grown := uint64(cap(p.m.g.Memory)); grown != ceiling {
		t.Errorf("an instance can grow to %d bytes, want %d", grown, uint64(ceiling))
	}
}

package paced

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// slow is a reader that takes so many bytes a second. With a buffer, it takes
// that much at once whenever it is empty, as a proxy does.
type slow struct {
	http.ResponseWriter
	rate, buffer, got int64
	deadline          time.Time
}

func (*slow) Header() http.Header                       { return http.Header{} }
func (*slow) Flush()                                    {}
func (to *slow) SetWriteDeadline(until time.Time) error { to.deadline = until; return nil }

func (to *slow) Write(text []byte) (int, error) {
	const step = 1 << 10
	for sent := 0; sent < len(text); sent += step {
		if to.rate == 0 {
			time.Sleep(time.Until(to.deadline))
			return sent, os.ErrDeadlineExceeded
		}
		if to.buffer == 0 {
			time.Sleep(step * time.Second / time.Duration(to.rate))
		} else if to.got > 0 && to.got%to.buffer == 0 {
			time.Sleep(time.Duration(to.buffer) * time.Second / time.Duration(to.rate))
		}
		if !to.deadline.IsZero() && time.Now().After(to.deadline) {
			return sent, os.ErrDeadlineExceeded
		}
		to.got += int64(min(step, len(text)-sent))
	}
	return len(text), nil
}

func TestASlowReaderIsSentAllUnlessItsMemoryIsWanted(t *testing.T) {
	const size = 12 << 20
	for name, test := range map[string]struct {
		rate, buffer int64
		held, wanted bool
		all          bool
		took         time.Duration
	}{
		"slow, from a file":                {rate: 100 << 10, wanted: true, all: true, took: 2 * time.Minute},
		"slow, from memory":                {rate: 100 << 10, held: true, all: true, took: 2 * time.Minute},
		"slow, from memory that is wanted": {rate: 100 << 10, held: true, wanted: true, took: 33 * time.Second},
		"fast, from memory that is wanted": {rate: 1 << 20, held: true, wanted: true, all: true, took: 12 * time.Second},
		"behind a proxy, from memory":      {rate: 80 << 10, buffer: 2 << 20, held: true, all: true, took: 128 * time.Second},
		"takes nothing, from a file":       {took: time.Minute},
		"takes nothing, from memory":       {held: true, took: 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pool := runmemory.New(64<<20, false)
				held := pool.Reader()
				held.Hold(50 << 20)
				if test.wanted {
					run := pool.Account()
					go func() { _ = run.Take(t.Context(), runmemory.Ask{Data: 40 << 20}) }()
				}
				synctest.Wait()
				account := held
				if !test.held {
					account = nil
				}
				to, began := &slow{rate: test.rate, buffer: test.buffer}, time.Now()
				all := Send(to, strings.NewReader(strings.Repeat("x", size)), size, account)
				took := time.Since(began)
				if all != test.all || all != (to.got == size) {
					t.Errorf("sent all = %v, and the reader has %d of %d bytes", all, to.got, size)
				}
				if took > test.took+3*time.Second || took < test.took-5*time.Second {
					t.Errorf("it took %s, want about %s", took, test.took)
				}
				if to.deadline.IsZero() != all {
					t.Errorf("afterwards the connection has the deadline %v", to.deadline)
				}
				held.Close()
			})
		})
	}
}

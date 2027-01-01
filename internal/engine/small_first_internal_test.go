package engine

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

func TestWhenSmallRunsGoFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := &Service{}
		if of, _ := service.sooner(repository.ClaimOf{}); of.Sooner != nil {
			t.Error("a process without places asks for small runs")
		}
		service.places = newFastSlots(1)
		service.places.ran["small"] = time.Time{}
		if of, _ := service.sooner(repository.ClaimOf{}); !of.Any() {
			t.Error("small runs are asked for while no workflow has large ones")
		}
		service.places.ran["large"] = time.Now().Add(largeFor)
		if of, _ := service.sooner(repository.ClaimOf{Only: "run"}); of.Sooner != nil {
			t.Error("a claim of one run asks for others")
		}
		of, _ := service.sooner(repository.ClaimOf{Except: []string{"run"}})
		if !slices.Equal(of.Except, []string{"run"}) {
			t.Errorf("the claim leaves out %q", of.Except)
		}
		for _, at := range []struct {
			workflow string
			waited   time.Duration
			some     bool
		}{
			{"large", 0, true}, {"large", time.Minute - time.Millisecond, true}, {"large", time.Minute, false}, {"large", time.Hour, false},
			{"small", 0, false}, {"unknown", 0, false},
		} {
			which, some := of.Sooner(repository.QueuedRun{WorkflowID: at.workflow, Since: time.Now().Add(-at.waited)})
			if some != at.some {
				t.Errorf("small runs go before one of %s that waited %s: %t", at.workflow, at.waited, some)
			}
			if some && (!slices.Equal(which.NotOf, []string{"large"}) || !which.QueuedBy.Equal(time.Now().Add(-2*time.Second))) {
				t.Errorf("which runs: %+v", which)
			}
		}
	})
}

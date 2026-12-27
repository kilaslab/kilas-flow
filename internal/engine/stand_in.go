package engine

import (
	"fmt"
	"sync"
)

// standIns are workers beside the pool's, one for each whose run waits for another
// service without a place (see runPlace). The place is free, and somebody has to begin
// the next run of the queue on it.
type standIns struct {
	mu sync.Mutex
	// are is how many there are, and named how many there were, for their names: each
	// run under way has a worker of its own name, which its lease is under.
	are, named int
}

// standIn begins a worker, unless there are enough. It is called by a run under way, so
// that Drain waits for the worker as well.
func (service *Service) standIn() {
	if claiming := service.lifecycle.claimCtx; claiming == nil || claiming.Err() != nil {
		return
	}
	standIns := &service.standIns
	standIns.mu.Lock()
	defer standIns.mu.Unlock()
	if standIns.are >= service.places.outOf(workersPlace) {
		return
	}
	standIns.are++
	standIns.named++
	workerID := fmt.Sprintf("%s-in%d", service.workerID, standIns.named)
	service.workers.Add(1)
	go func() {
		defer service.workers.Done()
		service.worker(service.lifecycle.claimCtx, service.lifecycle.runCtx, workerID, service.standInLeaves)
	}()
}

// standInLeaves reports whether a stand-in that has no run now is one too many, and
// counts it as gone then.
func (service *Service) standInLeaves() bool {
	standIns := &service.standIns
	standIns.mu.Lock()
	defer standIns.mu.Unlock()
	if standIns.are <= service.places.outOf(workersPlace) {
		return false
	}
	standIns.are--
	return true
}

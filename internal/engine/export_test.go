package engine

import (
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// NewEvaluationServiceForTest builds a service holding only what the read-only
// evaluator reads: the run budget, the instance's clock zone and the
// allowlisted environment.
//
// The evaluator touches no store, no runner and no catalogue — its input is the
// record and the document the caller already holds — so a full service would
// only be a test that stubs four collaborators the code never calls.
func NewEvaluationServiceForTest(defaultTimeout time.Duration, timezone string, environment map[string]string) *Service {
	exposed := make(map[string]string, len(environment))
	for key, value := range environment {
		exposed[key] = value
	}
	return &Service{defaultTimeout: defaultTimeout, defaultTimezone: timezone, environment: exposed}
}

// SetCatalogForTest gives an evaluation service the catalogue it compiles a
// revision under, which is how it knows which output of a node another is
// connected to.
func (service *Service) SetCatalogForTest(catalog workflow.Catalog) {
	service.catalog = catalog
}

// SetClockForTest redirects the service's clock to now. The wait deadline is
// validated, swept and armed against it, so a test moves time instead of
// racing the wall clock and its deadlines stop flaking under load. Production
// leaves the field nil and reads time.Now through Service.clock.
func (service *Service) SetClockForTest(now func() time.Time) {
	service.now = now
}

// RoomAfterForTest has room made for a run that has waited for so long.
func RoomAfterForTest(after time.Duration) (restore func()) {
	before := roomAfter
	roomAfter = after
	return func() { roomAfter = before }
}

// WaitedForRoomForTest is how long the run has waited that waits for memory in the queue
// for longest, or 0.
func (service *Service) WaitedForRoomForTest() time.Duration {
	_, waited := service.shortage.longest()
	return waited
}

// TurnedAwayForTest has a run that is turned away start again for so long.
func TurnedAwayForTest(longest time.Duration) (restore func()) {
	before := turnedAwayFor
	turnedAwayFor = longest
	return func() { turnedAwayFor = before }
}

// StoreKeepsForTest has a write that alone fails tried for so long.
func StoreKeepsForTest(longest time.Duration) (restore func()) {
	before := storeKeeps
	storeKeeps = longest
	return func() { storeKeeps = before }
}

// TurnedAwayKnownForTest is of how many runs the service knows that they were.
func (service *Service) TurnedAwayKnownForTest() int {
	service.turnedAway.mu.Lock()
	defer service.turnedAway.mu.Unlock()
	return len(service.turnedAway.runs)
}

// TurnedAwayNeedForTest is how much a run needs room for that was turned away.
func (service *Service) TurnedAwayNeedForTest(id string) int64 { return service.turnedAway.of(id).need }

// PutBackForTest is how many runs the service knows that it put back.
func (service *Service) PutBackForTest() int {
	service.shortage.mu.Lock()
	defer service.shortage.mu.Unlock()
	return len(service.shortage.runs)
}

// StandsForTest says which runs it put back and what it knows of them, and who has places.
func (service *Service) StandsForTest() string {
	var said strings.Builder
	service.shortage.mu.Lock()
	for id, run := range service.shortage.runs {
		told := "not told of room"
		if !run.told.IsZero() {
			told = fmt.Sprintf("told of room %s ago", time.Since(run.told).Round(time.Millisecond))
		}
		fmt.Fprintf(&said, "%s was put back %s ago, needs %d KB, %s. ", id, time.Since(run.since).Round(time.Millisecond), run.need>>10, told)
	}
	service.shortage.mu.Unlock()
	if service.places != nil {
		service.places.mu.Lock()
		fmt.Fprintf(&said, "%d places are free, %d are kept for none. ", service.places.free, service.places.away)
		service.places.mu.Unlock()
	}
	return said.String()
}

// SetTimerForTest replaces the scheduler wait suspensions arm their exact
// deadline wake-up with. The test then fires that wake-up itself, so the
// property "the deadline requeues the execution" is proven without a
// wall-clock latency margin. Production leaves the field nil for
// time.AfterFunc.
func (service *Service) SetTimerForTest(afterFunc func(time.Duration, func()) *time.Timer) {
	service.waitTimers.afterFunc = afterFunc
}

// DrainBegunForTest is closed once Drain has stopped the pool claiming. A test
// that must act inside the drain window — release a run, queue another — waits
// on it instead of guessing how long Drain takes to get going.
func (service *Service) DrainBegunForTest() <-chan struct{} {
	return service.lifecycle.drainBegun()
}

// SetMaxPollPassesForTest lowers how often a loop through a Wait may go round
// in one execution, so a test reaches the cap in a handful of passes. It
// returns a function that restores the default.
func SetMaxPollPassesForTest(limit int) func() {
	previous := maxPollPasses
	maxPollPasses = limit
	return func() { maxPollPasses = previous }
}

// AgeLeasesForTest makes every lease this process holds read as last renewed
// age earlier, which is what the process finds after it was suspended for that
// long.
func (service *Service) AgeLeasesForTest(age time.Duration) {
	service.heartbeatsMu.Lock()
	defer service.heartbeatsMu.Unlock()
	for beat := range service.heartbeats {
		beat.mu.Lock()
		beat.until = beat.until.Add(-age)
		beat.mu.Unlock()
	}
}

// PageQuestion is what a hosted page asks, as a waiting run reports it.
var PageQuestion = pageQuestion

// UnmarshalCheckpointForTest reads a stored checkpoint as a resume does.
func UnmarshalCheckpointForTest(raw []byte) (Checkpoint, error) {
	return unmarshalCheckpoint(raw)
}

// StandInsForTest is how many workers stand in for others now.
func (service *Service) StandInsForTest() int {
	service.standIns.mu.Lock()
	defer service.standIns.mu.Unlock()
	return service.standIns.are
}

// ReusableOutputsForTest is reusableOutputs.
var ReusableOutputsForTest = reusableOutputs

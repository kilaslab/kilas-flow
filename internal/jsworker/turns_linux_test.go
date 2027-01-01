package jsworker

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

const endless = "for (;;) {}"

func (pool *testPool) start(t *testing.T, tenant, source string, limit time.Duration) <-chan error {
	over := make(chan error, 1)
	go func() {
		_, err := pool.Run(t.Context(), jsrun.Task{Source: source, Tenant: tenant, Limits: jsrun.Limits{Timeout: limit}})
		over <- err
	}()
	return over
}

func (pool *testPool) inLine(count int) func() bool {
	return func() bool {
		pool.running.mu.Lock()
		defer pool.running.mu.Unlock()
		return len(pool.running.line) == count
	}
}

// A tenant with many scripts that never end kept everybody else's waiting until all of
// them had reached their time limit. Now another tenant's script begins once those that
// run have done so for a while.
func TestATenantsEndlessScriptsDoNotHoldUpAnother(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 2})
	const limit = 3 * time.Second
	var greedy []<-chan error
	for range 8 {
		greedy = append(greedy, pool.start(t, "greedy", endless, limit))
	}
	until(t, "the line", pool.inLine(6))
	for range 3 {
		began := time.Now()
		if err := <-pool.start(t, "small", "return items", limit); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > settled+limit/3 {
			t.Errorf("another tenant's small script waited %v", took)
		}
	}
	for _, over := range greedy {
		if err := <-over; !errors.Is(err, jsrun.ErrTimeLimit) {
			t.Errorf("an endless script: %v, want its time limit", err)
		}
	}
}

// A slot goes to the tenant with the fewest scripts at work, and among those to the one
// that has waited longest. The slot beside the others is one, and for a tenant with
// nothing at work.
func TestTenantsTakeTurns(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 2})
	places := map[string]*place{}
	names := []string{"a1", "a2", "a3", "a4", "b1", "b2", "c1"}
	for _, name := range names {
		places[name] = pool.newPlace(t.Context(), name[:1])
	}
	// begun are those that begin now, each asked again until none does.
	begun := func() (begun []string) {
		for again := true; again; {
			again = false
			for _, name := range names {
				if at := slices.Index(pool.running.line, places[name]); at < 0 {
					continue
				}
				if begins, _ := pool.running.begin(places[name]); begins {
					begun, again = append(begun, name), true
				}
			}
		}
		return begun
	}
	expect := func(when string, want ...string) {
		t.Helper()
		if got := begun(); !slices.Equal(got, want) {
			t.Errorf("%s %v begin, want %v", when, got, want)
		}
	}
	for index, name := range names {
		if begins, _ := pool.running.begin(places[name]); begins != (index < 2) {
			t.Fatalf("%s begins: %v", name, begins)
		}
	}
	old := func(name string) { pool.running.places[places[name]] = time.Now().Add(-settled) }

	old("a1")
	expect("while one of them is new")
	old("a2")
	expect("once both have run for a while", "b1")
	old("b1")
	expect("with a third beside them")
	pool.running.end(places["a1"])
	expect("while as many run as may", "c1")
	pool.running.end(places["c1"])
	pool.running.end(places["a2"])
	expect("with one of b at work and none of a", "a3")
	pool.running.end(places["b1"])
	expect("with one of a at work", "b2")
	pool.running.end(places["a3"])
	expect("alone in line", "a4")
	pool.running.end(places["b2"])
	pool.running.end(places["a4"])
	if len(pool.running.places) != 0 || len(pool.running.atWork) != 0 || len(pool.running.line) != 0 {
		t.Errorf("left behind: %d at work, %v, %d in line", len(pool.running.places), pool.running.atWork, len(pool.running.line))
	}
}

// What a large script held is expected of its tenant's next ones, and of those of a tenant
// that nothing is known of. For a minute it kept all tenants' scripts waiting for any one
// that ran.
func TestALargeScriptIsNotExpectedOfATenantWithSmallOnes(t *testing.T) {
	gojaOnly(t, "the sizes are its; both begin alike")
	pool := newTestPool(t, Options{MaxConcurrent: 2})
	runmemory.Container(1000 * mb)
	t.Cleanup(func() { runmemory.Container(0) })
	pool.running.held("large", 900*mb)
	pool.running.held("small", 30*mb)
	const limit = 3 * time.Second
	first := pool.start(t, "large", endless, limit)
	until(t, "the first script", func() bool { return pool.running.count() == 1 })
	second := pool.start(t, "large", "return items", limit)
	until(t, "the line", pool.inLine(1))
	if err := <-pool.start(t, "small", "return items", limit); err != nil {
		t.Fatal(err)
	}
	unknown := pool.start(t, "unknown", "return items", limit)
	until(t, "the line", pool.inLine(2))
	if running := pool.running.count(); running != 1 {
		t.Fatalf("%d scripts run, want only the large one: the one that is small is over, and the others wait for room", running)
	}
	<-first
	for _, over := range []<-chan error{second, unknown} {
		if err := <-over; err != nil {
			t.Error(err)
		}
	}
}

// Of many tenants only those with a script lately are kept.
func TestTenantsWithoutAScriptAreForgotten(t *testing.T) {
	running := newRunning(1)
	long := time.Now().Add(-2 * rememberedFor)
	for index := range mostKnown {
		running.tenants[strconv.Itoa(index)] = scripts{at: long, last: long}
	}
	running.held("new", mb)
	if len(running.tenants) != 1 {
		t.Errorf("%d tenants are known, want the one with a script", len(running.tenants))
	}
}

// A script that comes back from a wait for memory goes before all others, but does not
// keep them from the slot beside those of its own tenant, which it can't have.
func TestAScriptThatComesBackLeavesTheSlotBesideToOthers(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 2})
	take := func(tenant string) *place {
		t.Helper()
		place := pool.newPlace(t.Context(), tenant)
		if !place.take() {
			t.Fatal("it does not begin")
		}
		return place
	}
	away := take("greedy")
	back := away.leave()
	first, second := take("greedy"), take("greedy")
	returned := make(chan struct{})
	go func() { back(); close(returned) }()
	until(t, "the line", pool.inLine(1))
	began := time.Now()
	small := take("small")
	if took := time.Since(began); took > 3*settled {
		t.Errorf("another tenant's script waited %v", took)
	}
	waits := pool.newPlace(t.Context(), "small")
	gone := make(chan bool, 1)
	go func() { gone <- waits.take() }()
	until(t, "the line", pool.inLine(2))
	small.done()
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the other tenant's next script does not begin")
	}
	// A slot that comes free is its own, however many others wait.
	waits.done()
	third := pool.newPlace(t.Context(), "new")
	pool.running.mu.Lock()
	pool.running.places[second] = time.Now().Add(time.Hour) // Nobody gets the slot beside them.
	pool.running.mu.Unlock()
	go func() { gone <- third.take() }()
	until(t, "the line", pool.inLine(2))
	first.done()
	<-returned
	second.done()
	away.done()
	<-gone
	third.done()
}

package kafkaclient

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// cluster is a Kafka cluster a test talks to: the library author's in-memory
// one, which every run has, or the broker KILASFLOW_TEST_KAFKA_BROKERS names.
type cluster struct{ *kafkatest.Cluster }

// onClusters runs a test on both kinds. The in-memory one is a second reading of
// the protocol by the same author; the real one is the judge.
func onClusters(t *testing.T, run func(t *testing.T, on *cluster)) {
	t.Helper()
	t.Run("in memory", func(t *testing.T) {
		t.Parallel()
		run(t, fakeCluster(t))
	})
	t.Run("broker", func(t *testing.T) {
		t.Parallel()
		run(t, &cluster{kafkatest.Start(t)})
	})
}

func fakeCluster(t *testing.T, options ...kfake.Opt) *cluster {
	t.Helper()
	return newCluster(t, strings.Join(startFake(t, options...).ListenAddrs(), ","))
}

func startFake(t *testing.T, options ...kfake.Opt) *kfake.Cluster {
	t.Helper()
	fake, err := kfake.NewCluster(append([]kfake.Opt{kfake.NumBrokers(3)}, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Close)
	return fake
}

func newCluster(t *testing.T, brokers string, options ...kgo.Opt) *cluster {
	t.Helper()
	return &cluster{kafkatest.Open(t, brokers, options...)}
}

func settingsFor(brokers string) Settings {
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	return Settings{Brokers: brokers, Policy: policy}
}

func (on *cluster) settings() Settings { return settingsFor(on.Brokers) }

// taker is a store that remembers what it was given.
type taker struct {
	mu       sync.Mutex
	took     map[int32][]string
	offsets  map[int32][]int64
	total    int
	before   func(record *kgo.Record) error
	finished time.Time
	// forget keeps only the offsets, for records that are large.
	forget bool
}

func newTaker() *taker {
	return &taker{took: map[int32][]string{}, offsets: map[int32][]int64{}}
}

func (taker *taker) store(_ context.Context, record *kgo.Record) error {
	if taker.before != nil {
		if err := taker.before(record); err != nil {
			return err
		}
	}
	taker.mu.Lock()
	defer taker.mu.Unlock()
	if !taker.forget {
		taker.took[record.Partition] = append(taker.took[record.Partition], string(record.Value))
	}
	taker.offsets[record.Partition] = append(taker.offsets[record.Partition], record.Offset)
	taker.total++
	taker.finished = time.Now()
	return nil
}

func (taker *taker) count() int {
	taker.mu.Lock()
	defer taker.mu.Unlock()
	return taker.total
}

func (taker *taker) of(partition int32) []string {
	taker.mu.Lock()
	defer taker.mu.Unlock()
	return slices.Clone(taker.took[partition])
}

// consuming is a Consume that runs until stop, or until it fails.
type consuming struct {
	t         *testing.T
	cancel    context.CancelFunc
	connected chan struct{}
	done      chan struct{}
	err       error
}

func begin(t *testing.T, settings Settings, subscription Subscription, store func(context.Context, *kgo.Record) error, times ...timing) *consuming {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	running := &consuming{t: t, cancel: cancel, connected: make(chan struct{}), done: make(chan struct{})}
	subscription.Connected = func() { close(running.connected) } // a second call panics
	pace := defaultTiming
	if len(times) > 0 {
		pace = times[0]
	}
	go func() {
		defer close(running.done)
		running.err = consume(ctx, settings, subscription, store, pace)
	}()
	t.Cleanup(func() { cancel(); <-running.done })
	return running
}

func (running *consuming) up() *consuming {
	running.t.Helper()
	select {
	case <-running.connected:
	case <-running.done:
		running.t.Fatalf("the subscription ended before it stood: %v", running.err)
	case <-time.After(40 * time.Second):
		running.t.Fatal("the subscription does not stand")
	}
	return running
}

func (running *consuming) stop() {
	running.t.Helper()
	running.cancel()
	if err := running.failed(); err != nil {
		running.t.Fatalf("Consume after its context ended = %v, want nil", err)
	}
}

func (running *consuming) failed() error {
	running.t.Helper()
	select {
	case <-running.done:
	case <-time.After(60 * time.Second):
		running.t.Fatal("Consume does not come back")
	}
	return running.err
}

var errStop = errors.New("the database is away")

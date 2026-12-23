package kafkaclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const testLimit = 64 << 10

func upTo(bytes int64) safehttp.Policy { return safehttp.Policy{MaxResponseBytes: bytes} }

// compressing writes to a cluster in one codec.
func compressing(t *testing.T, on *cluster, codec kgo.CompressionCodec) *cluster {
	return newCluster(t, on.Brokers, kgo.ProducerBatchCompression(codec), kgo.MaxProduceRequestsInflightPerBroker(1))
}

func TestARecordOverTheLimitEndsTheSubscriptionAndNamesItself(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		for name, test := range map[string]struct {
			bytes int
			codec kgo.CompressionCodec
			// says is what the error names besides topic, partition and offset.
			says string
		}{
			"a little":                       {testLimit + 1, kgo.NoCompression(), "65536"},
			"more than one answer may have":  {30 * testLimit, kgo.NoCompression(), "holds a batch of more than 1179648 bytes"},
			"compressed, and a little":       {testLimit + 1, kgo.GzipCompression(), "65536"},
			"compressed to next to nothing":  {100 * testLimit, kgo.ZstdCompression(), "262144"},
			"compressed with lz4":            {100 * testLimit, kgo.Lz4Compression(), "262144"},
			"compressed with snappy":         {10 * testLimit, kgo.SnappyCompression(), "262144"},
			"more than one answer, and gzip": {100 * testLimit, kgo.GzipCompression(), "262144"},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				on := newCluster(t, on.Brokers)
				topic, group := on.Topic(2, "max.message.bytes", "10000000"), kafkatest.Unique("group")
				on.Send(topic, 1, 0, 3)
				compressing(t, on, test.codec).Produce(&kgo.Record{Topic: topic, Partition: 1, Value: bytes.Repeat([]byte("0"), test.bytes)})
				settings := on.settings()
				settings.Policy.MaxResponseBytes = testLimit
				taker := newTaker()
				subscription := Subscription{Topic: topic, Group: group, FromBeginning: true}
				err := begin(t, settings, subscription, taker.store).failed()
				if err == nil {
					t.Fatal("the record was passed over")
				}
				for _, part := range []string{topic, "partition 1", "offset 3", test.says} {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("the error does not say %q: %v", part, err)
					}
				}
				if got := taker.count(); got != 3 {
					t.Errorf("%d records before it were stored, want 3", got)
				}
				if got := on.Committed(group, topic, 1); got != 3 {
					t.Errorf("committed %d, want 3: the record stays with the broker", got)
				}
			})
		}
	})
}

// Every batch is within its bound and small on the wire, and all of them
// together would be forty times what the client may hold.
func TestBatchesThatExpandTogetherAreHeldToOneBound(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(3), kafkatest.Unique("group")
		writer := compressing(t, on, kgo.ZstdCompression())
		const batches = 40
		for partition := range int32(3) {
			for range batches {
				// As one batch of three records each.
				value := bytes.Repeat([]byte("0"), testLimit-100)
				writer.Produce(&kgo.Record{Topic: topic, Partition: partition, Value: value},
					&kgo.Record{Topic: topic, Partition: partition, Value: value}, &kgo.Record{Topic: topic, Partition: partition, Value: value})
			}
		}
		settings := on.settings()
		settings.Policy.MaxResponseBytes = testLimit
		ctx, end := context.WithCancelCause(context.Background())
		taker := newTaker()
		m := &member{subscription: Subscription{Topic: topic, Group: group, FromBeginning: true}, limits: limitsFor(settings.Policy),
			store: taker.store, timing: defaultTiming, end: end, stored: map[int32]kgo.EpochOffset{}, positions: map[int32]int64{}}
		if err := m.join(settings); err != nil {
			t.Fatal(err)
		}
		defer m.leave(context.Background())
		peak, held := int64(0), func() int64 {
			m.expander.mu.Lock()
			defer m.expander.mu.Unlock()
			return m.expander.used
		}
		for deadline := time.Now().Add(60 * time.Second); taker.count() < 9*batches; {
			if ctx.Err() != nil || time.Now().After(deadline) {
				t.Fatalf("%d of %d records: %v", taker.count(), 9*batches, context.Cause(ctx))
			}
			m.poll(ctx, time.Second)
			peak = max(peak, held())
			m.storePending(ctx)
		}
		if peak == 0 || peak > m.limits.expanded {
			t.Errorf("held %d bytes at once, want more than nothing and at most %d", peak, m.limits.expanded)
		}
		for partition := range int32(3) {
			for index, offset := range taker.offsets[partition] {
				if offset != int64(index) {
					t.Fatalf("partition %d: offset %d at place %d", partition, offset, index)
				}
			}
		}
		kafkatest.Eventually(t, "everything let go of", func() bool { return held() == 0 })
	})
}

func TestTheExpanderCountsRecordsAndLetsGoOfThem(t *testing.T) {
	t.Parallel()
	limits := limitsFor(upTo(testLimit))
	expander, err := newExpander(limits)
	if err != nil {
		t.Fatal(err)
	}
	encoder, _ := zstd.NewWriter(nil)
	pack := func(payload []byte) []byte { return encoder.EncodeAll(payload, nil) }

	// A record of seven bytes costs the library many times that.
	tiny := bytes.Repeat([]byte{12, 0, 0, 0, 1, 1, 0}, 20000)
	if got := countRecords(tiny); got != 20000 {
		t.Fatalf("countRecords = %d, want 20000", got)
	}
	if _, err := expander.Decompress(pack(tiny), kgo.CodecZstd); !errors.Is(err, kgo.ErrMaxDecompress) {
		t.Errorf("140 kB of the smallest records = %v, want them refused for good", err)
	}
	text := append(binary.AppendVarint(nil, 200000), make([]byte, 200000)...)
	first, err := expander.Decompress(pack(text), kgo.CodecZstd)
	if err != nil || len(first) != len(text) {
		t.Fatalf("Decompress = %d bytes, %v", len(first), err)
	}
	second, err := expander.Decompress(pack(text), kgo.CodecZstd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expander.Decompress(pack(text), kgo.CodecZstd); !errors.Is(err, errExpanded) || errors.Is(err, kgo.ErrMaxDecompress) {
		t.Errorf("a third batch = %v, want it to wait", err)
	}
	expander.PutDecompressBytes(first[:cap(first)])
	third, err := expander.Decompress(pack(text), kgo.CodecZstd)
	if err != nil {
		t.Errorf("after the first was let go of = %v", err)
	}
	expander.PutDecompressBytes(second)
	expander.PutDecompressBytes(third)
	if expander.used != 0 || len(expander.held) != 0 {
		t.Errorf("%d bytes are still counted", expander.used)
	}
	if _, err := expander.Decompress(pack(make([]byte, 300)), kgo.CodecZstd); !errors.Is(err, errOldFormat) {
		t.Errorf("an old message set = %v", err)
	}
	for _, broken := range [][]byte{{1}, {0xff, 0xff, 0xff, 0xff, 0xff}, {0x80}, {200, 1, 0}} {
		if got := countRecords(broken); got != 0 {
			t.Errorf("countRecords(%v) = %d", broken, got)
		}
	}
}

func TestTheLimitsFollowTheDeploymentsAndStayInRange(t *testing.T) {
	t.Parallel()
	for _, bytes := range []int64{0, 1, 1000, 8 << 20, 100 << 20, 1 << 40} {
		settings := Settings{Brokers: "kafka.example:9092", Policy: upTo(bytes)}
		options, _, err := limitsFor(settings.Policy).options()
		if err != nil {
			t.Fatal(err)
		}
		opened, err := open(settings, options...)
		if err != nil {
			t.Errorf("a limit of %d: %v", bytes, err)
			continue
		}
		opened.Close()
	}
	if got := fmt.Sprint(limitsFor(upTo(0))); got != "{8388608 17825792 2097152 262144 33554432 67108864}" {
		t.Errorf("the default limits are %s", got)
	}
}

package kafkaclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"log/slog"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
	"github.com/kilaslab/kilas-flow/internal/panics"
)

const (
	testLimit = 64 << 10
	// testBatch is what a compressed batch may expand to with that limit.
	testBatch = 4*testLimit + (12 << 20)
)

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
			"more than one answer may have":  {30 * testLimit, kgo.NoCompression(), "has more than 1179648 bytes"},
			"compressed, and a little":       {testLimit + 1, kgo.GzipCompression(), "65536"},
			"compressed to next to nothing":  {testBatch + 1, kgo.ZstdCompression(), "expand to 12845056 bytes"},
			"compressed with lz4":            {testBatch + 1, kgo.Lz4Compression(), "expand to 12845056 bytes"},
			"compressed with snappy":         {10 * testLimit, kgo.SnappyCompression(), "65536"},
			"more than one answer, and gzip": {testBatch + 1, kgo.GzipCompression(), "expand to 12845056 bytes"},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				on := newCluster(t, on.Brokers)
				topic, group := on.Topic(2, "max.message.bytes", "20000000"), kafkatest.Unique("group")
				on.Send(topic, 1, 0, 3)
				compressing(t, on, test.codec).Produce(&kgo.Record{Topic: topic, Partition: 1, Value: bytes.Repeat([]byte("0"), test.bytes)})
				settings := on.settings()
				settings.MaxRecord = testLimit
				taker := newTaker()
				subscription := Subscription{Topic: topic, Group: group, FromBeginning: true}
				err := begin(t, settings, subscription, taker.store).failed()
				if err == nil {
					t.Fatal("the record was passed over")
				}
				for _, part := range []string{topic, "partition 1", "offset 3", test.says, "webhook.max_body_bytes"} {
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
// together would be many times what the client may hold.
func TestBatchesThatExpandTogetherAreHeldToOneBound(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		topic, group := on.Topic(3), kafkatest.Unique("group")
		writer := newCluster(t, on.Brokers, kgo.ProducerBatchCompression(kgo.ZstdCompression()), kgo.ProducerBatchMaxBytes(1<<20), kgo.ProducerLinger(10*time.Millisecond))
		const batches, records = 8, 160
		value := bytes.Repeat([]byte("0"), testLimit-100)
		for partition := range int32(3) {
			for range batches {
				batch := []*kgo.Record{}
				for range records {
					batch = append(batch, &kgo.Record{Topic: topic, Partition: partition, Value: value})
				}
				writer.Produce(batch...)
			}
		}
		settings := on.settings()
		settings.Logger, settings.MaxRecord = slog.New(slog.DiscardHandler), testLimit
		ctx, end := context.WithCancelCause(context.Background())
		taker := newTaker()
		taker.forget = true
		m := newMember(settings, Subscription{Topic: topic, Group: group, FromBeginning: true}, start{offsets: map[int32]int64{0: 0, 1: 0, 2: 0}}, taker.store, defaultTiming, end)
		if err := m.join(ctx); err != nil {
			t.Fatal(err)
		}
		defer m.leave()
		peak := int64(0)
		const all = 3 * batches * records
		for deadline := time.Now().Add(90 * time.Second); taker.count() < all; {
			if ctx.Err() != nil || time.Now().After(deadline) {
				t.Fatalf("%d of %d records: %v", taker.count(), all, context.Cause(ctx))
			}
			m.poll(ctx, time.Second)
			peak = max(peak, m.client.gate.purse.held())
			m.storePending(ctx)
			m.client.gate.stored()
		}
		if peak < testBatch/2 || peak > m.limits.held {
			t.Errorf("held %d bytes at once, want some batches and at most %d", peak, m.limits.held)
		}
		for partition := range int32(3) {
			for index, offset := range taker.offsets[partition] {
				if offset != int64(index) {
					t.Fatalf("partition %d: offset %d at place %d", partition, offset, index)
				}
			}
		}
		kafkatest.Eventually(t, "everything let go of", func() bool {
			m.poll(ctx, 10*time.Millisecond)
			m.client.gate.stored()
			// What is left are answers that say there is nothing new.
			return m.client.gate.purse.held() < 10_000
		})
	})
}

// The smallest records a producer can write are two hundred bytes each once they
// are read. Many partitions full of them are read a little at a time, and all.
func TestVeryManySmallRecordsAreReadWithinTheBound(t *testing.T) {
	const partitions, each = 10, 120_000
	// One after the other: this measures the whole process.
	for name, on := range map[string]func(*testing.T) *cluster{
		"in memory": func(t *testing.T) *cluster { return fakeCluster(t) },
		"broker":    func(t *testing.T) *cluster { return &cluster{kafkatest.Start(t)} },
	} {
		t.Run(name, func(t *testing.T) {
			on := on(t)
			topic, group := on.Topic(partitions), kafkatest.Unique("group")
			writer := newCluster(t, on.Brokers, kgo.ProducerBatchMaxBytes(1<<20), kgo.MaxBufferedRecords(2*each), kgo.ProducerLinger(100*time.Millisecond))
			for partition := range int32(partitions) {
				records := make([]kgo.Record, each)
				batch := make([]*kgo.Record, each)
				for index := range records {
					records[index].Topic, records[index].Partition = topic, partition
					batch[index] = &records[index]
				}
				writer.Produce(batch...)
			}
			writer.Admin.Close()
			settings := on.settings()
			heap := watchHeap()
			var count atomic.Int64
			hold := time.Now().Add(2 * time.Second)
			running := begin(t, settings, Subscription{Topic: topic, Group: group, FromBeginning: true}, func(context.Context, *kgo.Record) error {
				// Long enough for every broker to have answered.
				time.Sleep(time.Until(hold))
				count.Add(1)
				return nil
			})
			kafkatest.Eventually(t, "every record", func() bool { return count.Load() >= partitions*each })
			running.stop()
			heap.within(t, 4*limitsFor(0).held)
		})
	}
}

// heapWatch measures what a test makes the process hold.
type heapWatch struct {
	before, peak uint64
	stop         chan struct{}
	done         chan struct{}
}

func watchHeap() *heapWatch {
	watch := &heapWatch{stop: make(chan struct{}), done: make(chan struct{})}
	var stats runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&stats)
	watch.before = stats.HeapInuse
	go func() {
		defer close(watch.done)
		for {
			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)
			watch.peak = max(watch.peak, stats.HeapInuse)
			select {
			case <-watch.stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	return watch
}

// within ends the watch. The bound has to leave room for what is garbage and not
// collected yet, which is as much again as what is held.
func (watch *heapWatch) within(t *testing.T, most int64) {
	t.Helper()
	close(watch.stop)
	<-watch.done
	grown := int64(watch.peak) - int64(watch.before)
	t.Logf("the heap grew by %d MiB", grown>>20)
	if grown > most {
		t.Errorf("the heap grew by %d MiB, want at most %d", grown>>20, most>>20)
	}
}

// rawBatch is a batch as a broker sends it, which claims to have so many records.
func rawBatch(first int64, claimed int32, codec int16, records []byte) []byte {
	batch := kmsg.RecordBatch{
		FirstOffset: first, PartitionLeaderEpoch: -1, Magic: 2, Attributes: codec, LastOffsetDelta: max(claimed-1, 0),
		FirstTimestamp: 1, MaxTimestamp: 1, ProducerID: -1, ProducerEpoch: -1, FirstSequence: -1, NumRecords: claimed, Records: records,
	}
	batch.Length = int32(len(records) + 49)
	raw := batch.AppendTo(nil)
	binary.BigEndian.PutUint32(raw[17:], crc32.Checksum(raw[21:], crc32.MakeTable(crc32.Castagnoli)))
	return raw
}

// rawRecord is a record without key and value, with so many empty headers.
func rawRecord(headers int) []byte {
	body := binary.AppendVarint([]byte{0, 0, 0, 1, 1}, int64(headers))
	body = append(body, make([]byte, 2*headers)...)
	return append(binary.AppendVarint(nil, int64(len(body))), body...)
}

func zstdOf(records []byte) []byte {
	encoder, _ := zstd.NewWriter(nil)
	return encoder.EncodeAll(records, nil)
}

const codecZstd = 4

// answeringWith is a cluster of one broker that answers every fetch with batches
// of the test's own, from the one on that holds the offset it was asked for.
func answeringWith(t *testing.T, all []byte) (*cluster, string) {
	t.Helper()
	fake := startFake(t, kfake.NumBrokers(1))
	on := newCluster(t, strings.Join(fake.ListenAddrs(), ","))
	topic := on.Topic(1)
	fake.ControlKey(int16(kmsg.Fetch), func(request kmsg.Request) (kmsg.Response, error, bool) {
		fake.KeepControl()
		asked := request.(*kmsg.FetchRequest)
		if len(asked.Topics) == 0 {
			return nil, nil, false
		}
		response := asked.ResponseKind().(*kmsg.FetchResponse)
		found := kmsg.NewFetchResponseTopic()
		found.Topic, found.TopicID = asked.Topics[0].Topic, asked.Topics[0].TopicID
		partition := kmsg.NewFetchResponseTopicPartition()
		batches := all
		for batch := nextBatch(batches); batch != nil && batch[16] == 2; batch = nextBatch(batches) {
			last := int64(binary.BigEndian.Uint64(batch)) + int64(binary.BigEndian.Uint32(batch[23:]))
			if last >= asked.Topics[0].Partitions[0].FetchOffset {
				break
			}
			batches = batches[len(batch):]
		}
		partition.HighWatermark, partition.LastStableOffset, partition.RecordBatches = 1<<40, 1<<40, batches
		found.Partitions = append(found.Partitions, partition)
		response.Topics = append(response.Topics, found)
		return response, nil, true
	})
	return on, topic
}

// What a cluster sends is a few kilobytes, and what the library would make of it
// hundreds of megabytes or some gigabytes.
func TestABatchThatIsMostlyClaimsIsRefusedAndNamed(t *testing.T) {
	four := func(batch func(first int64) []byte) (batches []byte) {
		for first := range int64(4) {
			batches = append(batches, batch(first)...)
		}
		return batches
	}
	manyHeaders := zstdOf(rawRecord(6_000_000))
	oneLong := zstdOf(append(binary.AppendVarint(nil, 15<<20), make([]byte, 15<<20)...))
	for name, test := range map[string]struct {
		batches []byte
		says    string
	}{
		"headers in a compressed batch": {four(func(first int64) []byte { return rawBatch(first, 1, codecZstd, manyHeaders) }),
			"may have 4096 headers"},
		"headers in a batch that is not": {rawBatch(0, 1, 0, rawRecord(1_000_000)),
			"holds a record with 1000000 headers"},
		"records that are not there": {four(func(first int64) []byte { return rawBatch(first, 1<<30, codecZstd, oneLong) }),
			"holds 1073741824 records"},
		"records of seven bytes": {rawBatch(0, 400_000, 0, bytes.Repeat(rawRecord(0), 400_000)),
			"holds 400000 records"},
		"the format of old brokers": {oldMessage(3), "in the format Kafka used before version 0.11"},
	} {
		t.Run(name, func(t *testing.T) {
			on, topic := answeringWith(t, test.batches)
			heap := watchHeap()
			err := begin(t, on.settings(), Subscription{Topic: topic, Group: "g", FromBeginning: true}, newTaker().store).failed()
			heap.within(t, 4*limitsFor(0).held)
			var stuck *RecordError
			if !errors.As(err, &stuck) || stuck.Partition != 0 || stuck.Topic != topic {
				t.Fatalf("Consume = %v, want it to name the place", err)
			}
			for _, part := range []string{"offset 0", test.says, "move the consumer group to offset "} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("the error does not say %q: %v", part, err)
				}
			}
		})
	}
}

// oldMessage is a message of the format before Kafka 0.11 that holds others,
// compressed.
func oldMessage(codec int8) []byte {
	message := kmsg.MessageV1{Magic: 1, Attributes: codec, Value: []byte("compressed messages")}
	message.MessageSize = int32(len(message.AppendTo(nil)) - 12)
	raw := message.AppendTo(nil)
	binary.BigEndian.PutUint32(raw[12:], crc32.ChecksumIEEE(raw[16:]))
	return raw
}

// Records before the batch that is refused are stored, and the ones of other
// partitions in the same answer.
func TestABatchThatIsRefusedDoesNotTakeTheOnesBeforeItAlong(t *testing.T) {
	t.Parallel()
	batches := append(rawBatch(0, 2, 0, append(rawRecord(0), []byte{14, 0, 0, 2, 1, 2, 'x', 0}...)), rawBatch(2, 1, 0, rawRecord(maxHeaders+1))...)
	on, topic := answeringWith(t, batches)
	taker := newTaker()
	err := begin(t, on.settings(), Subscription{Topic: topic, Group: "g", FromBeginning: true}, taker.store).failed()
	if err == nil || !strings.Contains(err.Error(), "at offset 2") || !strings.Contains(err.Error(), "to offset 3") {
		t.Errorf("Consume = %v, want it to name offset 2", err)
	}
	if got := taker.offsets[0]; !slices.Equal(got, []int64{0, 1}) {
		t.Errorf("stored offsets %v, want 0 and 1", got)
	}
	if got := on.Committed("g", topic, 0); got != 2 {
		t.Errorf("committed %d, want 2", got)
	}
}

// aboutItself makes a cluster name so many brokers, and partitions of every
// topic.
func aboutItself(fake *kfake.Cluster, brokers, partitions int) {
	host, port, _ := net.SplitHostPort(fake.ListenAddrs()[0])
	number, _ := strconv.Atoi(port)
	fake.ControlKey(int16(kmsg.Metadata), func(request kmsg.Request) (kmsg.Response, error, bool) {
		fake.KeepControl()
		asked := request.(*kmsg.MetadataRequest)
		response := asked.ResponseKind().(*kmsg.MetadataResponse)
		for id := range brokers {
			broker := kmsg.NewMetadataResponseBroker()
			broker.NodeID, broker.Host, broker.Port = int32(id), host, int32(number)
			response.Brokers = append(response.Brokers, broker)
		}
		for _, wanted := range asked.Topics {
			topic := kmsg.NewMetadataResponseTopic()
			topic.Topic, topic.TopicID = wanted.Topic, [16]byte{1}
			for number := range partitions {
				partition := kmsg.NewMetadataResponseTopicPartition()
				partition.Partition = int32(number)
				topic.Partitions = append(topic.Partitions, partition)
			}
			response.Topics = append(response.Topics, topic)
		}
		return response, nil, true
	})
}

// Whoever may test a credential may point it at a cluster of their own.
func TestAClusterOfAbsurdSizeIsRefused(t *testing.T) {
	for name, test := range map[string]struct {
		brokers, partitions int
		says                string
	}{
		"a few brokers too many":                    {maxClusterBrokers + 1, 1, "names 1001 brokers"},
		"more than an answer about it may have":     {60_000, 1, "bytes, and 1048576 are the most"},
		"more than any answer may have":             {500_000, 1, "limit 3145728"},
		"a few partitions too many":                 {1, maxPartitions + 1, "has 5001 partitions"},
		"as many brokers and partitions as allowed": {maxClusterBrokers, maxPartitions, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake := startFake(t, kfake.NumBrokers(1))
			aboutItself(fake, test.brokers, test.partitions)
			settings := settingsFor(fake.ListenAddrs()[0])
			if test.partitions == 1 || test.says == "" {
				err := Ping(context.Background(), settings)
				if (err == nil) != (test.says == "") || err != nil && !strings.Contains(err.Error(), test.says) {
					t.Errorf("Ping = %v, want %q", err, test.says)
				}
			}
			_, err := prepare(context.Background(), settings, Subscription{Topic: "orders", Group: "g"})
			if test.says == "" {
				// The topic exists only in what the cluster says about itself.
				if err == nil || strings.Contains(err.Error(), "are the most this server takes") {
					t.Errorf("prepare = %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.says) {
				t.Errorf("prepare = %v, want %q", err, test.says)
			}
		})
	}
}

// Read whole, an answer of nothing but empty topics takes many times its size.
func TestAnAnswerAboutManyTopicsIsRefusedBeforeItIsRead(t *testing.T) {
	t.Parallel()
	fake := startFake(t, kfake.NumBrokers(1), kfake.SeedTopics(1, "orders"))
	fake.ControlKey(int16(kmsg.Fetch), func(request kmsg.Request) (kmsg.Response, error, bool) {
		fake.KeepControl()
		response := request.(*kmsg.FetchRequest).ResponseKind().(*kmsg.FetchResponse)
		response.Topics = make([]kmsg.FetchResponseTopic, 100_000)
		return response, nil, true
	})
	err := begin(t, settingsFor(fake.ListenAddrs()[0]), Subscription{Topic: "orders", Group: "g", FromBeginning: true}, newTaker().store).failed()
	if err == nil || !strings.Contains(err.Error(), "100000 topics, and was asked for one") {
		t.Errorf("Consume = %v, want it refused for its topics", err)
	}
}

func TestTopicsAreCountedInEveryVersionOfAnAnswer(t *testing.T) {
	t.Parallel()
	for version := int16(0); version <= kmsg.NewPtrFetchResponse().MaxVersion(); version++ {
		response := kmsg.NewPtrFetchResponse()
		response.SetVersion(version)
		response.ThrottleMillis, response.ErrorCode, response.SessionID = 7, 8, 9
		response.Topics = make([]kmsg.FetchResponseTopic, 3)
		if got := topicsOf(response.AppendTo(nil), version, response.IsFlexible()); got != 3 {
			t.Errorf("version %d: %d topics, want 3", version, got)
		}
	}
}

// Records are stored in goroutines of their own, where a panic nobody catches
// would end the process.
func TestAPanicWhileARecordIsStoredEndsOnlyTheSubscription(t *testing.T) {
	t.Parallel()
	on := fakeCluster(t)
	topic := on.Topic(1)
	on.Produce(&kgo.Record{Topic: topic, Value: []byte("one")})
	err := begin(t, on.settings(), Subscription{Topic: topic, Group: "g", FromBeginning: true}, func(context.Context, *kgo.Record) error {
		panic("a mistake")
	}).failed()
	if !errors.Is(err, panics.ErrStopped) {
		t.Errorf("Consume = %v, want %v", err, panics.ErrStopped)
	}
	if got := on.Committed("g", topic, 0); got > 0 {
		t.Errorf("committed %d, want the record kept", got)
	}
}

func TestTheExpanderCountsWhatItExpandedAndLetsGoOfIt(t *testing.T) {
	t.Parallel()
	exceeded := 0
	expander, err := newExpander(limitsFor(testLimit), func() int64 { return testBatch + 1000 }, func() { exceeded++ })
	if err != nil {
		t.Fatal(err)
	}
	record := func(size int) []byte {
		return append(binary.AppendVarint(nil, int64(size)), make([]byte, size)...)
	}
	large := zstdOf(record(testBatch - 100))
	first, err := expander.Decompress(large, kgo.CodecZstd)
	if err != nil || len(first) < testBatch-100 {
		t.Fatalf("Decompress = %d bytes, %v", len(first), err)
	}
	small, err := expander.Decompress(zstdOf(record(100)), kgo.CodecZstd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expander.Decompress(large, kgo.CodecZstd); !errors.Is(err, errExpanded) || errors.Is(err, kgo.ErrMaxDecompress) || exceeded != 1 {
		t.Errorf("a third batch = %v, want it to wait", err)
	}
	expander.PutDecompressBytes(first[:cap(first)])
	if first, err = expander.Decompress(large, kgo.CodecZstd); err != nil {
		t.Errorf("after the first was let go of = %v", err)
	}
	expander.PutDecompressBytes(first)
	expander.PutDecompressBytes(small)
	for name, refused := range map[string][]byte{
		"too large":                 record(testBatch + 1),
		"too many headers":          rawRecord(maxHeaders + 1),
		"too many headers together": bytes.Repeat(rawRecord(maxHeaders), 60),
	} {
		if _, err := expander.Decompress(zstdOf(refused), kgo.CodecZstd); !errors.Is(err, kgo.ErrMaxDecompress) {
			t.Errorf("%s = %v, want it refused for good", name, err)
		}
	}
	if expander.used != 0 || len(expander.held) != 0 {
		t.Errorf("%d bytes are still counted", expander.used)
	}
}

func TestHeadersAreCountedAsTheLibraryReadsThem(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		records []byte
		bytes   int64
		most    int
	}{
		"nothing":             {nil, 0, 0},
		"no headers":          {bytes.Repeat(rawRecord(0), 3), 0, 0},
		"some":                {append(rawRecord(2), rawRecord(5)...), 7*headerOverhead + 14, 5},
		"after a broken one":  {append([]byte{12, 0, 0, 0, 1, 1, 40}, rawRecord(5)...), 0, 0},
		"cut off":             {rawRecord(5)[:9], 0, 0},
		"a negative length":   {[]byte{1, 0, 0}, 0, 0},
		"a length for ever":   {[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, 0, 0},
		"a record of nothing": {[]byte{0, 0, 0}, 0, 0},
	} {
		if bytes, most := countHeaders(test.records); bytes != test.bytes || most != test.most {
			t.Errorf("%s: %d bytes and %d headers, want %d and %d", name, bytes, most, test.bytes, test.most)
		}
	}
}

// All consumers of a process share one budget. An answer that waits for it does
// not lose messages, and everything is given back in the end.
func TestConsumersShareABudgetAndGiveItBack(t *testing.T) {
	t.Parallel()
	onClusters(t, func(t *testing.T, on *cluster) {
		// A little more than one of them alone may ask for.
		shared := &testBudget{most: limitsFor(testLimit).held + (1 << 20)}
		settings := on.settings()
		settings.MaxRecord, settings.Budget = testLimit, shared.acquire
		taker := newTaker()
		const consumers, each = 4, 2000
		running := []*consuming{}
		for range consumers {
			topic := on.Topic(3)
			compressing(t, on, kgo.GzipCompression()).Send(topic, 0, 0, each)
			on.Send(topic, 1, 0, each)
			running = append(running, begin(t, settings, Subscription{Topic: topic, Group: kafkatest.Unique("group"), FromBeginning: true}, taker.store))
		}
		kafkatest.Eventually(t, "every record", func() bool { return taker.count() >= 2*consumers*each })
		for _, one := range running {
			one.stop()
		}
		if got := taker.count(); got != 2*consumers*each {
			t.Errorf("%d records, want %d", got, 2*consumers*each)
		}
		shared.mu.Lock()
		defer shared.mu.Unlock()
		if shared.used != 0 || shared.peak == 0 {
			t.Errorf("%d bytes were not given back, of up to %d", shared.used, shared.peak)
		}
	})
}

type testBudget struct {
	mu               sync.Mutex
	used, peak, most int64
}

func (budget *testBudget) acquire(ctx context.Context, bytes int64) (func(), error) {
	for {
		budget.mu.Lock()
		if budget.used+bytes <= budget.most {
			budget.used += bytes
			budget.peak = max(budget.peak, budget.used)
			budget.mu.Unlock()
			return func() {
				budget.mu.Lock()
				defer budget.mu.Unlock()
				budget.used -= bytes
			}, nil
		}
		budget.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func TestTheLimitsFollowTheDeploymentsAndStayInRange(t *testing.T) {
	t.Parallel()
	for _, bytes := range []int64{0, 1, 1000, 8 << 20, 100 << 20, 1 << 40} {
		settings := Settings{Brokers: "kafka.example:9092", MaxRecord: bytes}
		opened, err := open(context.Background(), settings, "")
		if err != nil {
			t.Errorf("a limit of %d: %v", bytes, err)
			continue
		}
		opened.close()
	}
	if got := fmt.Sprint(limitsFor(0)); got != "{1048576 3145728 1048576 262144 16777216 33554432 57671680}" {
		t.Errorf("the default limits are %s", got)
	}
}

package kafkaclient

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// limits is what a cluster may bring into this server's memory for one trigger.
type limits struct {
	// record is the largest record a trigger takes: its key, value and headers.
	record int64
	// answer bounds one answer of a broker on the wire. A broker sends a batch
	// larger than it was asked for rather than nothing, so this has room for the
	// batch of a record that is over the limit, which is then refused by name.
	answer int32
	// fetch and partition are what a broker is asked for at once, unless one
	// batch alone is larger.
	fetch, partition int32
	// batch bounds what one compressed batch may expand to.
	batch int
	// expanded bounds what all the batches a client holds expanded to,
	// with the bookkeeping of their records.
	expanded int64
}

// concurrentFetches is how many brokers are asked at once. As many answers can
// be in hand to be stored, and as many more wait behind them.
const concurrentFetches = 3

func limitsFor(policy safehttp.Policy) limits {
	record := policy.MaxResponseBytes
	if record <= 0 {
		record = safehttp.DefaultPolicy().MaxResponseBytes
	}
	// The library counts in int32, and accepts no answer above 1 GiB.
	record = min(record, 200<<20)
	return limits{
		record: record,
		answer: int32(2*record + 1<<20),
		// Little of each partition, so that what is in hand at a time comes from
		// many: records of different partitions are stored side by side.
		fetch:     int32(min(record, 2<<20)),
		partition: int32(min(record, 256<<10)),
		batch:     int(4 * record),
		expanded:  8 * record,
	}
}

func (l limits) options() ([]kgo.Opt, *expander, error) {
	expander, err := newExpander(l)
	if err != nil {
		return nil, nil, err
	}
	return []kgo.Opt{
		kgo.BrokerMaxReadBytes(l.answer),
		kgo.FetchMaxBytes(l.fetch),
		kgo.FetchMaxPartitionBytes(l.partition),
		kgo.MaxConcurrentFetches(concurrentFetches),
		kgo.WithDecompressor(expander),
		kgo.WithPools(expander),
		kgo.WithHooks(expander),
	}, expander, nil
}

var (
	// errExpanded says that a batch has to wait: the ones before it are not
	// stored yet. The library asks for it again.
	errExpanded = errors.New("compressed kafka batches expand to more than this server holds at once")
	// errOldFormat refuses a compressed message set of the time before Kafka
	// 0.11. The library does not say when it lets go of one, so it could not be
	// counted.
	errOldFormat = errors.New("the topic holds compressed messages in the format Kafka used before version 0.11, which this server does not read")
)

// recordOverhead is what the library keeps for each record besides its bytes.
const recordOverhead = int64(unsafe.Sizeof(kgo.Record{}) + unsafe.Sizeof((*kgo.Record)(nil)))

// expander decompresses batches and counts what they expanded to.
//
// The library bounds one batch, by default at 1 GiB. It does not bound a fetch:
// four megabytes can hold hundreds of batches that each expand to the most that
// is allowed. So the batches a client holds are counted together, and one that
// does not fit is refused until others are stored. The library then keeps the
// records before it and fetches it again.
//
// It is also the library's memory pool, though it pools nothing: that is how a
// client is told that the last record of a batch was let go of.
type expander struct {
	inner kgo.Decompressor
	limit int64

	mu   sync.Mutex
	used int64
	held map[*byte]int64
}

func newExpander(l limits) (*expander, error) {
	// The library's own decompressor is bounded only when a client makes it, so
	// a client that never connects is asked for one.
	maker, err := kgo.NewClient(kgo.MaxDecompressBatchBytes(l.batch))
	if err != nil {
		return nil, fmt.Errorf("kafka client: %w", err)
	}
	defer maker.Close()
	inner, ok := maker.OptValue(kgo.WithDecompressor).(kgo.Decompressor)
	if !ok {
		return nil, errors.New("kafka client: the library offers no decompressor")
	}
	return &expander{inner: inner, limit: l.expanded, held: map[*byte]int64{}}, nil
}

// Decompress implements kgo.Decompressor.
func (e *expander) Decompress(source []byte, codec kgo.CompressionCodecType) ([]byte, error) {
	if codec == kgo.CodecNone {
		return source, nil
	}
	// Refused before it is expanded when there is no room at all, so that a
	// broker cannot keep this server busy expanding what it will not keep.
	if e.full() {
		return nil, errExpanded
	}
	expanded, err := e.inner.Decompress(source, codec)
	if err != nil || len(expanded) == 0 {
		return expanded, err
	}
	// The payload of a batch starts with the length of its first record, which
	// is never 0. An old message set starts with an offset, whose first byte is.
	if expanded[0] == 0 {
		return nil, errOldFormat
	}
	size := int64(cap(expanded)) + countRecords(expanded)*recordOverhead
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case size > e.limit:
		return nil, kgo.ErrMaxDecompress
	case e.used+size > e.limit:
		return nil, errExpanded
	}
	e.used += size
	e.held[&expanded[0]] = size
	return expanded, nil
}

func (e *expander) full() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.used >= e.limit
}

// countRecords counts the records in a batch's payload by their lengths. A
// record needs only seven bytes, and the library keeps many times that for it.
func countRecords(payload []byte) int64 {
	count := int64(0)
	for len(payload) > 0 {
		length, shift, read := uint64(0), 0, 0
		for {
			if read == len(payload) || shift > 28 {
				return count
			}
			char := payload[read]
			read++
			length |= uint64(char&0x7f) << shift
			if char < 0x80 {
				break
			}
			shift += 7
		}
		if length&1 == 1 || int64(length>>1) > int64(len(payload)-read) {
			return count
		}
		payload = payload[read+int(length>>1):]
		count++
	}
	return count
}

// GetDecompressBytes is never called: this package decompresses itself.
func (*expander) GetDecompressBytes([]byte, kgo.CompressionCodecType) []byte { return nil }

// PutDecompressBytes implements kgo.PoolDecompressBytes: every record of the
// batch was recycled.
func (e *expander) PutDecompressBytes(expanded []byte) {
	if len(expanded) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.used -= e.held[&expanded[0]]
	delete(e.held, &expanded[0])
}

// OnFetchRecordUnbuffered implements kgo.HookFetchRecordUnbuffered. A record
// the library drops itself, because its partition moved, is recycled by nobody.
func (*expander) OnFetchRecordUnbuffered(record *kgo.Record, polled bool) {
	if !polled {
		record.Recycle()
	}
}

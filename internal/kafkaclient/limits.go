package kafkaclient

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/twmb/franz-go/pkg/kbin"
	"github.com/twmb/franz-go/pkg/kgo"
)

// limits is what a cluster may bring into this server's memory for one trigger.
//
// The most one consumer has in memory is held, whatever its cluster sends: the
// largest answer twice, what the library makes of its records, and what its
// compressed batches expand to, with some room for the answers of other brokers
// that hold nothing. With the default of 1 MiB for a message that is 55 MiB. A batch is counted once it is expanded, so each of the few that are
// being expanded at a time comes on top. Not counted are answers without
// messages, a few of answerToOthers at a time, and what the library keeps about
// maxPartitions partitions. A consumer that has nothing to read holds some
// kilobytes. All of a process, and all of a workspace, share a Budget besides.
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
	// records bounds the library's bookkeeping for the records of one answer.
	records int64
	// held bounds everything.
	held int64
}

func limitsFor(record int64) limits {
	if record <= 0 {
		record = defaultRecord
	}
	// The library counts in int32, and accepts no answer above 1 GiB.
	record = min(record, 200<<20)
	l := limits{
		record: record,
		answer: int32(2*record + 1<<20),
		// Little of each partition, so that what is in hand at a time comes from
		// many: records of different partitions are stored side by side.
		fetch:     int32(min(record, 2<<20)),
		partition: int32(min(record, 256<<10)),
		// A batch of many small messages that compress well is no mistake.
		batch: int(4*record + (12 << 20)),
		// More than the 1 MiB a topic takes as one batch, unless it is told
		// otherwise, can hold.
		records: 32 << 20,
	}
	l.held = 2*int64(l.answer) + l.records + int64(l.batch) + (1 << 20)
	return l
}

// options hold for every client, also one that asks for no messages.
func (l limits) options() []kgo.Opt {
	return []kgo.Opt{
		kgo.BrokerMaxReadBytes(l.answer),
		kgo.FetchMaxBytes(l.fetch),
		kgo.FetchMaxPartitionBytes(l.partition),
	}
}

// errExpanded says that a batch has to wait: the ones before it are not stored
// yet. The library asks for it again.
var errExpanded = errors.New("compressed kafka batches expand to more than this server holds at once")

const (
	// defaultRecord is the default of webhook.max_body_bytes.
	defaultRecord = 1 << 20
	// maxHeaders is how many headers a record may have.
	maxHeaders = 4096
	// headerOverhead is what a header takes besides its bytes: its entry in the
	// record's list, and a string of its own for the key.
	headerOverhead = int64(unsafe.Sizeof(kgo.RecordHeader{})) + 16
	// oldMessageOverhead is what the library reads a message of the old format
	// into, and abortedOverhead what it keeps for an aborted transaction.
	oldMessageOverhead = 160
	abortedOverhead    = 100
)

// recordOverhead is what the library keeps for each record besides its bytes.
const recordOverhead = int64(unsafe.Sizeof(kgo.Record{}) + unsafe.Sizeof((*kgo.Record)(nil)))

// expander decompresses batches and counts what they expanded to.
//
// The library bounds one batch, by default at 1 GiB. It does not bound a fetch:
// four megabytes can hold hundreds of batches that each expand to the most that
// is allowed. So the batches a client holds are counted together, and one that is
// more than was paid for with its answer is refused until others are stored. The
// library then keeps the records before it and fetches it again.
//
// It is also the library's memory pool, though it pools nothing: that is how a
// client is told that the last record of a batch was let go of.
type expander struct {
	inner kgo.Decompressor
	limit int64
	// allowed is how much may be held, and exceeded hears of a batch that was
	// more.
	allowed  func() int64
	exceeded func()

	mu   sync.Mutex
	used int64
	held map[*byte]int64
}

// expanding bounds the batches of the whole process that are being expanded and
// are not counted yet. Asked for with the first, since the server settles as it
// starts how many CPUs it uses.
var expanding = sync.OnceValue(func() chan struct{} { return make(chan struct{}, max(2, runtime.GOMAXPROCS(0))) })

func newExpander(l limits, allowed func() int64, exceeded func()) (*expander, error) {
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
	return &expander{inner: inner, limit: int64(l.batch), allowed: allowed, exceeded: exceeded, held: map[*byte]int64{}}, nil
}

func (e *expander) options() []kgo.Opt {
	return []kgo.Opt{kgo.WithDecompressor(e), kgo.WithPools(e), kgo.WithHooks(e)}
}

// Decompress implements kgo.Decompressor.
func (e *expander) Decompress(source []byte, codec kgo.CompressionCodecType) ([]byte, error) {
	if codec == kgo.CodecNone {
		return source, nil
	}
	// Refused before it is expanded when there is no room at all, so that a
	// broker cannot keep this server busy expanding what it will not keep.
	if !e.count(nil, 1) {
		return nil, errExpanded
	}
	turns := expanding()
	turns <- struct{}{}
	defer func() { <-turns }()
	expanded, err := e.inner.Decompress(source, codec)
	if err != nil || len(expanded) == 0 {
		return expanded, err
	}
	headers, most := countHeaders(expanded)
	size := int64(len(expanded)) + headers
	if most > maxHeaders || size > e.limit {
		return nil, kgo.ErrMaxDecompress
	}
	if cap(expanded) > len(expanded)+len(expanded)/4 {
		// A buffer that grew while it was filled can be twice as large.
		expanded = append(make([]byte, 0, len(expanded)), expanded...)
	}
	if !e.count(&expanded[0], size) {
		e.exceeded()
		return nil, errExpanded
	}
	return expanded, nil
}

// count adds a batch to those held if there is room. Without one it only looks.
func (e *expander) count(batch *byte, bytes int64) bool {
	allowed := e.allowed()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.used+bytes > allowed {
		return false
	}
	if batch != nil {
		e.used += bytes
		e.held[batch] = bytes
	}
	return true
}

// countHeaders walks the records of a batch as the library will, and returns
// what their headers will take and how many the record with the most has. The
// library makes room for as many as a record claims to have, up to one for
// every two bytes left in it.
func countHeaders(records []byte) (bytes int64, most int) {
	reader := kbin.Reader{Src: records}
	for len(reader.Src) > 0 {
		record := kbin.Reader{Src: reader.VarintBytes()}
		if !reader.Ok() {
			break
		}
		record.Int8()
		record.Varlong()
		record.Varint()
		record.VarintBytes()
		record.VarintBytes()
		count := int(record.VarintArrayLen())
		if !record.Ok() || count > len(record.Src)/2 {
			break
		}
		if count > 0 {
			bytes += int64(count)*headerOverhead + int64(len(record.Src))
			most = max(most, count)
		}
	}
	return bytes, most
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

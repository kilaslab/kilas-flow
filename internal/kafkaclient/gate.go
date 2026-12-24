package kafkaclient

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kbin"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// Budget is memory this client shares with others. It waits until there is room
// for so many bytes or ctx ends, and returns what gives them back.
type Budget func(ctx context.Context, bytes int64) (release func(), err error)

// errNoRoom says that an answer waited too long for the ones before it.
var errNoRoom = errors.New("this server holds as many kafka messages as it may; the broker is asked again")

// purse pays for what one client holds of its cluster's answers.
type purse struct {
	shared Budget
	// most is the client's own bound.
	most int64

	mu       sync.Mutex
	used     int64
	freed    chan struct{}
	payments map[*payment]bool
	closed   bool
}

// payment is for one answer.
type payment struct {
	purse   *purse
	bytes   int64
	release func()
	// expanded is the part of bytes its compressed batches may expand to.
	expanded int64
}

func newPurse(shared Budget, most int64) *purse {
	return &purse{shared: shared, most: most, freed: make(chan struct{}), payments: map[*payment]bool{}}
}

// pay waits until the client may hold so many more bytes. One that holds nothing
// may hold any number.
func (p *purse) pay(ctx context.Context, bytes, expanded int64) (*payment, error) {
	paid := &payment{purse: p, bytes: bytes, expanded: expanded, release: func() {}}
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, errNoRoom
		}
		if p.used == 0 || p.used+bytes <= p.most {
			p.used += bytes
			p.payments[paid] = true
			p.mu.Unlock()
			break
		}
		freed := p.freed
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, errNoRoom
		case <-freed:
		}
	}
	// A trigger with nothing to read is told so again and again. That must not
	// wait behind somebody's large message.
	if p.shared == nil || bytes <= tooSmallToShare {
		return paid, nil
	}
	release, err := p.shared(ctx, bytes)
	if err != nil {
		paid.giveBack()
		return nil, errNoRoom
	}
	p.mu.Lock()
	paid.release = release
	given := !p.payments[paid]
	p.mu.Unlock()
	if given {
		// The client was closed meanwhile.
		release()
		return nil, errNoRoom
	}
	return paid, nil
}

func (paid *payment) giveBack() {
	if paid == nil {
		return
	}
	p := paid.purse
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.payments[paid] {
		return
	}
	delete(p.payments, paid)
	p.used -= paid.bytes
	paid.release()
	close(p.freed)
	p.freed = make(chan struct{})
}

// close gives everything back, for a client that ended.
func (p *purse) close() {
	p.mu.Lock()
	p.closed = true
	left := slices.Collect(maps.Keys(p.payments))
	p.mu.Unlock()
	for _, paid := range left {
		paid.giveBack()
	}
}

// expandable is what the compressed batches of all answers in hand may expand to.
func (p *purse) expandable() (bytes int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for paid := range p.payments {
		bytes += paid.expanded
	}
	return bytes
}

func (p *purse) held() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used
}

// gate stands between a client's connections and the library, and reads every
// answer of the cluster first.
//
// The library makes room for as many brokers, partitions, records and headers
// as an answer claims to have, and has no limit for any of them: seven bytes on
// the wire are a record of two hundred, and two are a header of forty. So an
// answer is measured before the library sees it. What does not fit beside the
// others an answer holds is cut off at the end of a batch, as a broker does, and
// is asked for again. A batch that never fits is replaced by an error for its
// partition, so that it reaches the consumer behind the records before it.
type gate struct {
	limits limits
	purse  *purse
	// ending ends when nobody waits for messages any more.
	ending context.Context
	// refuse ends the client for good.
	refuse func(error)
	topic  string

	// generous is set once a batch expanded to more than its size let expect.
	generous atomic.Bool

	mu sync.Mutex
	// done are the answers of connections that are asked for the next one: the
	// library asks once a poll took the last. closing are the ones of connections
	// that were closed, which may not be polled yet.
	done, closing []*payment
	// stuck says what is wrong with the batch each partition has to be moved
	// behind.
	stuck map[int32]*RecordError
}

func newGate(ending context.Context, limits limits, shared Budget, topic string, refuse func(error)) *gate {
	return &gate{limits: limits, purse: newPurse(shared, limits.held), ending: ending, refuse: refuse, topic: topic, stuck: map[int32]*RecordError{}}
}

// stored says that every record polled so far was stored and let go of.
func (g *gate) stored() {
	g.mu.Lock()
	done := g.done
	g.done, g.closing = g.closing, nil
	g.mu.Unlock()
	for _, paid := range done {
		paid.giveBack()
	}
}

func (g *gate) stuckAt(partition int32) *RecordError {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stuck[partition]
}

// RecordError says that a topic holds something this server does not read, at a
// place the consumer group has to be moved behind.
type RecordError struct {
	Topic     string
	Partition int32
	// Offset is the record's, or that of the first record of its batch. -1 when
	// the broker did not say. Next is where the group goes on when it leaves
	// that out, 0 when only the broker knows.
	Offset, Next int64
	// Record says that it is about one record, not about the batch it is in.
	Record bool
	// Raise says that a higher webhook.max_body_bytes helps.
	Raise bool
	// Unreadable says that its format is the trouble, and not its size.
	Unreadable bool
	// Reason completes "the batch at offset 5 ...".
	Reason string
}

// TriggerProblem implements the interface of package triggerproblem.
func (err *RecordError) TriggerProblem() triggerproblem.Code {
	if err.Unreadable {
		return triggerproblem.Other
	}
	return triggerproblem.TooLarge
}

func (err *RecordError) Error() string {
	what, place := "a batch", ""
	if err.Partition >= 0 {
		place = fmt.Sprintf(" partition %d", err.Partition)
	}
	switch {
	case err.Record:
		what = fmt.Sprintf("the record at offset %d", err.Offset)
	case err.Offset >= 0:
		what = fmt.Sprintf("the batch at offset %d", err.Offset)
	}
	todo := "move the consumer group behind it"
	if err.Next > 0 {
		todo = fmt.Sprintf("move the consumer group to offset %d", err.Next)
	}
	if err.Raise {
		todo = "raise webhook.max_body_bytes, or " + todo
	}
	return fmt.Sprintf("kafka topic %q%s: %s %s: %s", err.Topic, place, what, err.Reason, todo)
}

// question is a request that waits for its answer.
type question struct{ key, version int16 }

// gatedConn is one connection behind the gate. The library writes a request at
// a time and reads the answers in the same order.
type gatedConn struct {
	net.Conn
	gate *gate

	mu        sync.Mutex
	questions []question
	// paid is for the last answer with messages, until the next one is asked for.
	paid   []*payment
	closed bool

	// Read has the rest to itself.
	left   []byte
	failed error
}

func (conn *gatedConn) Write(request []byte) (int, error) {
	// Four bytes of length, the key of the request and its version. The token of
	// an old SASL handshake has neither, and its answer is nothing to measure.
	asked := question{key: -1}
	if len(request) >= 8 {
		asked = question{int16(binary.BigEndian.Uint16(request[4:])), int16(binary.BigEndian.Uint16(request[6:]))}
	}
	conn.mu.Lock()
	conn.questions = append(conn.questions, asked)
	if asked.key == int16(kmsg.Fetch) {
		conn.gate.mu.Lock()
		conn.gate.done = append(conn.gate.done, conn.paid...)
		conn.gate.mu.Unlock()
		conn.paid = nil
	}
	conn.mu.Unlock()
	return conn.Conn.Write(request)
}

func (conn *gatedConn) Close() error {
	conn.mu.Lock()
	conn.gate.mu.Lock()
	conn.gate.closing = append(conn.gate.closing, conn.paid...)
	conn.gate.mu.Unlock()
	conn.paid, conn.closed = nil, true
	conn.mu.Unlock()
	return conn.Conn.Close()
}

func (conn *gatedConn) Read(into []byte) (int, error) {
	if len(conn.left) == 0 {
		if conn.failed != nil {
			return 0, conn.failed
		}
		if conn.left, conn.failed = conn.next(); conn.failed != nil {
			return 0, conn.failed
		}
	}
	count := copy(into, conn.left)
	if conn.left = conn.left[count:]; len(conn.left) == 0 {
		conn.left = nil
	}
	return count, nil
}

// next reads one answer, with the length before it.
func (conn *gatedConn) next() ([]byte, error) {
	var length [4]byte
	if _, err := io.ReadFull(conn.Conn, length[:]); err != nil {
		return nil, err
	}
	conn.mu.Lock()
	asked := question{key: -1}
	if len(conn.questions) > 0 {
		asked, conn.questions = conn.questions[0], conn.questions[1:]
	}
	conn.mu.Unlock()
	size := int64(int32(binary.BigEndian.Uint32(length[:])))
	limits := conn.gate.limits
	if size < 0 || size > int64(limits.answer) {
		// The library refuses it by its length, and knows what a web server or
		// a TLS alert looks like.
		return length[:], nil
	}
	if asked.key == int16(kmsg.Fetch) {
		return conn.messages(size, asked.version)
	}
	most := int64(answerToOthers)
	if asked.key < 0 || asked.key == int16(kmsg.ApiVersions) || asked.key == int16(kmsg.SASLHandshake) || asked.key == int16(kmsg.SASLAuthenticate) {
		most = answerToLogin
	}
	if size > most {
		err := misconfigured{fmt.Errorf("the kafka cluster answers a question (%s) with %d bytes, and %d are the most this server takes", kmsg.NameForKey(asked.key), size, most)}
		conn.gate.refuse(err)
		return nil, err
	}
	answer := make([]byte, 4+size)
	copy(answer, length[:])
	if _, err := io.ReadFull(conn.Conn, answer[4:]); err != nil {
		return nil, err
	}
	if asked.key == int16(kmsg.Metadata) {
		if err := checkMetadata(answer[4:], asked.version); err != nil {
			conn.gate.refuse(err)
			return nil, err
		}
	}
	return answer, nil
}

// checkMetadata refuses a cluster of absurd size. The library keeps some
// kilobytes for each broker and partition.
func checkMetadata(answer []byte, version int16) error {
	response := kmsg.NewPtrMetadataResponse()
	response.SetVersion(version)
	_, body, ok := splitAnswer(answer, response.IsFlexible())
	if !ok || response.ReadFrom(body) != nil {
		// The library cannot read it either.
		return nil
	}
	if count := len(response.Brokers); count > maxClusterBrokers {
		return misconfigured{fmt.Errorf("the kafka cluster names %d brokers, and %d are the most this server takes", count, maxClusterBrokers)}
	}
	partitions := 0
	for _, topic := range response.Topics {
		partitions += len(topic.Partitions)
	}
	if partitions > maxPartitions {
		return misconfigured{fmt.Errorf("the kafka topic has %d partitions, and %d are the most this server takes", partitions, maxPartitions)}
	}
	return nil
}

// splitAnswer takes the header off an answer: the number of its question, and in
// newer versions a list of tags.
func splitAnswer(answer []byte, flexible bool) (header, body []byte, ok bool) {
	reader := kbin.Reader{Src: answer}
	reader.Int32()
	if flexible {
		kmsg.SkipTags(&reader)
	}
	return answer[:len(answer)-len(reader.Src)], reader.Src, reader.Ok()
}

// messages reads an answer with messages, once there is room for it.
func (conn *gatedConn) messages(size int64, version int16) ([]byte, error) {
	g := conn.gate
	// Within the time the library gives a broker to answer.
	waiting, cancel := context.WithTimeout(g.ending, waitForRoom)
	defer cancel()
	// Twice: here, and in the library that copies it.
	paid, err := g.purse.pay(waiting, 2*size, 0)
	if err != nil {
		return nil, err
	}
	defer func() { paid.giveBack() }()
	answer := make([]byte, 4+size)
	binary.BigEndian.PutUint32(answer, uint32(size))
	if _, err := io.ReadFull(conn.Conn, answer[4:]); err != nil {
		return nil, err
	}
	response := kmsg.NewPtrFetchResponse()
	response.SetVersion(version)
	header, body, ok := splitAnswer(answer[4:], response.IsFlexible())
	if topics := topicsOf(body, version, response.IsFlexible()); ok && topics > 1 {
		err := fmt.Errorf("the kafka cluster answers with messages of %d topics, and was asked for one", topics)
		g.refuse(misconfigured{err})
		return nil, err
	}
	if ok && response.ReadFrom(body) == nil {
		cost, expanded, changed := g.measure(response)
		if cost+expanded > 0 {
			// Paid anew and not on top: two answers that each hold a part and
			// wait for the rest would wait for each other.
			paid.giveBack()
			if paid, err = g.purse.pay(waiting, 2*size+cost+expanded, expanded); err != nil {
				return nil, err
			}
		}
		if changed {
			answer = append(make([]byte, 4, 4+size), header...)
			answer = response.AppendTo(answer)
			binary.BigEndian.PutUint32(answer, uint32(len(answer)-4))
		}
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if conn.closed {
		return nil, net.ErrClosed
	}
	conn.paid = append(conn.paid, paid)
	paid = nil
	return answer, nil
}

// topicsOf is how many topics an answer with messages says it holds, 0 when that
// cannot be read. Read whole, an answer of nothing but empty topics takes thirty
// times its size.
func topicsOf(body []byte, version int16, flexible bool) int32 {
	reader := kbin.Reader{Src: body}
	if version >= 1 {
		reader.Int32() // how long to wait
	}
	if version >= 7 {
		reader.Int16() // an error
		reader.Int32() // the session
	}
	topics := int32(0)
	if flexible {
		topics = reader.CompactArrayLen()
	} else {
		topics = reader.ArrayLen()
	}
	if !reader.Ok() {
		return 0
	}
	return topics
}

// measure returns what the library will allocate for the records of an answer and
// what its compressed batches are expected to expand to, and cuts off what is too
// much at once.
func (g *gate) measure(response *kmsg.FetchResponse) (cost, expanded int64, changed bool) {
	taken, compressed := 0, 0
	for t := range response.Topics {
		for p := range response.Topics[t].Partitions {
			partition := &response.Topics[t].Partitions[p]
			cost += int64(len(partition.AbortedTransactions)) * abortedOverhead
			batches := partition.RecordBatches
			kept := 0
			for {
				batch := nextBatch(batches[kept:])
				if batch == nil {
					// The end, or a batch the broker cut off.
					break
				}
				more, wrong := g.limits.batchCost(batch)
				if wrong != nil {
					changed = true
					partition.RecordBatches = batches[:kept]
					if kept == 0 {
						// Nothing before it: the partition's error now.
						wrong.Topic, wrong.Partition = g.topic, partition.Partition
						g.mu.Lock()
						g.stuck[partition.Partition] = wrong
						g.mu.Unlock()
						partition.RecordBatches, partition.ErrorCode = nil, kerr.MessageTooLarge.Code
					}
					break
				}
				if taken > 0 && cost+more > g.limits.records {
					changed = true
					partition.RecordBatches = batches[:kept]
					break
				}
				cost += more
				kept += len(batch)
				taken++
				if batch[16] >= 2 && len(batch) > 22 && batch[22]&7 != 0 {
					compressed += len(batch)
				}
			}
		}
	}
	if compressed > 0 {
		expanded = int64(g.limits.batch)
		if !g.generous.Load() {
			expanded = min(expanded, 8*int64(compressed)+(64<<10))
		}
	}
	return cost, expanded, changed
}

// nextBatch is the first batch, or message of the old format, as the library
// divides them. Nil when there is no whole one.
func nextBatch(batches []byte) []byte {
	if len(batches) <= 17 {
		return nil
	}
	length := int32(binary.BigEndian.Uint32(batches[8:])) + 12
	if length <= 17 || len(batches) < int(length) {
		return nil
	}
	return batches[:length]
}

// batchCost is what the library allocates for the records of a batch besides
// its bytes, or why the batch cannot be read at all. What a compressed batch
// expands to is counted by the expander.
func (l limits) batchCost(raw []byte) (int64, *RecordError) {
	offset := int64(binary.BigEndian.Uint64(raw))
	magic, attributes := raw[16], raw[17]
	if magic < 2 {
		if attributes&7 != 0 {
			return 0, &RecordError{Offset: offset, Next: offset + 1, Unreadable: true, Reason: "is compressed in the format Kafka used before version 0.11, which this server does not read"}
		}
		return recordOverhead + oldMessageOverhead, nil
	}
	var batch kmsg.RecordBatch
	if batch.ReadFrom(raw) != nil || batch.NumRecords < 0 {
		return 0, nil
	}
	next := offset + int64(batch.LastOffsetDelta) + 1
	expanded := len(batch.Records)
	compressed := batch.Attributes&7 != 0
	if compressed {
		expanded = l.batch
	}
	// The library makes room for as many records as the batch claims to have, up
	// to one for every seven bytes.
	records := min(int64(batch.NumRecords), int64(expanded)/7)
	cost := records * recordOverhead
	if !compressed {
		headers, most := countHeaders(batch.Records)
		if most > maxHeaders {
			return 0, &RecordError{Offset: offset, Next: next, Reason: fmt.Sprintf("holds a record with %d headers, and %d are the most this server takes", most, maxHeaders)}
		}
		cost += headers
	}
	if cost > l.records {
		return 0, &RecordError{Offset: offset, Next: next, Reason: fmt.Sprintf("holds %d records, whose bookkeeping alone takes %d bytes of memory, and a batch may take %d", batch.NumRecords, cost, l.records)}
	}
	return cost, nil
}

const (
	// tooSmallToShare are bytes the shared budget is not asked for.
	tooSmallToShare = 4 << 10
	// waitForRoom is how long an answer waits for the ones before it. The
	// library gives a broker ten seconds more than it asked it to wait.
	waitForRoom = 5 * time.Second
	// answerToLogin and answerToOthers bound the answers that hold no messages.
	answerToLogin  = 64 << 10
	answerToOthers = 1 << 20
	// maxClusterBrokers and maxPartitions are far above the clusters and topics
	// people run.
	maxClusterBrokers = 1000
	maxPartitions     = 5000
)

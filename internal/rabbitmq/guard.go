package rabbitmq

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const (
	// maximumFrame is RabbitMQ's own default, and maximumChannel leaves room
	// for the second channel that creating a queue takes.
	maximumFrame   = 128 << 10
	maximumChannel = 2
	// readAhead is how much may wait for its turn before reading stops. A
	// broker's messages are small as a rule and come many at once; large ones
	// come one after the other.
	readAhead = 1 << 20

	frameMethod    = 1
	frameHeader    = 2
	frameBody      = 3
	frameHeartbeat = 8
	// frameOverhead is a frame's type, channel and size, and its end mark.
	frameOverhead = 8
)

// method is a protocol method by its class and number.
type method [2]uint16

var (
	connectionStart   = method{10, 10}
	connectionTune    = method{10, 30}
	connectionOpenOK  = method{10, 41}
	connectionCloseOK = method{10, 51}
	channelOpenOK     = method{20, 11}
	queueDeclareOK    = method{50, 11}
	basicQosOK        = method{60, 11}
	basicConsumeOK    = method{60, 21}
)

// ownAccord are the methods a broker sends to a consumer without being asked.
// Any other one is an answer, and passes once for each question: the client
// hands an answer nobody waits for to nobody, and its reader stays there for
// good.
var ownAccord = map[method]bool{
	{10, 50}: true, // connection.close
	{10, 60}: true, // connection.blocked
	{10, 61}: true, // connection.unblocked
	{20, 20}: true, // channel.flow
	{20, 40}: true, // channel.close
	{60, 30}: true, // basic.cancel
	{60, 60}: true, // basic.deliver
}

// guard is the connection as the client sees it. It reads the frames' outlines
// as they pass and holds the broker to what was agreed, because the client does
// not: it keeps whatever it is sent in memory however much that is, and ends
// the whole process with a panic on a frame of a kind it does not expect.
//
// With it, what a connection holds at most is what waits within readAhead, the
// message that went past it, and the one that was being read; never more than
// Prefetch messages of the largest size.
type guard struct {
	net.Conn
	reader *bufio.Reader
	policy safehttp.Policy

	// prefix is the checked start of the current frame, and left what of the
	// frame comes after it. Both are the reading goroutine's own.
	prefix []byte
	left   int
	start  [7 + 12]byte
	// unread is what of the last message's body has not passed.
	unread int64

	mu sync.Mutex
	// changed wakes a reader that waits for messages to be released.
	changed *sync.Cond
	// deadline is for the whole exchange while it opens or closes. In between
	// it is zero, and each read and write has its own.
	deadline time.Time
	// answers counts the answers that are still to come.
	answers  map[method]int
	prefetch int
	// waiting holds the size of each message that is not yet released.
	waiting  []int64
	held     int64
	draining bool
	aborted  bool
	refused  error
	// tooLarge is closed at a message that is larger than may be read.
	tooLarge chan struct{}
}

func newGuard(socket net.Conn, policy safehttp.Policy) *guard {
	guard := &guard{Conn: socket, policy: policy, tooLarge: make(chan struct{}), answers: map[method]int{}}
	guard.ask(connectionStart, connectionTune, connectionOpenOK)
	guard.changed = sync.NewCond(&guard.mu)
	guard.reader = bufio.NewReaderSize(socketReader{guard}, 16<<10)
	return guard
}

// socketReader reads from the socket under the guard's deadlines.
type socketReader struct{ guard *guard }

func (reader socketReader) Read(into []byte) (int, error) {
	guard := reader.guard
	guard.mu.Lock()
	_ = guard.Conn.SetReadDeadline(guard.next())
	guard.mu.Unlock()
	return guard.Conn.Read(into)
}

// next is the deadline of a read or write that starts now. mu is held.
func (guard *guard) next() time.Time {
	if !guard.deadline.IsZero() {
		return guard.deadline
	}
	return time.Now().Add(silence)
}

func (guard *guard) Write(from []byte) (int, error) {
	guard.mu.Lock()
	_ = guard.Conn.SetWriteDeadline(guard.next())
	guard.mu.Unlock()
	return guard.Conn.Write(from)
}

// SetDeadline is called by the client to clear the one of the handshake, which
// has the subscription still to cover, and to set one for the goodbye.
func (guard *guard) SetDeadline(deadline time.Time) error {
	if deadline.IsZero() {
		return nil
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.deadline = deadline
	return guard.Conn.SetDeadline(deadline)
}

// SetReadDeadline is not the client's: it would run while reading stands still
// on purpose.
func (guard *guard) SetReadDeadline(time.Time) error { return nil }

// settled ends the deadline for opening the subscription.
func (guard *guard) settled() {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.deadline = time.Time{}
	_ = guard.Conn.SetDeadline(time.Time{})
	_ = guard.Conn.SetReadDeadline(guard.next())
}

// ask lets the answers to what is about to be sent pass.
func (guard *guard) ask(answers ...method) {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	for _, answer := range answers {
		guard.answers[answer]++
	}
}

// answered reports whether a method may pass.
func (guard *guard) answered(received method) bool {
	if ownAccord[received] {
		return true
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.answers[received]--
	return guard.answers[received] >= 0
}

func (guard *guard) expect(prefetch int) {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.prefetch = prefetch
}

// release makes room for another message, before the oldest is acknowledged.
func (guard *guard) release() {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if len(guard.waiting) > 0 {
		guard.held -= guard.waiting[0]
		guard.waiting = guard.waiting[1:]
	}
	guard.changed.Broadcast()
}

// drain drops the messages still to come, for a connection that only waits for
// the answer to its goodbye.
func (guard *guard) drain() {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.draining = true
	guard.answers[connectionCloseOK]++
	guard.changed.Broadcast()
}

func (guard *guard) abort() {
	guard.mu.Lock()
	guard.aborted = true
	guard.changed.Broadcast()
	guard.mu.Unlock()
	_ = guard.Conn.Close()
}

// refusal is why the guard ended the connection, if it did.
func (guard *guard) refusal() error {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	return guard.refused
}

func (guard *guard) Read(into []byte) (int, error) {
	for len(guard.prefix) == 0 && guard.left == 0 {
		if err := guard.frame(); err != nil {
			return 0, err
		}
	}
	if len(guard.prefix) > 0 {
		count := copy(into, guard.prefix)
		guard.prefix = guard.prefix[count:]
		return count, nil
	}
	count, err := guard.reader.Read(into[:min(len(into), guard.left)])
	guard.left -= count
	return count, err
}

func (guard *guard) refuse(format string, arguments ...any) error {
	err := fmt.Errorf(format, arguments...)
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if guard.refused == nil {
		guard.refused = err
	}
	return err
}

// frame reads the start of the next frame and decides about it.
func (guard *guard) frame() error {
	draining, err := guard.room()
	if err != nil {
		return err
	}
	start := guard.start[:7]
	if _, err := io.ReadFull(guard.reader, start); err != nil {
		return err
	}
	kind, channel, size := start[0], binary.BigEndian.Uint16(start[1:]), int(binary.BigEndian.Uint32(start[3:]))
	if size > maximumFrame-frameOverhead {
		return guard.refuse("the broker sent a frame of %d bytes, which is more than was agreed", size)
	}
	if channel > maximumChannel {
		return guard.refuse("the broker sent something for a channel nobody opened")
	}
	if draining && channel != 0 {
		_, err := guard.reader.Discard(size + 1)
		return err
	}
	looked := 0
	switch kind {
	case frameMethod:
		looked = 4
	case frameHeader:
		looked = 12
	case frameBody:
		if int64(size) > guard.unread {
			return guard.refuse("the broker sent more of a message than it announced")
		}
		guard.unread -= int64(size)
	case frameHeartbeat:
		if channel != 0 || size != 0 {
			return guard.refuse("the broker sent a heartbeat that is none")
		}
	default:
		return guard.refuse("this is no RabbitMQ broker, or not on its AMQP port")
	}
	if size < looked {
		return guard.refuse("the broker sent a frame that is cut short")
	}
	start = guard.start[:7+looked]
	if _, err := io.ReadFull(guard.reader, start[7:]); err != nil {
		return err
	}
	switch kind {
	case frameMethod:
		received := method{binary.BigEndian.Uint16(start[7:]), binary.BigEndian.Uint16(start[9:])}
		if (received[0] == 10) != (channel == 0) || !guard.answered(received) {
			return guard.refuse("the broker sent a method (%d.%d) nobody asked it for", received[0], received[1])
		}
	case frameHeader:
		tooLarge, err := guard.message(binary.BigEndian.Uint64(start[11:]), size)
		if err != nil {
			return err
		}
		if tooLarge {
			_, err := guard.reader.Discard(size - looked + 1)
			return err
		}
	}
	guard.prefix, guard.left = start, size-looked+1
	return nil
}

// room waits until what was read before has been worked off far enough.
func (guard *guard) room() (draining bool, err error) {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	for guard.unread == 0 && guard.held > readAhead && !guard.draining && !guard.aborted {
		guard.changed.Wait()
	}
	if guard.aborted {
		return false, net.ErrClosed
	}
	return guard.draining, nil
}

// message takes note of one that starts, and reports whether it is too large
// to be read.
func (guard *guard) message(size uint64, header int) (tooLarge bool, err error) {
	if guard.unread > 0 {
		return false, guard.refuse("the broker sent a message in the middle of another one")
	}
	limit := guard.policy.MaxResponseBytes
	if limit <= 0 {
		limit = safehttp.DefaultPolicy().MaxResponseBytes
	}
	if size > uint64(limit) {
		guard.stopAt(size)
		return true, nil
	}
	guard.mu.Lock()
	over := len(guard.waiting) >= guard.prefetch
	if !over {
		guard.waiting = append(guard.waiting, int64(size)+int64(header))
		guard.held += int64(size) + int64(header)
	}
	guard.mu.Unlock()
	if over {
		return false, guard.refuse("the broker sent more messages at once than it was asked for")
	}
	guard.unread = int64(size)
	return false, nil
}

// stopAt ends the subscription at a message that is too large, once the ones
// before it are stored and acknowledged: ending it under them would have them
// come again every time. The connection stays for the goodbye, without which
// the last acknowledgements might not be read.
func (guard *guard) stopAt(size uint64) {
	guard.mu.Lock()
	for len(guard.waiting) > 0 && !guard.draining && !guard.aborted {
		guard.changed.Wait()
	}
	first := !guard.draining
	guard.draining = true
	guard.mu.Unlock()
	if first {
		_ = guard.refuse("%w; it stays in the queue, and nothing behind it runs, until it is taken out",
			guard.policy.TooLarge(fmt.Sprintf("a message of %d bytes in the queue", size)))
		close(guard.tooLarge)
	}
}

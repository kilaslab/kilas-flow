package rabbitmq

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

const (
	// maximumFrame is RabbitMQ's own default, and maximumChannel leaves room
	// for the second channel that creating a queue takes.
	maximumFrame   = 128 << 10
	maximumChannel = 2
	// readAhead is how much may wait for its turn before the next message is
	// left with the network. A broker's messages are small as a rule and come
	// many at once; large ones come one after the other.
	readAhead = 1 << 20
	// headerExpansion is what a byte of a message's properties can take once the
	// client has read them: a header table made of nothing but tiny tables takes more
	// than fifty times its size, and a broker passes it on as it was published.
	headerExpansion = 64
	// roomPatience is how long a message waits for Settings.Room. Nothing is
	// read meanwhile, so it has to end before the broker's silence would.
	roomPatience = 2 * heartbeat
	// slowest is how many bytes a second a message has to arrive with, after
	// a first grace of silence: its room is taken from others.
	slowest = 16 << 10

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
// With it, what a connection holds at most is what waits within readAhead and
// the message that went past it; never more than Prefetch messages of the
// largest size. What all connections hold together is for Settings.Room to
// bound, which is asked for each message when its size is known and before it
// is read.
type guard struct {
	net.Conn
	reader *bufio.Reader
	// largest is the size of the largest message that is read.
	largest int64
	askRoom func(ctx context.Context, bytes int64) (release func(), err error)
	// open ends when messages are no longer wanted, and with it a wait for room.
	open  context.Context
	close context.CancelFunc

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
	// complete is when the message that is being read has to be there, and
	// zero without one.
	complete time.Time
	// answers counts the answers that are still to come.
	answers  map[method]int
	prefetch int
	// waiting holds the messages that are not yet released, oldest first.
	waiting  []heldMessage
	held     int64
	draining bool
	aborted  bool
	refused  error
	// stopped is closed when the subscription ends at a message that is not
	// read, and refused then says why.
	stopped chan struct{}
}

type heldMessage struct {
	bytes   int64
	release func()
	// whole is when all of it had been read.
	whole time.Time
}

func newGuard(socket net.Conn, settings Settings) *guard {
	guard := &guard{
		Conn: socket, largest: settings.MaxMessageBytes, askRoom: settings.Room,
		stopped: make(chan struct{}), answers: map[method]int{},
	}
	if guard.largest <= 0 {
		guard.largest = defaultLargest
	}
	if guard.askRoom == nil {
		guard.askRoom = func(context.Context, int64) (func(), error) { return func() {}, nil }
	}
	guard.open, guard.close = context.WithCancel(context.Background())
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
	_ = guard.Conn.SetReadDeadline(guard.nextRead())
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

// nextRead is next for a read, which a message that trickles in does not
// extend for ever. mu is held.
func (guard *guard) nextRead() time.Time {
	deadline := guard.next()
	if !guard.complete.IsZero() && guard.complete.Before(deadline) {
		return guard.complete
	}
	return deadline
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
	_ = guard.Conn.SetReadDeadline(guard.nextRead())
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
		oldest := guard.waiting[0]
		guard.waiting[0] = heldMessage{}
		guard.waiting = guard.waiting[1:]
		guard.held -= oldest.bytes
		oldest.release()
	}
	guard.changed.Broadcast()
}

// unclaimed reports whether a message has been here since before the moment
// given. The client drops what a broker sends for a consumer it does not have,
// and nobody would ever release it.
func (guard *guard) unclaimed(since time.Time) bool {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	return len(guard.waiting) > 0 && !guard.waiting[0].whole.IsZero() && guard.waiting[0].whole.Before(since)
}

// drain drops the messages still to come, for a connection that only waits for
// the answer to its goodbye.
func (guard *guard) drain() {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.draining = true
	guard.answers[connectionCloseOK]++
	guard.close()
	guard.changed.Broadcast()
}

func (guard *guard) abort() {
	guard.mu.Lock()
	guard.aborted = true
	for _, message := range guard.waiting {
		message.release()
	}
	guard.waiting, guard.held = nil, 0
	guard.close()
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
	return guard.refuseWith(triggerproblem.As(triggerproblem.UnexpectedAnswer, fmt.Errorf(format, arguments...)))
}

func (guard *guard) refuseWith(err error) error {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if guard.refused == nil {
		guard.refused = err
	}
	return err
}

// frame reads the start of the next frame and decides about it.
func (guard *guard) frame() error {
	guard.mu.Lock()
	draining, aborted := guard.draining, guard.aborted
	guard.mu.Unlock()
	if aborted {
		return net.ErrClosed
	}
	start := guard.start[:7]
	if _, err := io.ReadFull(guard.reader, start); err != nil {
		return err
	}
	// A server that expects TLS answers a client without it with an alert.
	if start[0] == 0x15 && start[1] == 0x03 {
		return guard.refuseWith(triggerproblem.As(triggerproblem.TLS, errors.New("the broker expects TLS on this port; turn on SSL in the credential")))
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
		if guard.unread -= int64(size); guard.unread == 0 && size > 0 {
			defer guard.whole()
		}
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
		wanted, err := guard.message(binary.BigEndian.Uint64(start[11:]), size)
		if err != nil {
			return err
		}
		if !wanted {
			_, err := guard.reader.Discard(size - looked + 1)
			return err
		}
	}
	guard.prefix, guard.left = start, size-looked+1
	return nil
}

// message decides about one that starts, before it is read. It waits until
// there is room for it, here and in Settings.Room, and reports whether it is
// still wanted then.
func (guard *guard) message(size uint64, header int) (wanted bool, err error) {
	if guard.unread > 0 {
		return false, guard.refuse("the broker sent a message in the middle of another one")
	}
	if size > uint64(guard.largest) {
		guard.stop(&TooLargeError{Size: int64(min(size, math.MaxInt64)), Limit: guard.largest})
		return false, nil
	}
	bytes := int64(size) + int64(header)*headerExpansion
	guard.mu.Lock()
	over := len(guard.waiting) >= guard.prefetch
	for !over && guard.held > readAhead && !guard.draining && !guard.aborted {
		guard.changed.Wait()
	}
	guard.mu.Unlock()
	if over {
		return false, guard.refuse("the broker sent more messages at once than it was asked for")
	}
	// Those before it are complete and need nothing more to be stored, so
	// whatever this waits for comes free without it.
	patience, cancel := context.WithTimeout(guard.open, roomPatience)
	defer cancel()
	release, err := guard.askRoom(patience, bytes)
	if err != nil {
		if guard.open.Err() == nil {
			guard.stop(fmt.Errorf("this server holds as many messages as it may, and had no room for one more of %d bytes within %s", size, roomPatience))
		}
		return false, nil
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if guard.draining || guard.aborted {
		release()
		return false, nil
	}
	message := heldMessage{bytes: bytes, release: release}
	if guard.unread = int64(size); size == 0 {
		message.whole = time.Now()
	} else {
		guard.complete = time.Now().Add(silence + time.Duration(size/slowest)*time.Second)
	}
	guard.waiting = append(guard.waiting, message)
	guard.held += bytes
	return true, nil
}

// whole notes that the last message has been read.
func (guard *guard) whole() {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.complete = time.Time{}
	if last := len(guard.waiting) - 1; last >= 0 {
		guard.waiting[last].whole = time.Now()
	}
}

// stop ends the subscription at a message that is not read, once the ones
// before it are stored and acknowledged: ending it under them would have them
// come again every time. The connection stays for the goodbye, without which
// the last acknowledgements might not be read.
func (guard *guard) stop(reason error) {
	guard.mu.Lock()
	for len(guard.waiting) > 0 && !guard.draining && !guard.aborted {
		guard.changed.Wait()
	}
	first := !guard.draining && !guard.aborted
	guard.draining = true
	guard.mu.Unlock()
	if first {
		_ = guard.refuseWith(reason)
		close(guard.stopped)
	}
}

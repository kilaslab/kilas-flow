package rabbitmq

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

func frameOf(kind byte, channel uint16, payload []byte) []byte {
	frame := []byte{kind}
	frame = binary.BigEndian.AppendUint16(frame, channel)
	frame = binary.BigEndian.AppendUint32(frame, uint32(len(payload)))
	return append(append(frame, payload...), 0xCE)
}

func methodFrame(channel, class, method uint16, rest ...byte) []byte {
	payload := binary.BigEndian.AppendUint16(nil, class)
	return frameOf(frameMethod, channel, append(binary.BigEndian.AppendUint16(payload, method), rest...))
}

func headerFrame(size uint64) []byte {
	payload := []byte{0, 60, 0, 0}
	payload = binary.BigEndian.AppendUint64(payload, size)
	return frameOf(frameHeader, 1, append(payload, 0, 0))
}

func messageFrames(body []byte) []byte {
	frames := append(methodFrame(1, 60, 60, 0), headerFrame(uint64(len(body)))...)
	for len(body) > 0 {
		size := min(len(body), maximumFrame-frameOverhead)
		frames = append(frames, frameOf(frameBody, 1, body[:size])...)
		body = body[size:]
	}
	return frames
}

// guarded is a guard over what a broker sends.
func guarded(t *testing.T, prefetch int, largest int64) (*guard, net.Conn) {
	t.Helper()
	near, far := net.Pipe()
	t.Cleanup(func() { _ = near.Close(); _ = far.Close() })
	guard := newGuard(near, safehttp.Policy{MaxResponseBytes: largest})
	guard.expect(prefetch)
	return guard, far
}

func TestTheGuardPassesWhatWasAgreedUnchanged(t *testing.T) {
	t.Parallel()
	guard, broker := guarded(t, 3, 1<<20)
	guard.ask(basicConsumeOK)
	sent := bytes.Join([][]byte{
		methodFrame(0, 10, 10, 0, 9), frameOf(frameHeartbeat, 0, nil), methodFrame(1, 60, 21, 1, 'k'),
		messageFrames(bytes.Repeat([]byte("large"), 60_000)), messageFrames(nil), messageFrames([]byte("small")),
	}, nil)
	go func() {
		// In pieces that no frame ends with.
		for rest := sent; len(rest) > 0; {
			count, err := broker.Write(rest[:min(len(rest), 1013)])
			if err != nil {
				return
			}
			rest = rest[count:]
		}
	}()
	received := make([]byte, len(sent))
	if _, err := io.ReadFull(guard, received); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(received, sent) {
		t.Error("the client was handed something else than the broker sent")
	}
}

// The client library trusts its broker. Each of these would end the process,
// have it wait for ever or fill its memory.
func TestTheGuardRefusesABrokerThatDoesNotKeepToTheProtocol(t *testing.T) {
	t.Parallel()
	small := messageFrames([]byte("x"))
	for name, test := range map[string]struct {
		sent []byte
		want string
	}{
		"a heartbeat on a channel":         {frameOf(frameHeartbeat, 1, nil), "heartbeat"},
		"a heartbeat with a payload":       {frameOf(frameHeartbeat, 0, []byte("x")), "heartbeat"},
		"another kind of frame":            {frameOf(4, 1, nil), "no RabbitMQ broker"},
		"another protocol":                 {[]byte("HTTP/1.1 400 Bad Request\r\n\r\n"), "more than was agreed"},
		"the header of another version":    {[]byte{'A', 0, 0, 0, 0, 0, 1, 0}, "no RabbitMQ broker"},
		"a channel nobody opened":          {methodFrame(9, 60, 60), "a channel nobody opened"},
		"a frame of 100 MB":                {append([]byte{frameBody, 0, 1}, binary.BigEndian.AppendUint32(nil, 100<<20)...), "more than was agreed"},
		"a method frame that is too short": {frameOf(frameMethod, 1, []byte{0}), "cut short"},
		"a reply nobody asked for":         {methodFrame(1, 60, 71), "nobody asked it for"},
		"an answer that comes twice":       {append(methodFrame(0, 10, 10), methodFrame(0, 10, 10)...), "nobody asked it for"},
		"a connection's method elsewhere":  {methodFrame(1, 10, 50), "nobody asked it for"},
		"a body nobody announced":          {frameOf(frameBody, 1, []byte("x")), "more of a message than it announced"},
		"a body longer than announced":     {append(headerFrame(1), frameOf(frameBody, 1, []byte("xx"))...), "more of a message than it announced"},
		"a message within a message":       {append(headerFrame(5), headerFrame(5)...), "in the middle"},
		"more messages than it may":        {bytes.Repeat(small, 3), "more messages at once"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			guard, broker := guarded(t, 2, 1<<20)
			go func() { _, _ = broker.Write(test.sent) }()
			_, err := io.Copy(io.Discard, guard)
			if err == nil || !strings.Contains(err.Error(), test.want) || guard.refusal() == nil {
				t.Fatalf("error = %v, want one about %q", err, test.want)
			}
		})
	}
}

func TestTheGuardReadsNoFurtherThanItMayHold(t *testing.T) {
	t.Parallel()
	const largest = 600 << 10
	guard, broker := guarded(t, 100, largest)
	message := messageFrames(make([]byte, largest))
	go func() {
		for range 10 {
			if _, err := broker.Write(message); err != nil {
				return
			}
		}
	}()
	read := make(chan struct{}, 100)
	go func() {
		for range 10 {
			if _, err := io.CopyN(io.Discard, guard, int64(len(message))); err != nil {
				return
			}
			read <- struct{}{}
		}
	}()
	// Two of them are past the megabyte that may wait.
	<-read
	<-read
	select {
	case <-read:
		t.Fatal("a third message was read while two wait")
	case <-time.After(200 * time.Millisecond):
	}
	for range 8 {
		guard.release()
		select {
		case <-read:
		case <-time.After(10 * time.Second):
			t.Fatal("reading did not go on after a message was released")
		}
	}
}

// Ended under them, the messages before the large one would be stored but not
// acknowledged, and so stored again at every new connection.
func TestAMessageThatIsTooLargeWaitsForTheOnesBeforeIt(t *testing.T) {
	t.Parallel()
	guard, broker := guarded(t, 10, 100)
	before := append(messageFrames([]byte("one")), messageFrames([]byte("two"))...)
	goodbye := methodFrame(0, 10, 51)
	guard.ask(connectionCloseOK)
	go func() {
		_, _ = broker.Write(before)
		_, _ = broker.Write(messageFrames(make([]byte, 101)))
		_, _ = broker.Write(messageFrames([]byte("behind it")))
		_, _ = broker.Write(goodbye)
	}()
	if _, err := io.CopyN(io.Discard, guard, int64(len(before))); err != nil {
		t.Fatal(err)
	}
	rest := make(chan []byte, 1)
	go func() {
		// The deliver method passes; what follows it does not.
		passed := make([]byte, len(methodFrame(1, 60, 60, 0))+len(goodbye))
		_, _ = io.ReadFull(guard, passed)
		rest <- passed
	}()
	guard.release()
	select {
	case <-guard.tooLarge:
		t.Fatal("the subscription ended with a message still to be stored")
	case <-time.After(100 * time.Millisecond):
	}
	guard.release()
	select {
	case <-guard.tooLarge:
	case <-time.After(10 * time.Second):
		t.Fatal("the message that is too large was not reported")
	}
	if err := guard.refusal(); err == nil || !strings.Contains(err.Error(), "101 bytes") || !strings.Contains(err.Error(), "outbound.max_response_bytes") {
		t.Errorf("refusal = %v, want the size and the setting", err)
	}
	if passed := <-rest; !bytes.HasSuffix(passed, goodbye) {
		t.Errorf("the client was handed %x, want nothing between the delivery and the goodbye", passed)
	}
}

func TestAReaderThatWaitsEndsWithTheConnection(t *testing.T) {
	t.Parallel()
	guard, broker := guarded(t, 10, 2<<20)
	message := messageFrames(make([]byte, 2<<20))
	go func() { _, _ = broker.Write(append(message, message...)) }()
	ended := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, guard); ended <- err }()
	time.Sleep(50 * time.Millisecond)
	guard.abort()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the reader still waits for room on a connection that is closed")
	}
}

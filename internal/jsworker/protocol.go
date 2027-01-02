package jsworker

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// A frame is the protocol's unit: a JSON header and a raw blob, each
// length-prefixed. The blob carries what is big and already encoded, such as
// a job's input, a node's items or the code's results, so it is never escaped
// into a JSON string.
//
// The server writes hello once, which the worker answers with ready once it
// has confined itself; then the server writes one run per job. While the job
// runs the worker may write call, which the server answers with reply, and it
// ends the job with done. Every frame of a job carries the job's nonce, so a frame
// left over from another job is refused rather than taken for this one's.
//
// A call carries an ID, which its reply repeats. Calls about other nodes, the
// static data and a query are answered at once, while the code waits; a helper call
// is answered when the server has done the work, while the code runs on, and
// several may be outstanding at once, so replies can arrive in any order.
type message struct {
	Type  string `json:"type"`
	Nonce string `json:"nonce,omitempty"`
	// ID pairs a reply with its call.
	ID int64 `json:"id,omitempty"`

	// hello: the deployment's ceiling, which every job is tightened to; the
	// live heap at which the worker's watchdog stops a script; and the
	// worker's address-space limit, where the platform has one.
	Limits       *jsrun.Limits `json:"limits,omitempty"`
	HeapCeiling  uint64        `json:"heapCeiling,omitempty"`
	AddressSpace uint64        `json:"addressSpace,omitempty"`
	// Node, when set, is the Node.js the worker is to become, for the engine
	// that runs on it.
	Node *NodeRuntime `json:"node,omitempty"`
	// Python says that the jobs are Python, and HeapCeiling the memory of their
	// interpreter.
	Python bool `json:"python,omitempty"`

	// ready: what the worker took from itself before its first job. It is
	// only ever logged: a worker's word is not what confines it.
	Confinement *confinement `json:"confinement,omitempty"`

	// run: the job, whose input is the blob, and for a Node.js worker its
	// code, analysed and wrapped.
	Job     *jsrun.Job         `json:"job,omitempty"`
	Program *jsrun.NodeProgram `json:"program,omitempty"`

	// call: Method is methodNode, methodItems or methodPair, asking for the node
	// Name, for its item at Index or all with jsrun.AllItems, or which of them
	// the input item at Index descends from; methodStatic,
	// asking for the static data of kind Name; methodHelper, asking a helper's
	// Request, whose data is the blob; or, from a Node.js worker, methodWait,
	// asking to be written to in Index milliseconds. reply: a node's view and its
	// items are the blob, Files the IDs of the files in those, and Found says there were any; a pairing is Index and Reason; the
	// static data is the blob, or Reason says why there is none; a helper's
	// Answer has its data in the blob.
	Method string   `json:"method,omitempty"`
	Name   string   `json:"name,omitempty"`
	Index  int      `json:"index"`
	Found  bool     `json:"found,omitempty"`
	Files  []string `json:"files,omitempty"`
	Reason string   `json:"reason,omitempty"`
	// Waited is how many milliseconds of a reply's time the server waited for memory.
	Waited  int64              `json:"waited,omitempty"`
	Request *jsrun.HostRequest `json:"request,omitempty"`
	Answer  *jsrun.HostAnswer  `json:"answer,omitempty"`

	// done: what the job produced, whose results are the blob, cut at
	// OutputSizes, and how it failed.
	Executed    *jsrun.Executed  `json:"executed,omitempty"`
	OutputSizes []int            `json:"outputSizes,omitempty"`
	Error       *jsrun.WireError `json:"error,omitempty"`
}

const (
	typeHello = "hello"
	typeReady = "ready"
	typeRun   = "run"
	typeCall  = "call"
	typeReply = "reply"
	typeDone  = "done"
)

// The questions a call may ask.
const (
	methodNode   = "node"
	methodItems  = "items"
	methodPair   = "pair"
	methodStatic = "static"
	// methodPrevious asks for the node that handed over the input item at Index.
	methodPrevious = "previous"
	// methodQuery, from a Node.js worker alone, asks for $jmespath's answer: Name
	// is the query, and the blob its data. The reply is the answer, or Reason.
	methodQuery  = "query"
	methodHelper = "helper"
	methodWait   = "wait"
)

// protocolError is a peer that broke the protocol: a frame too large, one
// that does not decode, or one out of turn. Only a broken or hostile peer
// writes one.
type protocolError struct{ reason string }

func (e *protocolError) Error() string { return "jsworker: " + e.reason }

func protocolViolation(format string, args ...any) error {
	return &protocolError{reason: fmt.Sprintf(format, args...)}
}

func writeFrame(w *bufio.Writer, m message, blob string) error {
	if err := writeHead(w, m, int64(len(blob))); err != nil {
		return err
	}
	if _, err := w.WriteString(blob); err != nil {
		return err
	}
	return w.Flush()
}

// unreadable is a file that could not be read to its end.
type unreadable struct{ cause error }

func (err *unreadable) Error() string { return "a file could not be read: " + err.cause.Error() }
func (err *unreadable) Unwrap() error { return err.cause }

// writeFileFrame is writeFrame for a file, which is never in memory as a whole. After an
// unreadable one the frame has no end.
func writeFileFrame(w *bufio.Writer, m message, file *jsrun.File) error {
	if err := writeHead(w, m, file.Size); err != nil {
		return err
	}
	part := make([]byte, min(file.Size, 64<<10))
	for left := file.Size; left > 0; {
		count, err := io.ReadFull(file, part[:min(left, int64(len(part)))])
		if err != nil {
			return &unreadable{unexpected(err)}
		}
		if _, err := w.Write(part[:count]); err != nil {
			return err
		}
		left -= int64(count)
	}
	return w.Flush()
}

func writeHead(w *bufio.Writer, m message, blob int64) error {
	var header bytes.Buffer
	encoder := json.NewEncoder(&header)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(m); err != nil {
		return fmt.Errorf("jsworker: encoding a %s frame: %w", m.Type, err)
	}
	if header.Len() > math.MaxUint32 || blob > math.MaxUint32 {
		return fmt.Errorf("jsworker: a %s frame is too large to send", m.Type)
	}
	var prefix [8]byte
	binary.BigEndian.PutUint32(prefix[:4], uint32(header.Len()))
	binary.BigEndian.PutUint32(prefix[4:], uint32(blob))
	if _, err := w.Write(prefix[:]); err != nil {
		return err
	}
	_, err := w.Write(header.Bytes())
	return err
}

// readFrame reads one frame, refusing a header or blob longer than its limit
// before allocating for it. A stream that ends between frames is io.EOF; one
// that ends inside a frame is io.ErrUnexpectedEOF.
func readFrame(r *bufio.Reader, headerLimit, blobLimit int64) (message, []byte, error) {
	var prefix [8]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return message{}, nil, err
	}
	headerSize, blobSize := int64(binary.BigEndian.Uint32(prefix[:4])), int64(binary.BigEndian.Uint32(prefix[4:]))
	if headerSize > headerLimit || blobSize > blobLimit {
		return message{}, nil, protocolViolation("a frame of %d+%d bytes, past the %d+%d allowed", headerSize, blobSize, headerLimit, blobLimit)
	}
	header := make([]byte, headerSize)
	if _, err := io.ReadFull(r, header); err != nil {
		return message{}, nil, unexpected(err)
	}
	blob := make([]byte, blobSize)
	if _, err := io.ReadFull(r, blob); err != nil {
		return message{}, nil, unexpected(err)
	}
	var m message
	if err := json.Unmarshal(header, &m); err != nil {
		return message{}, nil, protocolViolation("a frame that does not decode: %v", err)
	}
	return m, blob, nil
}

func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

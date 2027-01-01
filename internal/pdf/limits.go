package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// A file says itself how far its streams unpack, how long its lists are and what points
// at what, so a few bytes can stand for any amount of memory or time. Limits are how the
// one who reads it keeps a say.
type Limits struct {
	// Grow is asked before what was read takes this many bytes more than it ever did,
	// about. An error from it ends the reading.
	Grow func(bytes int64) error
	// GoOn is asked now and then. An error from it ends the reading.
	GoOn func() error
}

const (
	// growAtOnce is how much is asked for at a time. The first of it is not asked for.
	growAtOnce = 256 << 10
	// workAtOnce is how much is done between two questions whether to go on: a byte
	// that was unpacked is 1.
	workAtOnce = 1 << 20

	// maxObjects is how many objects a file may have, as the specification of PDF 1.7
	// has it (32000-1:2008, annex C).
	maxObjects = 8_388_607
	// maxLevels is how deep pages may be in each other. A file in which that leads round
	// in a circle ends there.
	maxLevels = 100
	// maxChain is how far streams of objects may lead on to each other.
	maxChain = 1000
	// maxLoading is how many objects may be needed at once to read another.
	maxLoading = 50
	// maxFilters is how often a stream may be packed.
	maxFilters = 16
	// maxColumns is how long a row of a stream packed with a predictor may be, and
	// maxFieldWidth the entry for an object in a stream of them.
	maxColumns    = 1 << 20
	maxFieldWidth = 64
	// maxMissing is how many pages in a row may be missing before the rest is taken to
	// be missing as well.
	maxMissing = 1000

	// maxHeldStream is how long a stream of objects may be unpacked to be kept.
	maxHeldStream = 256 << 10

	// What things take in memory, about, with the room that lists have to grow.
	entrySize   = 48  // an object's place in the file
	branchSize  = 192 // what is remembered of a part of the page tree
	elementSize = 56  // an element of an array
	dictSize    = 320 // a dictionary
	fieldSize   = 120 // an entry of a dictionary
	operandSize = 160 // an operand that waits for its operator
	fontSize    = 224 // a font of a page
	mappingSize = 320 // what a font says of a letter, and what finds it
	unpackSize  = 44 << 10
	indexSize   = 24 // where an object is in a stream of them
)

// stopped is the panic of a reading that one of its limits ended.
type stopped struct{ err error }

// counting counts what is read from a stream while it is unpacked, since it may be long
// and hold nothing.
type counting struct {
	from  io.Reader
	meter *meter
}

func (stream *counting) Read(into []byte) (int, error) {
	count, err := stream.from.Read(into)
	stream.meter.does(count + 1)
	return count, err
}

// meter counts what reading a file takes. A nil one counts nothing.
type meter struct {
	Limits
	// text is the text that was found, kept is for the page that is read, and passing
	// for the operator or the object that is read.
	text, kept, passing int64
	// held is for the streams of objects that are kept.
	held int64
	// asked is the most that these were together, as far as Grow knows.
	asked int64
	work  int64
	// over is what ended the reading.
	over error
}

func newMeter(limits Limits) *meter { return &meter{Limits: limits, asked: growAtOnce} }

// startAgain forgets what an attempt took that came to nothing. What was asked for stays.
func (meter *meter) startAgain() { meter.text, meter.kept, meter.passing, meter.held = 0, 0, 0, 0 }

// takes counts what is there only for a while.
func (meter *meter) takes(bytes int64) {
	if meter != nil {
		meter.passing += bytes
		meter.check()
	}
}

// keeps counts what stays until the page was read.
func (meter *meter) keeps(bytes int64) {
	if meter != nil {
		meter.kept += bytes
		meter.check()
	}
}

// holds counts what stays until it is given back with a negative number.
func (meter *meter) holds(bytes int64) {
	if meter != nil {
		meter.held += bytes
		meter.check()
	}
}

// shows counts text that was found. The list it is added to needs room to grow.
func (meter *meter) shows(bytes int) {
	if meter != nil {
		meter.text += int64(bytes) * 5 / 2
		meter.check()
	}
}

func (meter *meter) check() {
	more := meter.text + meter.kept + meter.passing + meter.held - meter.asked
	if more <= 0 || meter.Grow == nil {
		return
	}
	more = max(more, growAtOnce, meter.asked/8)
	if err := meter.Grow(more); err != nil {
		meter.over = err
		panic(stopped{err})
	}
	meter.asked += more
}

// does counts work.
func (meter *meter) does(work int) {
	if meter == nil || meter.GoOn == nil {
		return
	}
	if meter.work += int64(work); meter.work < workAtOnce {
		return
	}
	meter.work = 0
	if err := meter.GoOn(); err != nil {
		meter.over = err
		panic(stopped{err})
	}
}

// now and since give back what takes counted in between.
func (meter *meter) now() int64 {
	if meter == nil {
		return 0
	}
	return meter.passing
}

func (meter *meter) since(before int64) {
	if meter != nil {
		meter.passing = before
	}
}

// Text is the text of all pages of a file, one below the other. An error of the limits comes back as it is.
//
// A file whose table of objects is missing or wrong is read once more from the objects
// that are found in it. The first error stands where that leads nowhere.
func Text(file []byte, limits Limits) (text string, err error) {
	meter := newMeter(limits)
	defer func() {
		if meter.over != nil {
			text, err = "", meter.over
		}
	}()
	text, pages, err := textOf(meter, func() (*Reader, error) {
		return newReader(bytes.NewReader(file), int64(len(file)), nil, meter)
	})
	if meter.over != nil || err == nil && pages > 0 || errors.Is(err, ErrInvalidPassword) {
		return text, err
	}
	meter.startAgain()
	if again, found, failed := textOf(meter, func() (*Reader, error) { return rebuilt(file, meter) }); failed == nil && found > 0 {
		return again, nil
	}
	return text, err
}

// textOf is the text of a file that open opens, and how many pages it has.
func textOf(meter *meter, open func() (*Reader, error)) (text string, pages int, err error) {
	defer recoverTo(&err, func() { text = "" })
	reader, err := open()
	if err != nil {
		return "", 0, &OpenError{err}
	}
	var all strings.Builder
	missing := 0
	pages = reader.NumPage()
	for number := 1; number <= pages && missing < maxMissing; number++ {
		meter.does(1)
		page := reader.Page(number)
		if page.V.IsNull() {
			missing++
			continue
		}
		missing = 0
		if all.Len() > 0 {
			all.WriteByte('\n')
		}
		if err := page.text(&all); err != nil {
			return "", pages, fmt.Errorf("page %d has no readable text layer: %w", number, err)
		}
	}
	return strings.TrimSpace(all.String()), pages, nil
}

// OpenError is that a file is no PDF that can be read.
type OpenError struct{ err error }

func (err *OpenError) Error() string { return err.err.Error() }
func (err *OpenError) Unwrap() error { return err.err }

// caught is the error of a panic.
func caught(panicked any) error {
	switch panicked := panicked.(type) {
	case stopped:
		return panicked.err
	case error:
		return errors.New(panicked.Error())
	default:
		return errors.New(fmt.Sprint(panicked))
	}
}

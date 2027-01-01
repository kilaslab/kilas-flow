package pdf

import (
	"bytes"
	"errors"
	"io"
)

// A file ends with a table of where its objects are. Where a program left that out, where
// the file was cut off, or where something was put in front of it, the objects are still
// there, each with its number before it.

// found is an object's place in a file.
type found struct {
	// at is where the number begins, and id and generation what it is.
	at         int64
	id         uint32
	generation uint16
}

// headerWithin is how far into a file its header may be.
const headerWithin = 1024

// rebuilt opens a file by its objects, without its table of them. Where a number is there
// more than once, the last is the newest.
func rebuilt(file []byte, meter *meter) (r *Reader, err error) {
	defer recoverTo(&err, func() { r = nil })
	size, f := int64(len(file)), bytes.NewReader(file)
	if !bytes.Contains(file[:min(len(file), headerWithin)], []byte("%PDF-")) {
		return nil, errors.New("not a PDF file: no header")
	}
	r = &Reader{f: f, end: size, meter: meter}
	trailer := dict{}
	var streams []found
	places := map[uint32]int64{}
	put := func(entry xref, at int64) {
		id := entry.ptr.id
		if before, known := places[id]; known && before > at || id >= maxObjects {
			return
		}
		r.xref = meter.ensureXrefLen(r.xref, int(id))
		r.xref[id], places[id] = entry, at
		meter.keeps(entrySize)
	}
	// keep takes over what a trailer says, and a later one is newer.
	keep := func(said object) {
		entries, _ := said.(dict)
		for _, key := range []name{"Root", "Encrypt", "ID"} {
			if entries[key] != nil {
				trailer[key] = entries[key]
			}
		}
	}
	read := func(at int64) (read object) {
		defer func() {
			if failed := recover(); failed != nil {
				if limit, isLimit := failed.(stopped); isLimit {
					panic(limit)
				}
				read = nil
			}
		}()
		return r.buffer(io.NewSectionReader(f, at, size-at), at).readObject()
	}
	var current *found
	// ends looks at the dictionary of the object that is over.
	ends := func(until int) {
		if current == nil {
			return
		}
		head := file[current.at:until]
		switch {
		case bytes.Contains(head, []byte("/ObjStm")):
			streams = append(streams, *current)
		case bytes.Contains(head, []byte("/XRef")):
			if defined, isObject := read(current.at).(objdef); isObject {
				if table, isStream := defined.obj.(stream); isStream {
					keep(table.hdr)
				}
			}
		case trailer["Root"] == nil && bytes.Contains(head, []byte("/Catalog")):
			if defined, isObject := read(current.at).(objdef); isObject {
				if catalog, isDict := defined.obj.(dict); isDict && catalog["Type"] == name("Catalog") {
					trailer["Root"] = defined.ptr
				}
			}
		}
		current = nil
	}
	for at := 0; at < len(file); {
		// The words that matter all have a letter that is rare elsewhere.
		next := bytes.IndexAny(file[at:], "bt")
		if next < 0 {
			break
		}
		meter.does(next + 1)
		at += next
		switch {
		case bytes.HasPrefix(file[at:], []byte("bj")) && at > 0 && file[at-1] == 'o':
			if object, isOne := numbered(file, at-1); isOne {
				ends(int(object.at))
				current = &object
				put(xref{ptr: objptr{object.id, object.generation}, offset: object.at}, object.at)
			}
			at += 2
		case bytes.HasPrefix(file[at:], []byte("tream")) && at > 0 && file[at-1] == 's' && current != nil:
			ends(at - 1)
			// What is packed in it is no part of the file's own.
			if over := bytes.Index(file[at:], []byte("endstream")); over >= 0 {
				meter.does(over)
				at += over + len("endstream")
			} else {
				at += len("tream")
			}
		case bytes.HasPrefix(file[at:], []byte("trailer")):
			ends(at)
			at += len("trailer")
			keep(read(int64(at)))
		default:
			at++
		}
	}
	ends(len(file))
	if trailer["Encrypt"] != nil {
		r.trailer = trailer
		if err := r.initEncrypt(""); err != nil {
			return nil, err
		}
	}
	for _, stream := range streams {
		r.unpack(stream, put)
	}
	if trailer["Root"] == nil {
		return nil, errors.New("malformed PDF: no catalog")
	}
	r.trailer = trailer
	return r, nil
}

// unpack finds the objects in a stream of them. One that cannot be read has none.
func (r *Reader) unpack(stream found, put func(xref, int64)) {
	defer func() {
		if failed := recover(); failed != nil {
			if limit, isLimit := failed.(stopped); isLimit {
				panic(limit)
			}
		}
	}()
	at := objptr{stream.id, stream.generation}
	value := r.resolve(objptr{}, at)
	b := r.buffer(value.Reader(), 0)
	b.allowEOF = true
	count := value.Key("N").Int64()
	for index := int64(0); index < count && !b.eof; index++ {
		r.meter.does(1)
		id, isNumber := b.readToken().(int64)
		if _, hasPlace := b.readToken().(int64); !isNumber || !hasPlace || id <= 0 || id >= maxObjects {
			return
		}
		put(xref{ptr: objptr{uint32(id), 0}, inStream: true, stream: at, offset: index}, stream.at)
	}
}

// numbered reads the two numbers before the word obj at a place.
func numbered(file []byte, at int) (object found, isOne bool) {
	generation, begins, isOne := numberBefore(file, at)
	if !isOne || generation > 65535 {
		return found{}, false
	}
	id, begins, isOne := numberBefore(file, begins)
	if !isOne || id <= 0 || id >= maxObjects || begins > 0 && !isSpace(file[begins-1]) && !isDelim(file[begins-1]) && !bytes.HasSuffix(file[:begins], []byte("endobj")) {
		return found{}, false
	}
	return found{at: int64(begins), id: uint32(id), generation: uint16(generation)}, true
}

// numberBefore reads the digits before a place and the blanks between, at least one.
func numberBefore(file []byte, at int) (number, begins int, isOne bool) {
	end := at
	for end > 0 && isSpace(file[end-1]) {
		end--
	}
	begins = end
	for begins > 0 && file[begins-1] >= '0' && file[begins-1] <= '9' && end-begins < 8 {
		begins--
	}
	if end == at || begins == end {
		return 0, 0, false
	}
	for _, digit := range file[begins:end] {
		number = number*10 + int(digit-'0')
	}
	return number, begins, true
}

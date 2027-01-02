package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// file is a PDF of the given objects, numbered from 1. The first is the catalog.
func file(trailer string, objects ...string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	at := make([]int, len(objects))
	for i, object := range objects {
		at[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R %s >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, trailer, start)
	return out.Bytes()
}

func packed(content string) string {
	var out bytes.Buffer
	into := zlib.NewWriter(&out)
	_, _ = into.Write([]byte(content))
	_ = into.Close()
	return out.String()
}

func streamOf(entries, content string) string {
	return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(content), entries, content)
}

func flate(content string) string { return streamOf("/Filter /FlateDecode", packed(content)) }

const (
	catalog = "<< /Type /Catalog /Pages 2 0 R >>"
	onePage = "<< /Type /Pages /Count 1 /Kids [3 0 R] >>"
	page    = "<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F 5 0 R >> >> >>"
	font    = "<< /Type /Font /Encoding /WinAnsiEncoding >>"
)

// nested is a stream that is packed often.
func nested(content string, times int) string {
	for range times {
		content = packed(content)
	}
	return streamOf("/Filter ["+strings.Repeat("/FlateDecode ", times)+"]", content)
}

// xrefStream is a PDF whose table of objects is a stream with the given entries.
func xrefStream(entries, content string) []byte {
	head := "%PDF-1.7\n"
	return []byte(fmt.Sprintf("%s1 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", head,
		streamOf("/Type /XRef /Root 2 0 R "+entries, content), len(head)))
}

var errFull = errors.New("the memory is full")

// read reads file with room bytes, and fails when it takes much more than that.
func read(t *testing.T, file []byte, room int64) (string, error) {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	most := make(chan uint64)
	done := make(chan struct{})
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	go func() {
		var highest uint64
		for {
			var now runtime.MemStats
			runtime.ReadMemStats(&now)
			highest = max(highest, now.HeapAlloc)
			select {
			case <-done:
				most <- highest
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	left := room
	started := time.Now()
	text, err := Text(file, Limits{GoOn: ctx.Err, Grow: func(bytes int64) error {
		if left < bytes {
			return errFull
		}
		left -= bytes
		return nil
	}})
	took := time.Since(started)
	close(done)
	highest := <-most
	if took > 40*time.Second {
		t.Errorf("went on for %v", took)
	}
	// Go collects garbage when there is as much of it as there is in use.
	if grew := int64(highest) - int64(before.HeapAlloc); grew > 3*room+24<<20 {
		t.Errorf("took %d MB with room for %d MB", grew>>20, room>>20)
	}
	if err != nil && len(err.Error()) > 1000 {
		t.Errorf("the error has %d letters", len(err.Error()))
	}
	return text, err
}

func TestTextTakesNoMoreThanItMay(t *testing.T) {
	const room = 8 << 20
	many := func(count int, each string) string { return strings.Repeat(each, count) }
	contents := func(content string) []byte { return file("", catalog, onePage, page, flate(content), font) }
	withFont := func(content, mapping string) []byte {
		return file("", catalog, onePage, page, flate(content), "<< /Type /Font /Encoding /Identity-H /ToUnicode 6 0 R >>", flate(mapping))
	}
	withFilter := func(filter string) []byte {
		return file("", catalog, onePage, page, "<< /Length 2 /Filter "+filter+" >>\nstream\nBT\nendstream", font)
	}

	for name, tried := range map[string]struct {
		file []byte
		full bool // whether it takes more than there is
	}{
		"much text":                 {contents("BT /F 1 Tf " + many(400_000, "(this is a line of much text) Tj ")), true},
		"one long text":             {contents("BT /F 1 Tf (" + many(12<<20, "a") + ") Tj"), true},
		"one long hex text":         {contents("BT /F 1 Tf <" + many(12<<20, "61") + "> Tj"), true},
		"one long name":             {contents("/" + many(12<<20, "a")), true},
		"one long word":             {contents(many(12<<20, "a")), true},
		"one long list":             {contents("[" + many(4<<20, "1 ") + "] TJ"), true},
		"lists in a list":           {contents("[" + many(1<<20, "[]") + "] TJ"), true},
		"no operator":               {contents(many(4<<20, "1 ")), true},
		"many entries":              {contents("<<" + many(1<<20, "/a 1 ") + ">> x"), true},
		"packed often":              {file("", catalog, onePage, page, nested("BT /F 1 Tf "+many(400_000, "(this is a line of much text) Tj "), 5), font), true},
		"too many filters":          {file("", catalog, onePage, page, nested("BT", 40), font), false},
		"packed nothing":            {file("", catalog, onePage, page, nested(hollow, 3), font), false},
		"many letters":              {withFont("BT /F 1 Tf <0001> Tj", "1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfchar "+many(1<<20, "<0001> <0041> ")+"endbfchar"), true},
		"many letters, said":        {withFont("BT /F 1 Tf <0001> Tj", "1 begincodespacerange <0000> <ffff> endcodespacerange 999999999999 beginbfchar <0001> <0041> endbfchar 999999999999 beginbfrange <0001> <0002> <0041> endbfrange"), false},
		"many ranges":               {withFont("BT /F 1 Tf <0001> Tj", many(1<<18, "1 beginbfrange <0001> <0002> <0041> endbfrange ")), true},
		"many code spaces":          {withFont("BT /F 1 Tf <0001> Tj", many(1<<18, "1 begincodespacerange <0000> <ffff> endcodespacerange ")), true},
		"a letter that is long":     {withFont("BT /F 1 Tf <"+many(100_000, "01")+"> Tj", "1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <01> <"+many(10_000, "0041")+"> endbfchar"), true},
		"one very long letter":      {withFont("BT /F 1 Tf <01> Tj", "1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <01> <"+many(512<<10, "0041")+"> endbfchar"), true},
		"dictionaries open":         {contents(many(1<<18, "0 dict begin ")), true},
		"a dictionary stays open":   {contents(many(100, "<<"+strings.ReplaceAll(manyNames(20_000), " 5 0 R", " 1")+">> begin x ")), true},
		"many things are defined":   {contents("0 dict begin " + defined(200_000)), true},
		"small dictionaries":        {contents("[" + many(40_000, "<</a 1>>") + "] TJ"), true},
		"a list without its end":    {file("", catalog, onePage, page, streamOf("", "BT [<4"), font), false},
		"a mapping without its end": {file("", catalog, onePage, page, flate("BT /F 1 Tf <01> Tj"), "<< /Type /Font /ToUnicode 6 0 R >>", streamOf("", "1 beginbfchar <41")), false},
		"many levels of pages":      {levels(5000), false},
		"a text without its end":    {contents("BT /F 1 Tf <61"), false},
		"half a letter at the end":  {contents("BT /F 1 Tf <6"), false},
		"a filter that is a text":   {withFilter("(" + many(1<<20, "\x01") + ")"), false},
		"a filter that is long":     {withFilter("/" + many(1<<20, "a")), false},
		"a filter that is deep":     {withFilter(many(900, "<< /a ") + "(" + many(1<<20, "\x01") + ")" + many(900, " >>")), false},
		"a word for a filter":       {withFilter(many(1<<20, "\x01")), false},
		"a long number":             {withFilter(many(1<<20, "1")), false},
		"letters looked for long":   {withFont("BT /F 1 Tf <"+many(2<<20, "0002")+"> Tj", "1 begincodespacerange <0000> <ffff> endcodespacerange 1000 beginbfchar "+many(1000, "<0001> <0041> ")+"endbfchar"), true},
		"many fonts":                {file("", catalog, onePage, "<< /Type /Page /Contents 4 0 R /Resources 6 0 R >>", flate("BT"), font, "<< /Font << "+manyNames(200_000)+" >> >>"), true},
		"many streams":              {file("", catalog, onePage, "<< /Type /Page /Contents ["+many(200_000, "4 0 R ")+"] >>", flate(many(1<<20, " ")), font), true},
		"many pages, said":          {file("", catalog, "<< /Type /Pages /Count 9000000000 /Kids [3 0 R] >>", page, flate("BT /F 1 Tf (a) Tj"), font), false},
		"the same page":             {file("", catalog, "<< /Type /Pages /Count 100000 /Kids ["+many(100_000, "3 0 R ")+"] >>", page, flate("BT /F 1 Tf "+many(1000, "(this is a line of much text) Tj ")), font), true},
		"pages in a circle":         {file("", catalog, "<< /Type /Pages /Count 9 /Kids [2 0 R 2 0 R] >>"), false},
		"parents in a circle":       {file("", catalog, onePage, "<< /Type /Page /Parent 3 0 R /Contents 4 0 R >>", flate("BT (a) Tj"), font), false},
		"tables in a circle":        {circle(), false},
		"objects in a stream each":  {inItself(), false},
		"a stream after itself":     {afterItself(), false},
		"a length of itself":        {file("", catalog, onePage, page, "<< /Length 4 0 R >>\nstream\n\nendstream", font), false},
		"many objects, said":        {xrefStream("/Size 8000000 /W [1 2 1]", ""), true},
		"more objects, said":        {xrefStream("/Size 90000000000 /W [1 2 1]", ""), false},
		"fewer than none":           {xrefStream("/Size -1 /W [1 2 1]", ""), false},
		"a far object":              {xrefStream("/Size 2 /Index [8000000 1] /W [1 2 1]", "\x01\x00\x09\x00"), true},
		"a farther object":          {xrefStream("/Size 2 /Index [90000000000 1] /W [1 2 1]", "\x01\x00\x09\x00"), false},
		"an object before all":      {xrefStream("/Size 2 /Index [-5 1] /W [1 2 1]", "\x01\x00\x09\x00"), false},
		"wide entries":              {xrefStream("/Size 2 /W [1 2000000000 1]", ""), false},
		"entries of nothing":        {xrefStream("/Size 2 /Index [0 9000000000] /W [0 0 0]", ""), true},
		"long rows":                 {xrefStream("/Size 2 /W [1 2 1] /Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 9000000000 >>", packed("")), false},
		"a far object in a table":   {bytes.Replace(file("", catalog, onePage), []byte("xref\n0 3\n"), []byte("xref\n8000000 3\n"), 1), true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := read(t, tried.file, room)
			if tried.full && !errors.Is(err, errFull) {
				t.Errorf("ended with %v, not with the memory", err)
			}
			if !tried.full && errors.Is(err, errFull) {
				t.Errorf("took all memory")
			}
			t.Log(err)
		})
	}
}

// hollow is packed, long, and holds nothing.
var hollow = "\x78\x9c" + strings.Repeat("\x00\x00\x00\xff\xff", 2<<20) + "\x01\x00\x00\xff\xff\x00\x00\x00\x01"

// defined defines count names, each with an operator that nobody knows after it.
func defined(count int) string {
	var out strings.Builder
	for i := range count {
		fmt.Fprintf(&out, "1 /a%d (%s) def x ", i, "a value of some letters")
	}
	return out.String()
}

// levels is a PDF with a page that so many parts of the page tree are around.
func levels(count int) []byte {
	objects := []string{catalog}
	for number := range count {
		objects = append(objects, fmt.Sprintf("<< /Type /Pages /Count 1 /Kids [%d 0 R] >>", number+3))
	}
	return file("", append(objects, "<< /Type /Page >>")...)
}

func manyNames(count int) string {
	var out strings.Builder
	for i := range count {
		fmt.Fprintf(&out, "/F%d 5 0 R ", i)
	}
	return out.String()
}

func circle() []byte {
	whole := file("/Prev 1000000", catalog, onePage, page, flate("BT"), font)
	at := bytes.Index(whole, []byte("xref\n0 "))
	return bytes.Replace(whole, []byte("/Prev 1000000"), []byte(fmt.Sprintf("/Prev %7d", at)), 1)
}

// inStream is a PDF whose catalog is in the stream of objects 3, made from entries.
func inStream(entries string, three byte) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	list := out.Len()
	fmt.Fprintf(&out, "3 0 obj\n%s\nendobj\n", streamOf("/Type /ObjStm "+entries, "9 0 "+strings.Repeat(" ", 60)))
	table := out.Len()
	content := string([]byte{0, 0, 0, 0, 2, 0, 3, 0, 2, 0, 3, 0, three, 0, 3, 0})
	if three == 1 {
		content = content[:12] + string([]byte{1, 0, byte(list), 0})
	}
	fmt.Fprintf(&out, "4 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n",
		streamOf("/Type /XRef /Root 1 0 R /Size 4 /W [1 2 1]", content), table)
	return out.Bytes()
}

func inItself() []byte    { return inStream("/N 1 /First 4", 2) }
func afterItself() []byte { return inStream("/N 999999999999 /First 4 /Extends 3 0 R", 1) }

func TestTextStopsWhenItIsTold(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	for name, content := range map[string]string{
		"text":            flate("BT /F 1 Tf " + strings.Repeat("(a) Tj ", 1<<20)),
		"packed nothing":  nested(hollow, 3),
		"names not known": flate("BT " + strings.Repeat("0 dict begin x ", 20_000)),
		"rows of nothing": streamOf("/Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 0 >>",
			packed(strings.Repeat("\x02", 8<<20))),
	} {
		_, err := Text(file("", catalog, onePage, page, content, font), Limits{GoOn: ctx.Err})
		if err != context.Canceled {
			t.Errorf("%s ended with %v", name, err)
		}
	}
}

func TestTextOfPages(t *testing.T) {
	const pages = 300
	leaf := func(content int) string {
		return fmt.Sprintf("<< /Type /Page /Contents %d 0 R /Resources << /Font << /F 3 0 R >> >> >>", content)
	}
	objects := []string{catalog, "", font}
	var kids, want []string
	for number := range pages {
		content := 4 + number
		objects = append(objects, flate(fmt.Sprintf("BT /F 1 Tf (page %d) Tj T* (\\344 end) Tj ET", number)))
		want = append(want, fmt.Sprintf("\npage %d\nä end", number))
		switch {
		case number%100 == 99:
			// Pages written in place, in a branch written in place.
			kids[len(kids)-1] = fmt.Sprintf("<< /Type /Pages /Count 2 /Kids [%s %s] >>", kids[len(kids)-1], leaf(content))
		default:
			kids = append(kids, leaf(content))
		}
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", pages, strings.Join(kids, " "))
	text, err := read(t, file("", objects...), 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(strings.Join(want, "\n")); text != want {
		t.Errorf("got %q\nnot %q", text[:200], want[:200])
	}
}

// A page is found without reading all pages before it again.
func TestTextOfManyPagesIsRead(t *testing.T) {
	const pages = 20_000
	objects := []string{catalog, fmt.Sprintf("<< /Type /Pages /Count %d /Kids [", pages), font, flate("BT /F 1 Tf (a page) Tj")}
	var kids strings.Builder
	for range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objects)+1)
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F 3 0 R >> >> >>")
	}
	objects[1] += kids.String() + "] >>"
	started := time.Now()
	asked := int64(0)
	text, err := Text(file("", objects...), Limits{Grow: func(bytes int64) error { asked += bytes; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(text, "a page"); count != pages {
		t.Errorf("read %d pages", count)
	}
	t.Logf("%v, asked for %d KB", time.Since(started), asked>>10)
	if asked > 16<<20 {
		t.Errorf("asked for %d MB", asked>>20)
	}
}

// inStreams is the PDF of the given objects with all that are no streams themselves in
// streams of a hundred, each followed by so many spaces.
func inStreams(spaces int, objects ...string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	table := make([]byte, 7)
	place := func(kind byte, at, index int) {
		table = append(table, kind, byte(at>>24), byte(at>>16), byte(at>>8), byte(at), byte(index>>8), byte(index))
	}
	next, streams := len(objects)+1, []string{}
	var heads, bodies strings.Builder
	count := 0
	end := func() {
		if count == 0 {
			return
		}
		streams = append(streams, streamOf(fmt.Sprintf("/Type /ObjStm /N %d /First %d /Filter /FlateDecode", count, heads.Len()),
			packed(heads.String()+bodies.String()+strings.Repeat(" ", spaces))))
		heads.Reset()
		bodies.Reset()
		count = 0
	}
	for index, object := range objects {
		if strings.HasSuffix(object, "endstream") {
			place(1, out.Len(), 0)
			fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", index+1, object)
			continue
		}
		place(2, next+len(streams), count)
		fmt.Fprintf(&heads, "%d %d ", index+1, bodies.Len())
		bodies.WriteString(object + " ")
		if count++; count == 100 {
			end()
		}
	}
	end()
	for index, stream := range streams {
		place(1, out.Len(), 0)
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", next+index, stream)
	}
	at := out.Len()
	place(1, at, 0)
	fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", next+len(streams),
		streamOf(fmt.Sprintf("/Type /XRef /Root 1 0 R /Size %d /W [1 4 2] /Filter /FlateDecode", next+len(streams)+1), packed(string(table))), at)
	return out.Bytes()
}

// Every object of a stream unpacked it again: 10,000 pages took 15 times as long.
func TestTextUnpacksAStreamOfObjectsOnce(t *testing.T) {
	const pages = 2000
	objects := []string{catalog, fmt.Sprintf("<< /Type /Pages /Count %d /Kids [", pages), font}
	var kids strings.Builder
	for number := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objects)+1)
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /Font << /F 3 0 R >> >> >>", len(objects)+2),
			flate(fmt.Sprintf("BT /F 1 Tf (page %d) Tj", number+1)))
	}
	objects[1] += kids.String() + "] >>"
	work := 0
	want, err := Text(file("", objects...), Limits{GoOn: func() error { work++; return nil }})
	if err != nil || strings.Count(want, "page ") != pages {
		t.Fatalf("%d pages, %v", strings.Count(want, "page "), err)
	}
	for spaces, limit := range map[int]int{0: work + 1, maxHeldStream: 1 << 20} {
		if spaces > 0 && testing.Short() {
			continue
		}
		unpacked, asked := 0, int64(0)
		got, err := Text(inStreams(spaces, objects...), Limits{
			GoOn: func() error { unpacked++; return nil },
			Grow: func(bytes int64) error { asked += bytes; return nil },
		})
		if err != nil || got != want {
			t.Errorf("with %d spaces: another text, %v", spaces, err)
		}
		if unpacked > limit || asked > 3<<20 {
			t.Errorf("with %d spaces: unpacked %d MB and asked for %d KB", spaces, unpacked, asked>>10)
		}
	}
}

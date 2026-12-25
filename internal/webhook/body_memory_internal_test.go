package webhook

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// What is asked for before a body is decoded is about what it takes then, for any
// kind of body, and never far too little.
func TestTheWeightOfABodyIsKnownBeforeItIsDecoded(t *testing.T) {
	const size = 400_000
	list := func(value string) string {
		return "[" + strings.TrimSuffix(strings.Repeat(value+",", size/(len(value)+1)), ",") + "]"
	}
	numbered := func(format string) string {
		var text strings.Builder
		for index := 0; text.Len() < size; index++ {
			fmt.Fprintf(&text, format, index)
		}
		return text.String()
	}
	for name, body := range map[string][2]string{
		"text":        {"application/json", `{"t":"` + strings.Repeat("x", size) + `"}`},
		"objects":     {"application/json", list(`{"a":0}`)},
		"rows":        {"application/json", list(`{"id":12345,"name":"Someone","mail":"someone@example.com","ok":true}`)},
		"wide":        {"application/json", list(`{"a":0,"b":0,"c":0,"d":0,"e":0,"f":0,"g":0,"h":0,"i":0,"j":0}`)},
		"lists":       {"application/json", list(`[]`)},
		"nested":      {"application/json", list(`[[[0]]]`)},
		"numbers":     {"application/json", list(`0`)},
		"said to be":  {"text/plain", " \n" + list(`{"a":0}`)},
		"form":        {"application/x-www-form-urlencoded", "a=" + strings.Repeat("x", size)},
		"many fields": {"application/x-www-form-urlencoded", strings.TrimSuffix(numbered("field%d=b&")[:100_000], "&")},
		"parts":       {"multipart/form-data; boundary=b", numbered("--b\r\nContent-Disposition: form-data; name=\"f%d\"\r\n\r\nx\r\n") + "--b--\r\n"},
		"xml":         {"text/xml", "<r>" + numbered("<a%d>x</a%[1]d>") + "</r>"},
		"attributes":  {"application/soap+xml", "<r>" + strings.Repeat(`<a b="c"/>`, size/10) + "</r>"},
	} {
		raw := []byte(body[1])
		takes, said := runmemory.Size(decodeBody(raw, body[0])), int64(len(raw))+decodedBytes(raw, body[0])
		if said < takes*7/10 {
			t.Errorf("%s: %d KB are asked for, and it takes %d", name, said>>10, takes>>10)
		}
		// A form's fields are held a second time while they are read.
		if said > 3*takes+4*int64(len(raw)) && name != "many fields" && name != "xml" {
			t.Errorf("%s: %d KB are asked for, and it takes only %d", name, said>>10, takes>>10)
		}
	}
}

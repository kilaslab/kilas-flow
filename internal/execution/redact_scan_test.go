package execution

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

var redactScanSeeds = []string{
	`{"a":1,"b":[true,null,"x"],"c":{"d":"e"}}`,
	`{"headers":{"Authorization":"Bearer abc","accept":"*/*"},"body":{"token":["a",{"b":"}"}],"n":1}}`,
	`{"X-Api-Key":"k","x_api_key":{"deep":[1,2]},"apiKey":3,"API KEY":null,"api.key":true}`,
	`[{"name":"Authorization","value":"secret"},{"value":"secret","name":"cookie"}]`,
	`[{"name":"customer 1","value":"kept"},{"NAME":"accept","value":"kept"}]`,
	`{"name":["token"],"value":"kept"}`,
	`{"name":{"name":"token","value":"secret"},"value":"kept"}`,
	`{"tok\u0065n":"secret","na\u006de":"cookie","value":"secret"}`,
	`{"to\u212Aen":"kelvin sign","PASSWORD":"p","mot de passé":"kept"}`,
	"{\"to\u212aen\":\"kelvin sign\"}",
	`{"a":"\ud83d\ude00","token":"s"}`, `{"a":"\ud800","token":"s"}`,
	"{\"a\":\"\xff\",\"token\":\"s\"}",
	` { "token" : "s" , "a" : [ ] } `, `{"token":-1.5e3,"b":2}`, `{"token":{},"b":[]}`, `{"token":[]}`,
	`{"token":"a","token":"b"}`, `{"name":"token","name":"x","value":"v"}`,
	`{"a":"\"token\":\"not a key\"","b\\":"\\"}`, `{"a":"token","b":"password"}`,
	`"token"`, `12345678901234567890`, `null`, `[]`, `{"":""}`,
	`{"xproxyauthorizationandmore":"kept","x-hub-signature-256":"s","xx-token":"kept","x":"kept"}`,
}

// matchesDecoding fails when the scan keeps something the decoding path
// withholds, or changes anything it keeps.
func matchesDecoding(t *testing.T, payload []byte) {
	t.Helper()
	if !json.Valid(payload) {
		return
	}
	before := bytes.Clone(payload)
	scanned, ok := redactScan(payload)
	if !bytes.Equal(before, payload) {
		t.Fatalf("redactScan(%q) changed its argument", before)
	}
	if !ok {
		return
	}
	if !json.Valid(scanned) {
		t.Fatalf("redactScan(%q) = %q, which is not JSON", payload, scanned)
	}
	var value any
	if err := json.Unmarshal(scanned, &value); err != nil {
		// Valid text the decoder refuses, such as a number out of range: the
		// decoding path passes those through as they are.
		return
	}
	got, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var original any
	if err := json.Unmarshal(payload, &original); err != nil {
		// The refused part sat under a sensitive key and is gone.
		return
	}
	if want := redactDecoded(payload); !bytes.Equal(got, want) {
		t.Fatalf("redactScan(%q)\n got %s\nwant %s", payload, got, want)
	}
}

func TestRedactScanMatchesDecoding(t *testing.T) {
	t.Parallel()
	for _, seed := range redactScanSeeds {
		if !json.Valid([]byte(seed)) {
			t.Errorf("seed %q is not JSON", seed)
		}
		matchesDecoding(t, []byte(seed))
	}
	// Every listed name, in the spellings headers and fields use.
	for name := range sensitiveKeys {
		if len(name)+1 >= normalizedKeyRoom {
			t.Errorf("normalizedKeyRoom %d is too small for x%s", normalizedKeyRoom, name)
		}
		for _, key := range []string{name, strings.ToUpper(name), "x-" + name, name[:1] + "_" + name[1:], "X." + name, name + "s", "my" + name} {
			for _, shape := range []string{`{%q:"v","b":1}`, `{"a":{%q:["v"]}}`, `[{"name":%q,"value":"v"}]`, `[{"value":"v","name":%q}]`} {
				matchesDecoding(t, fmt.Appendf(nil, shape, key))
			}
		}
	}
}

func TestRedactReturnsACleanPayloadAsItIs(t *testing.T) {
	t.Parallel()
	payload := json.RawMessage(`{"z":1,"a":{"id":12345678901234567890},"name":"Dewi","value":1.50}`)
	if got := Redact(payload); string(got) != string(payload) {
		t.Errorf("Redact(%s) = %s, want it unchanged", payload, got)
	}
	if got, want := string(Redact(json.RawMessage(`{"z":1.50,"token":{"a":[1]},"a":2}`))), `{"z":1.50,"token":"[redacted]","a":2}`; got != want {
		t.Errorf("Redact = %s, want %s", got, want)
	}
}

func FuzzRedactScanMatchesDecoding(f *testing.F) {
	for _, seed := range redactScanSeeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(matchesDecoding)
}

func BenchmarkRedact(b *testing.B) {
	item := `{"id":%d,"name":"customer %d","price":10,"qty":3,"note":"a line of ordinary text that travels with the row"}`
	var clean []string
	for index := range 1000 {
		clean = append(clean, fmt.Sprintf(item, index, index))
	}
	rows := "[" + strings.Join(clean, ",") + "]"
	for name, payload := range map[string]string{
		"clean":  rows,
		"secret": `{"headers":{"authorization":"Bearer abc"},"rows":` + rows + `}`,
	} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			for b.Loop() {
				Redact(json.RawMessage(payload))
			}
		})
	}
}

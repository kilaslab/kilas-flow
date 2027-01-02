package nodes_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// A lookup column holds a list, and an item has one value of it: the record
// whose list has the value is the one, and a list is matched as a whole.
func TestAirtableUpdateMatchesALookupColumn(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		value any
		all   bool
		// want are the places in the table of the records written.
		want []int
	}{
		"one value, the first record": {value: "Solo", want: []int{0}},
		"one value, every record":     {value: "Solo", all: true, want: []int{0, 2}},
		"a value later in the list":   {value: "Medan", all: true, want: []int{2}},
		"the whole list":              {value: []any{"Solo", "Medan"}, all: true, want: []int{2}},
		"a number in a list":          {value: "12", all: true, want: []int{3}},
		"a list in another order":     {value: []any{"Medan", "Solo"}, all: true},
		"a part of a value":           {value: "Sol", all: true},
	} {
		harness := newAirtableHarness(t)
		ids := harness.fake.add(harness.fake.table(),
			map[string]any{"Kota": []any{"Solo"}, "Status": "baru"},
			map[string]any{"Kota": []any{"Jogja"}, "Status": "baru"},
			map[string]any{"Kota": []any{"Solo", "Medan"}, "Status": "baru"},
			map[string]any{"Kota": []any{12.0}, "Status": "baru"},
			map[string]any{"Status": "baru"},
		)
		output, err := harness.run(airtableParameters("update", map[string]any{
			"columns": airtableAutoColumns("Kota"), "options": map[string]any{"updateAllMatches": test.all},
		}), itemsOf(map[string]any{"Kota": test.value, "Status": "kirim"}), false)
		if len(test.want) == 0 {
			if err == nil || !strings.Contains(err.Error(), "no record matches Kota") {
				t.Errorf("%s: %v, want no match", name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var written []int
		for index, id := range ids {
			if harness.fake.find(harness.fake.table(), id).fields["Status"] == "kirim" {
				written = append(written, index)
			}
		}
		if !reflect.DeepEqual(written, test.want) || len(output[0]) != len(test.want) {
			t.Errorf("%s: wrote records %v and gave %d items, want %v", name, written, len(output[0]), test.want)
		}
	}
}

// Files and options typed by hand are a list as text. They go out as the list,
// with typecast too, where a new option is made. Other text is left as it is.
func TestAirtableReadsAListWrittenAsText(t *testing.T) {
	t.Parallel()
	for written, want := range map[string]any{
		`[{"url":"https://toko.example/nota.pdf","filename":"nota.pdf"}]`: []any{map[string]any{"url": "https://toko.example/nota.pdf", "filename": "nota.pdf"}},
		` ["merah","biru"] `:                      []any{"merah", "biru"},
		`{"url":"https://toko.example/nota.pdf"}`: `{"url":"https://toko.example/nota.pdf"}`,
		`[merah`:        `[merah`,
		`Toko Bu O'Nah`: `Toko Bu O'Nah`,
	} {
		for _, operation := range []string{"create", "update"} {
			harness := newAirtableHarness(t)
			ids := harness.fake.add(harness.fake.table(), map[string]any{"Nama": "Sari"})
			value := map[string]any{"Lampiran": written, "Nama": written, "Jenis": "Belum ada"}
			matching := []any{}
			if operation == "update" {
				value["id"], matching = ids[0], []any{"id"}
			}
			_, err := harness.run(airtableParameters(operation, map[string]any{
				"columns": map[string]any{"mappingMode": "defineBelow", "value": value, "matchingColumns": matching, "schema": []any{
					map[string]any{"id": "id", "type": "string", "readOnly": true},
					map[string]any{"id": "Lampiran", "type": "array"},
					map[string]any{"id": "Nama", "type": "string"},
					map[string]any{"id": "Jenis", "type": "options", "options": []any{map[string]any{"name": "Kopi", "value": "Kopi"}}},
				}},
				"options": map[string]any{"typecast": true},
			}), itemsOf(map[string]any{}), false)
			if err != nil {
				t.Errorf("%s %s: %v", operation, written, err)
				continue
			}
			call := harness.fake.received()[0]
			// A text column keeps the text, whatever it looks like.
			sent := map[string]any{"Lampiran": want, "Nama": written, "Jenis": "Belum ada"}
			if got := fieldsOf(call.records()[0]); !reflect.DeepEqual(got, sent) || call.Body["typecast"] != true {
				t.Errorf("%s %s: sent %#v, want %#v", operation, written, got, sent)
			}
		}
	}
}

// Fields to ignore that the item does not have change nothing, and neither
// does a box left empty.
func TestAirtableIgnoresOnlyFieldsThatAreThere(t *testing.T) {
	t.Parallel()
	for _, ignored := range []any{"", "  ", ",", "gudang", nil} {
		harness := newAirtableHarness(t)
		if _, err := harness.run(airtableParameters("create", map[string]any{
			"columns": airtableAutoColumns(), "options": map[string]any{"ignoreFields": ignored},
		}), itemsOf(map[string]any{"Nama": "Sari", "Kota": "Solo"}), false); err != nil {
			t.Fatal(err)
		}
		if got := fieldsOf(harness.fake.received()[0].records()[0]); !reflect.DeepEqual(got, map[string]any{"Nama": "Sari", "Kota": "Solo"}) {
			t.Errorf("ignoring %#v sent %#v", ignored, got)
		}
	}
}

// What would lead a request to another address is refused before one is sent.
func TestAirtableSendsNothingToAnAddressBentByAnID(t *testing.T) {
	t.Parallel()
	for name, parameters := range map[string]map[string]any{
		"a record above":      {"id": ".."},
		"a record in another": {"id": "rec00000000000001/../../appOTHERBASE00001"},
		"a table above":       {"id": "rec00000000000001", "table": airtableLocator("id", "..")},
		"a base above":        {"id": "rec00000000000001", "base": airtableLocator("id", "..")},
	} {
		harness := newAirtableHarness(t)
		for _, operation := range []string{"get", "deleteRecord"} {
			if _, err := harness.run(airtableParameters(operation, parameters), itemsOf(map[string]any{}), false); err == nil || len(harness.fake.received()) != 0 {
				t.Errorf("%s, %s: %v after %d requests, want it refused first", operation, name, err, len(harness.fake.received()))
			}
		}
	}
	// A table's name may hold a slash; it stays one name.
	harness := newAirtableHarness(t)
	harness.fake.tables = append(harness.fake.tables, &fakeTable{id: "tblSECONDTABLE001", name: "Stok/Gudang"})
	ids := harness.fake.add(harness.fake.tables[1], map[string]any{"Nama": "Kopi"})
	if _, err := harness.run(airtableParameters("get", map[string]any{"id": ids[0], "table": airtableLocator("id", "Stok/Gudang")}), itemsOf(map[string]any{}), false); err != nil {
		t.Fatal(err)
	}
	if call := harness.fake.received()[0]; call.Method != http.MethodGet || call.Path != "/v0/"+fakeAirtableBase+"/Stok%2FGudang/"+ids[0] {
		t.Errorf("asked %s %s", call.Method, call.Path)
	}
}

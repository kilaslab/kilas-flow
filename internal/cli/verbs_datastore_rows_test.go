package cli

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const skuFilter = `{"type":"and","filters":[{"columnName":"sku","condition":"eq","value":"A-1"}]}`

// Each row verb sends the operation it names, with the filter and the values in
// the shape the API reads.
func TestDatastoreRowVerbsSendTheirOperation(t *testing.T) {
	const rows = apiPrefix + "/datastores/ds_1/rows"
	for name, test := range map[string]struct {
		args                      []string
		method, path, query, body string
		header, value             string
		answer, quiet             string
	}{
		"get": {
			args: []string{"get", "ds_1", "7"}, method: http.MethodGet, path: rows + "/7",
			answer: `{"id":7,"sku":"A-1"}`, quiet: "7",
		},
		"count": {
			args: []string{"count", "ds_1", "--where", "sku=A-1"}, method: http.MethodGet, path: rows + "/count",
			query: url.Values{"filter": {skuFilter}}.Encode(), answer: `{"count":3}`, quiet: "3",
		},
		"count without a condition": {
			args: []string{"count", "ds_1"}, method: http.MethodGet, path: rows + "/count", answer: `{"count":0}`, quiet: "0",
		},
		"insert": {
			args:   []string{"insert", "ds_1", "--values", `{"sku":"A-1"}`, "--idempotency-key", "k1"},
			method: http.MethodPost, path: rows, body: `{"values":{"sku":"A-1"}}`,
			header: "Idempotency-Key", value: "k1", answer: `{"id":7,"sku":"A-1"}`, quiet: "7",
		},
		"update": {
			args:   []string{"update", "ds_1", "--where", "sku=A-1", "--values", `{"qty":5}`, "--if-updated-at", "2026-12-22T00:00:00Z"},
			method: http.MethodPut, path: rows, body: `{"filter":` + skuFilter + `,"values":{"qty":5},"ifUpdatedAt":"2026-12-22T00:00:00Z"}`,
			answer: `{"matched":2,"rows":[{"id":7},{"id":8}]}`, quiet: "7\n8",
		},
		"upsert": {
			args:   []string{"upsert", "ds_1", "--where", "sku=A-1", "--values", `{"qty":5}`, "--idempotency-key", "k2"},
			method: http.MethodPost, path: rows + "/upsert", body: `{"filter":` + skuFilter + `,"values":{"qty":5}}`,
			header: "Idempotency-Key", value: "k2", answer: `{"inserted":true,"matched":0,"rows":[{"id":9}]}`, quiet: "9",
		},
		"increment by one": {
			args:   []string{"increment", "ds_1", "qty", "--where", "sku=A-1"},
			method: http.MethodPost, path: rows + "/increment", body: `{"filter":` + skuFilter + `,"column":"qty","amount":1}`,
			answer: `{"matched":1,"rows":[{"id":7}]}`, quiet: "7",
		},
		"increment by an amount": {
			args:   []string{"increment", "ds_1", "qty", "--where", "sku=A-1", "--amount", "-2.5"},
			method: http.MethodPost, path: rows + "/increment", body: `{"filter":` + skuFilter + `,"column":"qty","amount":-2.5}`,
			answer: `{"matched":1,"rows":[{"id":7}]}`, quiet: "7",
		},
		"delete": {
			args:   []string{"delete", "ds_1", "--where", "sku=A-1", "--yes"},
			method: http.MethodDelete, path: rows, body: `{"filter":` + skuFilter + `}`,
			answer: `{"deleted":1,"rows":[{"id":7}]}`, quiet: "7",
		},
		"import status": {
			args: []string{"import-status", "ds_1", "job_1"}, method: http.MethodGet, path: rows + "/import/job_1",
			answer: `{"id":"job_1","state":"running"}`, quiet: "running",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var header http.Header
			api := newRecordingAPI(map[string]http.HandlerFunc{
				test.path: func(w http.ResponseWriter, r *http.Request) {
					header = r.Header
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, test.answer)
				},
			})
			srv := stubAPI(t, api.routesFor(t))
			args := append([]string{"datastore", "rows"}, test.args...)
			code, _, stdout, stderr := runCLI(t, Env{
				Args: append(args, "--url", srv.URL, "--quiet"), Getenv: homeEnv(t.TempDir(), nil), TTY: true,
			})
			if code != ExitOK || strings.TrimSpace(stdout) != test.quiet {
				t.Fatalf("exit = %d stdout = %q, want %q (stderr=%q)", code, stdout, test.quiet, stderr)
			}
			call := api.last(t)
			if call.Method != test.method || call.Path != test.path || call.Query != test.query {
				t.Errorf("call = %s %s?%s, want %s %s?%s", call.Method, call.Path, call.Query, test.method, test.path, test.query)
			}
			if test.body == "" {
				if call.Body != "" {
					t.Errorf("body = %q, want none", call.Body)
				}
			} else {
				sameJSON(t, call.Body, test.body)
			}
			if test.header != "" && header.Get(test.header) != test.value {
				t.Errorf("%s = %q, want %q", test.header, header.Get(test.header), test.value)
			}
		})
	}
}

func TestDatastoreRowsListSendsFilterSortAndSelect(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/datastores/ds_1/rows": jsonBody(http.StatusOK, `{"items":[]}`),
	})
	srv := stubAPI(t, api.routesFor(t))
	code, _, stdout, _ := runCLI(t, Env{
		Args: []string{"datastore", "rows", "ds_1", "--where", "qty=3", "--where", "sku=A=1", "--match", "any", "--sort", "qty:desc",
			"--sort", "sku", "--select", "sku", "--limit", "5", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d (stdout=%q)", code, stdout)
	}
	want := url.Values{
		"filter": {`{"type":"or","filters":[{"columnName":"qty","condition":"eq","value":3},{"columnName":"sku","condition":"eq","value":"A=1"}]}`},
		"sort":   {"qty:desc", "sku"}, "select": {"sku"}, "limit": {"5"},
	}.Encode()
	if call := api.last(t); call.Query != want {
		t.Errorf("query = %s\nwant    %s", call.Query, want)
	}
}

// A --where value is JSON when it is JSON and text otherwise, and a number
// keeps every digit it was written with.
func TestWhereValues(t *testing.T) {
	for given, want := range map[string]string{
		"a=text":                 `"text"`,
		"a=":                     `""`,
		"a=3":                    `3`,
		"a=9007199254740993":     `9007199254740993`,
		"a=true":                 `true`,
		"a=null":                 `null`,
		`a="123"`:                `"123"`,
		"a=0812":                 `"0812"`,
		"a=2026-12-22T00:00:00Z": `"2026-12-22T00:00:00Z"`,
	} {
		filter, err := (&rowFilterFlags{where: stringListFlag{given}, match: "all"}).render()
		if err != nil {
			t.Errorf("%s: %v", given, err)

			continue
		}
		if whole := `{"type":"and","filters":[{"columnName":"a","condition":"eq","value":` + want + `}]}`; string(filter) != whole {
			t.Errorf("%s renders %s, want %s", given, filter, whole)
		}
	}
}

// A write that does not say which rows is refused before anything is sent, and
// so is one whose arguments cannot mean anything.
func TestDatastoreRowWritesRefuseBeforeSending(t *testing.T) {
	values := []string{"--values", `{"qty":1}`}
	for name, args := range map[string][]string{
		"update without a condition":    append([]string{"update", "ds_1"}, values...),
		"upsert without a condition":    append([]string{"upsert", "ds_1"}, values...),
		"increment without a condition": {"increment", "ds_1", "qty"},
		"delete without a condition":    {"delete", "ds_1", "--yes"},
		"an empty filter":               {"delete", "ds_1", "--filter", `{"type":"and","filters":[]}`, "--yes"},
		"both ways of saying which":     {"delete", "ds_1", "--where", "id=1", "--filter", skuFilter, "--yes"},
		"a condition with no value":     {"delete", "ds_1", "--where", "id", "--yes"},
		"no values":                     {"insert", "ds_1"},
		"values that are not an object": {"insert", "ds_1", "--values", `[1]`},
		"values that are null":          {"insert", "ds_1", "--values", `null`},
		"values that are not JSON":      {"insert", "ds_1", "--values", `qty=1`},
		"no file":                       {"import", "ds_1"},
		"a file of an unknown kind":     {"import", "ds_1", "--file", "rows.xlsx"},
		"an unknown format":             {"import", "ds_1", "--file", "-", "--format", "xml"},
		"an empty file":                 {"import", "ds_1", "--file", "-"},
	} {
		t.Run(name, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{})
			srv := stubAPI(t, api.routesFor(t))
			full := append(append([]string{"datastore", "rows"}, args...), "--url", srv.URL, "--json")
			code, _, stdout, _ := runCLI(t, Env{Args: full, Getenv: homeEnv(t.TempDir(), nil)})
			if code != ExitUsage || envelopeFailure(envelope(t, stdout)) != "usage" {
				t.Errorf("exit = %d stdout = %q, want a usage error", code, stdout)
			}
			if len(api.calls) != 0 {
				t.Errorf("the refused call was sent: %+v", api.calls)
			}
		})
	}
}

func TestDatastoreRowsImportSaysWhatTheFileHolds(t *testing.T) {
	for name, test := range map[string]struct {
		file, stdin, media, query string
		flags                     []string
	}{
		"csv":    {file: "rows.csv", media: "text/csv"},
		"json":   {file: "rows.json", media: "application/json"},
		"ndjson": {file: "rows.jsonl", media: "application/x-ndjson"},
		"stdin":  {stdin: `[{"sku":"A-1"}]`, media: "application/json"},
		"named":  {stdin: "sku\nA-1\n", media: "text/csv", flags: []string{"--format", "csv"}},
		"keyed":  {file: "rows.csv", media: "text/csv", query: "async=true&timezone=Asia%2FJakarta&upsertOn=sku", flags: []string{"--upsert-on", "sku", "--timezone", "Asia/Jakarta", "--async"}},
	} {
		t.Run(name, func(t *testing.T) {
			var media string
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/datastores/ds_1/rows/import": func(w http.ResponseWriter, r *http.Request) {
					media = r.Header.Get("Content-Type")
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"inserted":1,"updated":0,"skipped":0,"failed":[]}`)
				},
			})
			srv := stubAPI(t, api.routesFor(t))
			file, body := "-", test.stdin
			if test.file != "" {
				body = "the bytes as they are"
				file = writeFixture(t, test.file, body)
			}
			args := append([]string{"datastore", "rows", "import", "ds_1", "--file", file, "--url", srv.URL, "--json"}, test.flags...)
			code, _, stdout, _ := runCLI(t, Env{Args: args, Stdin: strings.NewReader(test.stdin), Getenv: homeEnv(t.TempDir(), nil)})
			if code != ExitOK {
				t.Fatalf("exit = %d (stdout=%q)", code, stdout)
			}
			if call := api.last(t); media != test.media || call.Query != test.query || call.Body != body {
				t.Errorf("sent %q as %q with %q, want %q as %q with %q", call.Body, media, call.Query, body, test.media, test.query)
			}
		})
	}
}

func TestDatastoreRowsImportTakesAnArrayOverMCP(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/datastores/ds_1/rows/import": jsonBody(http.StatusOK, `{"inserted":1}`),
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	answer := session.call("datastore_rows_import", map[string]any{"datastore_id": "ds_1", "document": []any{map[string]any{"sku": "A-1"}}})
	if answer.isError {
		t.Fatalf("an inline array was refused: %q", answer.text)
	}
	sameJSON(t, api.last(t).Body, `[{"sku":"A-1"}]`)

	object := session.request("tools/call", map[string]any{"name": "datastore_rows_import",
		"arguments": map[string]any{"datastore_id": "ds_1", "document": map[string]any{"sku": "A-1"}}})
	if object["error"] == nil {
		t.Errorf("an object was accepted as a file of rows: %v", object)
	}
	array := session.request("tools/call", map[string]any{"name": "workflow_validate", "arguments": map[string]any{"document": []any{}}})
	if array["error"] == nil {
		t.Errorf("an array was accepted as a workflow: %v", array)
	}
}

// Deleting rows needs the user's word but not a tenant-wide key: the server lets
// a datastore:write token do it. The same holds when the operation is reached
// by id.
func TestDatastoreRowsDeleteAsksConsentAndAllowsAScopedToken(t *testing.T) {
	for name, args := range map[string][]string{
		"the verb": {"datastore", "rows", "delete", "ds_1", "--where", "id=1"},
		"the id":   {"api", "delete-datastore-rows", "--path", "id=ds_1", "--body", `{"filter":` + skuFilter + `}`},
	} {
		t.Run(name, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/auth/me":              jsonBody(http.StatusOK, identityWithScopes),
				operationsPath:                      jsonBody(http.StatusOK, servedDocument([3]string{http.MethodDelete, "/api/v1/datastores/{id}/rows", "delete-datastore-rows"})),
				apiPrefix + "/datastores/ds_1/rows": jsonBody(http.StatusOK, `{"deleted":1,"rows":[{"id":1}]}`),
			})
			srv := stubAPI(t, api.routesFor(t))
			env := func(extra ...string) Env {
				return Env{Args: append(append([]string{}, args...), append([]string{"--url", srv.URL, "--token", "k", "--json"}, extra...)...),
					Getenv: homeEnv(t.TempDir(), nil)}
			}

			code, _, stdout, _ := runCLI(t, env())
			if code != ExitRefused || envelopeFailure(envelope(t, stdout)) != confirmationCode {
				t.Fatalf("without --yes: exit = %d stdout = %q", code, stdout)
			}
			if len(api.calls) != 0 {
				t.Fatalf("the unconfirmed delete sent %+v", api.calls)
			}

			if code, _, stdout, _ := runCLI(t, env("--yes")); code != ExitOK {
				t.Fatalf("a scoped token was refused: exit = %d stdout = %q", code, stdout)
			}
			if last := api.calls[len(api.calls)-1]; last.Method != http.MethodDelete {
				t.Errorf("last call = %+v, want the delete", last)
			}
		})
	}
}

package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The short form of a row filter, over the listing and the count. isEmpty and
// isNotEmpty compare with nothing, so their value may be anything, empty or
// left out, wherever they stand among the others. `value=` used to be read as
// no value at all, and took every value of the request with it.
func TestTheShortRowFilterTakesConditionsWithoutAValue(t *testing.T) {
	handler, _ := newDatastoreAPI(t, repository.DefaultTenantID)
	created := requestJSON[datastoreResource](t, handler, http.MethodPost, "/api/v1/datastores",
		map[string]any{"name": "Leads", "columns": []map[string]string{
			{"name": "company", "type": "string"}, {"name": "score", "type": "number"}, {"name": "notes", "type": "string"},
		}}, http.StatusCreated)
	base := "/api/v1/datastores/" + created.ID + "/rows"
	for _, row := range []map[string]any{
		{"company": "Kopi Senja", "score": 65, "notes": "call back"},
		{"company": "Toko Makmur", "score": 87},
		{"company": "Bengkel Jaya", "score": 23, "notes": ""},
	} {
		requestJSON[rowResource](t, handler, http.MethodPost, base, map[string]any{"values": row}, http.StatusCreated)
	}

	for _, row := range []struct{ name, query, want string }{
		{"an empty value", "columnName=notes&condition=isEmpty&value=", "Toko Makmur, Bengkel Jaya"},
		{"no value", "columnName=notes&condition=isEmpty", "Toko Makmur, Bengkel Jaya"},
		{"null", "columnName=notes&condition=isEmpty&value=null", "Toko Makmur, Bengkel Jaya"},
		{"a value it ignores", "columnName=notes&condition=isEmpty&value=x", "Toko Makmur, Bengkel Jaya"},
		{"isNotEmpty", "columnName=notes&condition=isNotEmpty&value=", "Kopi Senja"},
		{"first of two, empty", "match=all&columnName=notes&condition=isEmpty&value=&columnName=score&condition=gt&value=50", "Toko Makmur"},
		{"first of two, left out", "match=all&columnName=notes&condition=isEmpty&columnName=score&condition=gt&value=50", "Toko Makmur"},
		{"last of two, empty", "match=all&columnName=score&condition=gt&value=50&columnName=notes&condition=isEmpty&value=", "Toko Makmur"},
		{"last of two, left out", "match=all&columnName=score&condition=gt&value=50&columnName=notes&condition=isEmpty", "Toko Makmur"},
		{"two without a value", "match=all&columnName=notes&condition=isEmpty&columnName=score&condition=isNotEmpty", "Toko Makmur, Bengkel Jaya"},
		{"an empty text to compare with", "columnName=notes&condition=eq&value=", "Bengkel Jaya"},
		{"the whole filter, no value", "filter=" + url.QueryEscape(`{"type":"and","filters":[{"columnName":"notes","condition":"isEmpty"}]}`), "Toko Makmur, Bengkel Jaya"},
		{"the whole filter, an empty value", "filter=" + url.QueryEscape(`{"type":"and","filters":[{"columnName":"notes","condition":"isEmpty","value":""}]}`), "Toko Makmur, Bengkel Jaya"},
	} {
		t.Run(row.name, func(t *testing.T) {
			listed := requestJSON[struct {
				Items []rowResource `json:"items"`
			}](t, handler, http.MethodGet, base+"?"+row.query, nil, http.StatusOK)
			names := make([]string, 0, len(listed.Items))
			for _, item := range listed.Items {
				name, _ := item["company"].(string)
				names = append(names, name)
			}
			if got := strings.Join(names, ", "); got != row.want {
				t.Errorf("listed %s, want %s", got, row.want)
			}
			counted := requestJSON[struct {
				Count int `json:"count"`
			}](t, handler, http.MethodGet, base+"/count?"+row.query, nil, http.StatusOK)
			if counted.Count != len(listed.Items) {
				t.Errorf("counted %d, but %d were listed", counted.Count, len(listed.Items))
			}
		})
	}

	// A condition that does compare still needs its value, and a spare one
	// still belongs to nothing.
	for _, query := range []string{
		"columnName=score&condition=eq",
		"columnName=score&condition=eq&columnName=notes&condition=isEmpty",
		"columnName=score&condition=eq&value=1&value=2",
		"columnName=notes&condition=isEmpty&value=&value=1",
		"columnName=score&condition=eq&value=1&condition=isEmpty",
	} {
		for _, path := range []string{base, base + "/count"} {
			if answer := doJSON(t, handler, http.MethodGet, path+"?"+query, nil); answer.Code != http.StatusUnprocessableEntity || !strings.Contains(answer.Body.String(), "must line up") {
				t.Errorf("GET %s?%s = %d %s, want 422", path, query, answer.Code, answer.Body)
			}
		}
	}
}

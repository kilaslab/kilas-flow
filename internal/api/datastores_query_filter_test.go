package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The short form of a row filter, over the listing and the count. isEmpty and
// isNotEmpty compare with nothing, so their value may be anything or empty, and
// may be left out where no other condition needs one. `value=` used to be read
// as no value at all, and took every value of the request with it.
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
		{"company": "A;B", "score": 1},
		{"company": "x", "score": 2},
	} {
		requestJSON[rowResource](t, handler, http.MethodPost, base, map[string]any{"values": row}, http.StatusCreated)
	}

	const everyone = "Kopi Senja, Toko Makmur, Bengkel Jaya, A;B, x"
	for _, row := range []struct{ name, query, want string }{
		{"an empty value", "columnName=notes&condition=isEmpty&value=", "Toko Makmur, Bengkel Jaya, A;B, x"},
		{"no value", "columnName=notes&condition=isEmpty", "Toko Makmur, Bengkel Jaya, A;B, x"},
		{"null", "columnName=notes&condition=isEmpty&value=null", "Toko Makmur, Bengkel Jaya, A;B, x"},
		{"a value it ignores", "columnName=notes&condition=isEmpty&value=x", "Toko Makmur, Bengkel Jaya, A;B, x"},
		{"isNotEmpty", "columnName=notes&condition=isNotEmpty&value=", "Kopi Senja"},
		{"first of two, empty", "match=all&columnName=notes&condition=isEmpty&value=&columnName=score&condition=gt&value=50", "Toko Makmur"},
		{"last of two, empty", "match=all&columnName=score&condition=gt&value=50&columnName=notes&condition=isEmpty&value=", "Toko Makmur"},
		{"two without a value", "match=all&columnName=notes&condition=isEmpty&columnName=score&condition=isNotEmpty", "Toko Makmur, Bengkel Jaya, A;B, x"},
		{"an empty text to compare with", "columnName=notes&condition=eq&value=", "Bengkel Jaya"},
		{"the whole filter, no value", "filter=" + url.QueryEscape(`{"type":"and","filters":[{"columnName":"notes","condition":"isEmpty"}]}`), "Toko Makmur, Bengkel Jaya, A;B, x"},
		{"the whole filter, an empty value", "filter=" + url.QueryEscape(`{"type":"and","filters":[{"columnName":"notes","condition":"isEmpty","value":""}]}`), "Toko Makmur, Bengkel Jaya, A;B, x"},
		{"a semicolon as it is", "columnName=company&condition=eq&value=A;B", "A;B"},
		{"a semicolon, encoded", "columnName=company&condition=eq&value=A%3BB", "A;B"},
		{"a semicolon and a second condition", "match=all&columnName=company&condition=eq&value=A;B&columnName=notes&condition=isEmpty&value=x", "A;B"},
		{"a plus and an escaped name", "match=all&column%4Eame=company&condition=eq&value=Kopi+Senja&columnName=notes&condition=isNotEmpty&value=", "Kopi Senja"},
		{"a filter form nobody filled in", "columnName=&condition=&value=", everyone},
		{"a value for no condition, empty", "value=", everyone},
		{"both forms, empty", "filter=&value=", everyone},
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
	// still belongs to nothing. A list that is short is refused even where the
	// rest could be guessed: a wrong guess lists the rows of another filter.
	for _, query := range []string{
		"match=all&columnName=company&condition=eq&columnName=notes&condition=isEmpty&value=x",
		"match=all&columnName=notes&condition=isEmpty&columnName=score&condition=gt&value=50",
		"match=all&columnName=score&condition=gt&value=50&columnName=notes&condition=isEmpty",
		"columnName=a;b&condition=eq;x&columnName=notes&condition=isEmpty",
		"columnName=&condition=&columnName=notes&condition=isEmpty&value=",
		"value=x",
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

	// What cannot be decoded is refused where it stands, not left out.
	for _, row := range []struct{ query, place string }{
		{"match=all&columnName=company&condition=eq&value=%zz&columnName=notes&condition=isEmpty&value=x", "query.value"},
		{"columnName=%&condition=isEmpty", "query.columnName"},
		{"columnName=notes&condition=isEmpty%2", "query.condition"},
		{"filter=%zz", "query.filter"},
		{"columnName[]=company&condition[]=eq&value[]=x", "query.columnName[]"},
		{"match=%zz&columnName=notes&condition=isEmpty", "query.match"},
	} {
		for _, path := range []string{base, base + "/count"} {
			if answer := doJSON(t, handler, http.MethodGet, path+"?"+row.query, nil); answer.Code != http.StatusUnprocessableEntity || !strings.Contains(answer.Body.String(), `"`+row.place+`"`) {
				t.Errorf("GET %s?%s = %d %s, want 422 at %s", path, row.query, answer.Code, answer.Body, row.place)
			}
		}
	}
}

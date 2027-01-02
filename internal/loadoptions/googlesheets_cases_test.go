package loadoptions_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
)

// listSheets loads one of the two lists from a Google that answers with body.
func listSheets(t *testing.T, loader, body string, dependencies map[string]string) (loadoptions.Result, url.Values) {
	t.Helper()
	var asked url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	t.Cleanup(loadoptions.SetGoogleSheetsBasesForTest(server.URL+"/drive/v3", server.URL+"/v4"))
	result, err := sheetsResolver(t, grantedPolicy(t, server.URL)).Load(context.Background(),
		internalLoader(loader, credentials.GoogleSheetsOAuthType, "documentId"),
		loadoptions.Scope{TenantID: "t1", Dependencies: dependencies}, "cred_sheets", sheetsCredential("127.0.0.1"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return result, asked
}

// A chart moved to a tab of its own was offered as a sheet, and every step on it failed:
// it has no cells.
func TestGoogleSheetsSheetsLeaveOutATabThatIsAChart(t *testing.T) {
	result, asked := listSheets(t, loadoptions.GoogleSheetsSheetsLoader, `{"sheets":[
		{"properties":{"title":"Penjualan","sheetType":"GRID"}},
		{"properties":{"sheetId":81,"title":"Grafik","sheetType":"OBJECT"}},
		{"properties":{"sheetId":82,"title":"BigQuery","sheetType":"DATA_SOURCE"}},
		{"properties":{"sheetId":83,"title":"Arsip"}}]}`, map[string]string{"documentId": "doc-1"})
	// The first tab's gid is 0, which an answer may leave out.
	want := []loadoptions.Option{{Label: "Penjualan", Value: "0"}, {Label: "BigQuery", Value: "82"}, {Label: "Arsip", Value: "83"}}
	if !reflect.DeepEqual(result.Options, want) {
		t.Errorf("tabs = %+v, want %+v", result.Options, want)
	}
	if fields := asked.Get("fields"); !strings.Contains(fields, "sheetType") {
		t.Errorf("fields = %q, want the kind of each tab asked for", fields)
	}
}

// A browser signed in to several accounts gives links that say which one.
func TestGoogleSheetsSheetsTakeALinkFromASecondAccount(t *testing.T) {
	result, _ := listSheets(t, loadoptions.GoogleSheetsSheetsLoader, `{"sheets":[{"properties":{"title":"Stok"}}]}`,
		map[string]string{"documentId": "https://docs.google.com/spreadsheets/u/1/d/doc-1/edit?gid=0#gid=0"})
	if len(result.Options) != 1 {
		t.Errorf("result = %+v, want the tab", result)
	}
}

// The list of spreadsheets takes in shared drives, and says so where there are more.
func TestGoogleSheetsDocumentsTakeInSharedDrivesAndSayWhenThereAreMore(t *testing.T) {
	result, asked := listSheets(t, loadoptions.GoogleSheetsDocumentsLoader, `{"nextPageToken":"more","files":[{"id":"stok","name":"Stok 2027"}]}`, nil)
	if asked.Get("includeItemsFromAllDrives") != "true" || asked.Get("supportsAllDrives") != "true" ||
		!strings.Contains(asked.Get("q"), "application/vnd.google-apps.spreadsheet") || asked.Get("orderBy") != "modifiedTime desc" {
		t.Errorf("query = %v, want spreadsheets of every drive, the latest first", asked)
	}
	if len(result.Options) != 1 || !strings.Contains(result.Reason, "By URL") {
		t.Errorf("result = %+v, want the page and how to reach another one", result)
	}
}

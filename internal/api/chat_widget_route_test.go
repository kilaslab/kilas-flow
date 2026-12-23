package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
)

// The widget's modules are fetched by the hosted chat page and by other
// sites, with no credential. Neither the authentication gate (which is on
// here) nor the SPA's catch-all may answer them: the gate would refuse every
// embed, and the SPA's HTML for a .js path is a module the browser refuses
// with a MIME error.
func TestChatWidgetIsServedPublicly(t *testing.T) {
	cfg := config.Default()
	cfg.Auth.Enabled = config.AuthOn
	cfg.Embed.AllowedOrigins = []string{"https://host.example"}
	h := newTestServer(t, api.Deps{DB: stubPinger{}, Config: cfg})

	request := httptest.NewRequest(http.MethodGet, api.ChatWidgetPrefix+"/v1/hosted.js", nil)
	request.Header.Set("Origin", "https://elsewhere.example")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET hosted.js = %d, want 200 (body: %.200s)", recorder.Code, recorder.Body)
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "text/javascript; charset=utf-8" {
		t.Errorf("Content-Type = %q", contentType)
	}
	if origin := recorder.Header().Get("Access-Control-Allow-Origin"); origin != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want * for any embedding site", origin)
	}
	if strings.Contains(recorder.Body.String(), "<!doctype html>") {
		t.Error("the SPA answered the widget's module")
	}
}

func TestChatWidgetPrefixIsReservedNotSPA(t *testing.T) {
	h := newTestServer(t, api.Deps{DB: stubPinger{}})

	for _, path := range []string{api.ChatWidgetPrefix, api.ChatWidgetPrefix + "/", api.ChatWidgetPrefix + "/v1/missing.js"} {
		rec := get(t, h, path)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "<!doctype html>") {
			t.Errorf("GET %s returned the SPA document", path)
		}
	}
}

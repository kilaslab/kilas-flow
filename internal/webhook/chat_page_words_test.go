package webhook_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/chatwidget"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// The hosted page shows its own words in the visitor's language, and tells
// them from the author's by comparing with the defaults this package writes.
// Rewording one here and not there would leave it in English for everyone.
func TestTheHostedChatPageKnowsTheTextsNobodySet(t *testing.T) {
	recorder := httptest.NewRecorder()
	chatwidget.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/chat-widget/v1/hosted-page.js", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("hosted-page.js = %d, want 200", recorder.Code)
	}
	for _, text := range []string{
		webhook.ChatDefaultTitle,
		webhook.ChatDefaultSubtitle,
		webhook.ChatDefaultInputPlaceholder,
		webhook.ChatDefaultGetStarted,
	} {
		if !strings.Contains(recorder.Body.String(), "'"+text+"'") {
			t.Errorf("sdk-chat/src/hosted-page.ts does not list the default %q", text)
		}
	}
}

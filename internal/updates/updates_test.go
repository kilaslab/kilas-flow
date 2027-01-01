package updates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// github answers like api.github.com and keeps what it was asked.
type github struct {
	*httptest.Server
	mu         sync.Mutex
	asked      []*http.Request
	tags       string
	advisories string
	status     int
}

func newGitHub(t *testing.T) *github {
	t.Helper()
	fake := &github{status: http.StatusOK, tags: `[]`, advisories: `[]`}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.asked = append(fake.asked, r)
		w.WriteHeader(fake.status)
		switch {
		case strings.HasSuffix(r.URL.Path, "/tags"):
			_, _ = w.Write([]byte(fake.tags))
		case strings.HasSuffix(r.URL.Path, "/security-advisories"):
			_, _ = w.Write([]byte(fake.advisories))
		default:
			t.Errorf("GitHub was asked for %s", r.URL)
		}
	}))
	t.Cleanup(fake.Close)
	return fake
}

func (fake *github) checker(version string) *Checker {
	checker := New(version, fake.Client(), false)
	checker.address = fake.URL
	return checker
}

const advisories = `[
 {"ghsa_id":"GHSA-1","severity":"high","summary":"One\nfault","html_url":"https://github.com/kilaslab/kilas-flow/security/advisories/GHSA-1","vulnerabilities":[{"vulnerable_version_range":"< 0.2.0","patched_versions":"0.2.0"}]},
 {"ghsa_id":"GHSA-2","severity":"low","summary":"Another","html_url":"https://example.com/phish","vulnerabilities":[{"vulnerable_version_range":">= 0.2.0, < 0.2.3","patched_versions":"0.2.3"}]},
 {"ghsa_id":"GHSA-3","severity":"low","summary":"Taken back","withdrawn_at":"2027-01-01T00:00:00Z","vulnerabilities":[{"vulnerable_version_range":"< 9.0.0"}]}
]`

func TestWhatIsNewerAndWhatIsBroken(t *testing.T) {
	fake := newGitHub(t)
	fake.tags = `[{"name":"sdk-v9.0.0"},{"name":"v0.2.9"},{"name":"v0.10.0"},{"name":"v0.2.10"},{"name":"v1.0.0-rc.1"},{"name":"nightly"}]`
	fake.advisories = advisories
	for version, want := range map[string]struct {
		newer, release bool
		faults         string
	}{
		"v0.1.0":    {true, true, "GHSA-1"},
		"0.2.2":     {true, true, "GHSA-2"},
		"v0.2.3":    {true, true, ""},
		"v0.10.0":   {false, true, ""},
		"v0.11.0":   {false, true, ""},
		"0.1.0-dev": {false, false, ""},
		"0.0.0-dev": {false, false, ""},
		"0.0.0":     {false, false, ""},
	} {
		state, err := fake.checker(version).Check(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var faults []string
		for _, fault := range state.Faults {
			faults = append(faults, fault.ID)
			if !strings.HasPrefix(fault.URL, Site+"/") {
				t.Errorf("%s: the link of %s goes to %s", version, fault.ID, fault.URL)
			}
			if strings.Contains(fault.Summary, "\n") {
				t.Errorf("%s: the summary has more than one line", version)
			}
		}
		if state.Newest != "v0.10.0" || state.Newer != want.newer || state.Release != want.release || strings.Join(faults, " ") != want.faults || state.Checked.IsZero() {
			t.Errorf("%s: %+v, want %+v", version, state, want)
		}
	}
}

// The question holds nothing about the server.
func TestTheQuestionTellsNothing(t *testing.T) {
	fake := newGitHub(t)
	if _, err := fake.checker("v0.1.7").Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(fake.asked) != 2 {
		t.Fatalf("GitHub was asked %d times", len(fake.asked))
	}
	for _, request := range fake.asked {
		sent, err := json.Marshal([]any{request.URL.String(), request.Header, request.Method, request.ContentLength})
		if err != nil || strings.Contains(string(sent), "0.1.7") || request.Header.Get("User-Agent") != "kilasflow" || request.Method != http.MethodGet || len(request.Cookies()) > 0 {
			t.Errorf("it was sent %s, %v", sent, err)
		}
	}
}

// Nobody is asked before somebody wants to know, and not again at once.
func TestGitHubIsAskedSeldom(t *testing.T) {
	fake := newGitHub(t)
	checker := fake.checker("v0.1.0")
	now := time.Now()
	checker.now = func() time.Time { return now }
	checker.State()
	checker.Watch(t.Context(), slog.New(slog.DiscardHandler)) // Returns: it is off.
	if len(fake.asked) != 0 {
		t.Fatal("GitHub was asked although nobody wanted to know")
	}
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			if _, err := checker.Check(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if len(fake.asked) != 2 {
		t.Errorf("GitHub was asked %d times for 20 questions at once", len(fake.asked))
	}
	fake.status = http.StatusForbidden
	now = now.Add(2 * again)
	if _, err := checker.Check(t.Context()); !errors.Is(err, ErrUnanswered) {
		t.Errorf("Check() = %v", err)
	}
	if state := checker.State(); state.Checked.IsZero() {
		t.Error("what was known before is gone")
	}
	fake.status = http.StatusOK
	if _, err := checker.Check(t.Context()); !errors.Is(err, ErrUnanswered) {
		t.Errorf("it asked again at once: %v", err)
	}
	now = now.Add(2 * again)
	if _, err := checker.Check(t.Context()); err != nil {
		t.Errorf("Check() = %v", err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	now = now.Add(2 * again)
	if _, err := checker.Check(gone); !errors.Is(err, context.Canceled) {
		t.Errorf("Check() = %v", err)
	}
	if _, err := checker.Check(t.Context()); err != nil {
		t.Errorf("after one who went away: %v", err)
	}
}

func TestRanges(t *testing.T) {
	for text, holds := range map[string]bool{
		"< 0.2.0": false, "<= 0.2.0": true, "= 0.2.0": true, "0.2.0": true, "> 0.1.0": true, ">= 0.2.0, < 0.3.0": true, ">=0.2.1": false,
		"": true, "all versions": true, "< v0.3.0": true, "< 0.10.0": true,
	} {
		version, _ := parse("v0.2.0")
		if version.within(text) != holds {
			t.Errorf("%q holds v0.2.0: %t", text, !holds)
		}
	}
}

func TestTheLogSaysWhatToDo(t *testing.T) {
	fake := newGitHub(t)
	fake.tags, fake.advisories = `[{"name":"v0.2.0"}]`, advisories
	checker := fake.checker("v0.1.0")
	state, err := checker.Check(t.Context())
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	checker.report(state, err, log)
	checker.report(State{Current: "v0.1.0", Newest: "v0.2.0", Newer: true}, nil, log)
	checker.report(State{}, ErrUnanswered, log)
	for _, want := range []string{"level=ERROR", "fault=GHSA-1", "fixedIn=0.2.0", "level=INFO", "newest=v0.2.0", "level=WARN"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the log lacks %s:\n%s", want, out.String())
		}
	}
}

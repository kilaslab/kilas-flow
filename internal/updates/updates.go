// Package updates finds out whether there is a newer version, and whether the one
// that runs has a published security fault.
//
// It asks GitHub, where both are published, and only when a person asks for it or
// the operator turned the daily look on: a server contacts nobody by itself. The
// question says nothing about the server, not even its version.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	repository = "kilaslab/kilas-flow"
	// Site is where a person reads about a version.
	Site = "https://github.com/" + repository
	// Source is the host that is asked.
	Source = "api.github.com"

	every = 24 * time.Hour
	// again is how soon after an answer, or a failure, GitHub is asked once more.
	again  = time.Minute
	most   = 4 << 20
	listed = 100
)

// Fault is a published security fault of the version that runs.
type Fault struct {
	ID       string
	Severity string
	Summary  string
	FixedIn  string
	URL      string
}

// State is what is known.
type State struct {
	Current string
	// Release is set when the running version is a release. Of a build of main nobody
	// can say what it lacks.
	Release bool
	// Automatic is set when the server looks by itself, once a day.
	Automatic bool
	// Checked is when GitHub answered last, or zero.
	Checked time.Time
	Newest  string
	// Newer is set when Newest is newer than Current.
	Newer  bool
	Faults []Fault
}

// Checker asks, and remembers the answer.
type Checker struct {
	client    *http.Client
	address   string
	now       func() time.Time
	automatic bool

	mu    sync.Mutex
	state State
	// tried and failed are the last question, answered or not.
	tried  time.Time
	failed error
}

// New makes a Checker for the version that runs. client is one that keeps to what the
// operator allows workflows to reach.
func New(version string, client *http.Client, automatic bool) *Checker {
	_, release := parse(version)
	return &Checker{client: client, address: "https://" + Source, now: time.Now, automatic: automatic,
		state: State{Current: version, Release: release, Automatic: automatic}}
}

// State is what is known without asking anybody.
func (checker *Checker) State() State {
	checker.mu.Lock()
	defer checker.mu.Unlock()
	return checker.known()
}

func (checker *Checker) known() State {
	state := checker.state
	state.Faults = slices.Clone(state.Faults)
	return state
}

// ErrUnanswered is a question to GitHub that got no usable answer.
var ErrUnanswered = errors.New("GitHub did not answer")

// Check asks GitHub, unless it did so a moment ago. Those who ask at once wait for one
// answer.
func (checker *Checker) Check(ctx context.Context) (State, error) {
	checker.mu.Lock()
	defer checker.mu.Unlock()
	if !checker.tried.IsZero() && checker.now().Sub(checker.tried) < again {
		return checker.known(), checker.failed
	}
	newest, faults, err := checker.ask(ctx)
	if ctx.Err() != nil {
		// Whoever asked went away, which says nothing about GitHub.
		return checker.known(), ctx.Err()
	}
	checker.tried, checker.failed = checker.now(), err
	if err != nil {
		return checker.known(), err
	}
	checker.state.Checked, checker.state.Newest = checker.now().UTC(), newest
	current, _ := parse(checker.state.Current)
	latest, _ := parse(newest)
	checker.state.Newer = checker.state.Release && current.before(latest)
	checker.state.Faults = faults
	return checker.known(), nil
}

func (checker *Checker) ask(ctx context.Context) (newest string, faults []Fault, err error) {
	var tags []struct {
		Name string `json:"name"`
	}
	if err := checker.get(ctx, "tags", &tags); err != nil {
		return "", nil, err
	}
	var latest number
	for _, tag := range tags {
		if found, is := parse(tag.Name); is && strings.HasPrefix(tag.Name, "v") && (newest == "" || latest.before(found)) {
			newest, latest = tag.Name, found
		}
	}
	current, release := parse(checker.state.Current)
	if !release {
		return newest, nil, nil
	}
	var published []struct {
		ID        string `json:"ghsa_id"`
		Severity  string `json:"severity"`
		Summary   string `json:"summary"`
		URL       string `json:"html_url"`
		Withdrawn string `json:"withdrawn_at"`
		Affected  []struct {
			Range string `json:"vulnerable_version_range"`
			Fixed string `json:"patched_versions"`
		} `json:"vulnerabilities"`
	}
	if err := checker.get(ctx, "security-advisories?state=published", &published); err != nil {
		return "", nil, err
	}
	for _, fault := range published {
		if fault.Withdrawn != "" {
			continue
		}
		for _, affected := range fault.Affected {
			if !current.within(affected.Range) {
				continue
			}
			link := fault.URL
			if !strings.HasPrefix(link, Site+"/") {
				link = Site + "/security/advisories"
			}
			faults = append(faults, Fault{ID: line(fault.ID, 40), Severity: line(fault.Severity, 20), Summary: line(fault.Summary, 300),
				FixedIn: line(affected.Fixed, 60), URL: link})
			break
		}
	}
	return newest, faults, nil
}

// line is a text from outside as one line of at most that many characters.
func line(text string, most int) string {
	letters := []rune(strings.Join(strings.Fields(text), " "))
	return string(letters[:min(len(letters), most)])
}

func (checker *Checker) get(ctx context.Context, what string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	separator := "?"
	if strings.Contains(what, "?") {
		separator = "&"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/repos/%s/%s%sper_page=%d", checker.address, repository, what, separator, listed), nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	// GitHub wants a name. The version would be nobody's business.
	request.Header.Set("User-Agent", "kilasflow")
	response, err := checker.client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnanswered, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: it said %s", ErrUnanswered, response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, most)).Decode(into); err != nil {
		return fmt.Errorf("%w: what it said cannot be read", ErrUnanswered)
	}
	return nil
}

// Watch looks once a day until ctx ends, and says in the log what it finds. It does
// nothing where the operator did not ask for it.
func (checker *Checker) Watch(ctx context.Context, log *slog.Logger) {
	if !checker.automatic {
		return
	}
	// Not all servers of the world at the same minute.
	wait := time.Minute + rand.N(10*time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		state, err := checker.Check(ctx)
		checker.report(state, err, log)
		wait = every + rand.N(time.Hour)
	}
}

func (checker *Checker) report(state State, err error, log *slog.Logger) {
	switch {
	case err != nil:
		log.Warn("could not find out whether there is a newer version", "error", err)
	case len(state.Faults) > 0:
		for _, fault := range state.Faults {
			log.Error("this version has a published security fault: upgrade", "version", state.Current, "fault", fault.ID,
				"severity", fault.Severity, "summary", fault.Summary, "fixedIn", fault.FixedIn, "url", fault.URL)
		}
	case state.Newer:
		log.Info("there is a newer version", "version", state.Current, "newest", state.Newest)
	}
}

// number is a version: major, minor and patch.
type number [3]int

var shape = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// parse reads the version of a release. What stands for a build in between, such as
// 0.1.0-dev, is none.
func parse(text string) (number, bool) {
	parts := shape.FindStringSubmatch(strings.TrimSpace(text))
	if parts == nil {
		return number{}, false
	}
	var found number
	for index := range found {
		found[index], _ = strconv.Atoi(parts[index+1])
	}
	return found, found != number{}
}

func (version number) before(other number) bool { return slices.Compare(version[:], other[:]) < 0 }

// within reports whether a range such as ">= 0.1.0, < 0.2.0" holds the version. One
// that cannot be read holds it: a warning too many is better than one too few.
func (version number) within(text string) bool {
	for _, one := range strings.Split(text, ",") {
		one = strings.TrimSpace(one)
		bare := strings.TrimLeft(one, "<>= ")
		bound, is := parse(bare)
		if !is {
			continue
		}
		order := slices.Compare(version[:], bound[:])
		holds := order == 0
		switch strings.TrimSpace(strings.TrimSuffix(one, bare)) {
		case "<":
			holds = order < 0
		case "<=":
			holds = order <= 0
		case ">":
			holds = order > 0
		case ">=":
			holds = order >= 0
		}
		if !holds {
			return false
		}
	}
	return true
}

package poller_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// paced is one server whose looks begin some time after the last server's, and how
// long its services take to answer.
type paced struct {
	after, answers time.Duration
}

// pace runs servers on one set of triggers that poll every so often, and returns
// when the trigger "feed" polled. off is when the servers are away.
func pace(t *testing.T, every map[string]any, period time.Duration, off [2]time.Duration, servers ...paced) []time.Duration {
	t.Helper()
	cursors := &plannedCursors{leased: map[string]bool{}}
	start := time.Now()
	for _, neighbour := range []string{"n1", "n2", "n3"} {
		cursors.plan("t", neighbour, "neighbour", start)
	}
	cursors.plan("t", "feed", "feed", start)
	parameters := map[string]any{"pollTimes": map[string]any{"item": []any{every}}}
	var polls []time.Duration
	run := func(ctx context.Context) {
		services := make([]*poller.Service, 0, len(servers))
		for index, server := range servers {
			time.Sleep(server.after)
			random := rand.New(rand.NewPCG(uint64(index), 1))
			service, err := poller.New(poller.Options{
				Cursors: cursors, Logger: slog.New(slog.DiscardHandler), Clock: time.Now,
				Versions: memoryVersions{document: workflow.Document{Nodes: []workflow.Node{
					{ID: "neighbour", Parameters: parameters}, {ID: "feed", Parameters: parameters},
				}}},
				Handlers: map[string]poller.Handler{
					"neighbour": pollFunc(func(context.Context, poller.Claim) ([]workflow.Item, string, error) {
						time.Sleep(time.Duration(random.Int64N(int64(server.answers))))
						return nil, "read", nil
					}),
					"feed": pollFunc(func(context.Context, poller.Claim) ([]workflow.Item, string, error) {
						polls = append(polls, time.Since(start))
						return nil, "read", nil
					}),
				},
				Queue: func(context.Context, string, string, string, string, string, json.RawMessage) error { return nil },
			})
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			service.Start(ctx)
			services = append(services, service)
		}
		<-ctx.Done()
		for _, service := range services {
			service.Close()
		}
	}
	if off[0] > 0 {
		before, stop := context.WithTimeout(t.Context(), off[0])
		run(before)
		stop()
		time.Sleep(off[1] - off[0])
		period -= off[1]
	}
	ctx, stop := context.WithTimeout(t.Context(), period)
	defer stop()
	run(ctx)
	return polls
}

func gaps(polls []time.Duration) (gaps []time.Duration) {
	for index := 1; index < len(polls); index++ {
		gaps = append(gaps, polls[index]-polls[index-1])
	}
	return gaps
}

// A trigger set to every minute polls once a minute. What it is claimed after in a
// look takes now longer and now shorter, and a next poll counted from that moment
// was missed by the look a minute later as often as not.
func TestAnEveryMinuteTriggerKeepsItsPace(t *testing.T) {
	minute := map[string]any{"mode": "everyMinute"}
	for name, test := range map[string]struct {
		every   map[string]any
		pace    time.Duration
		servers []paced
	}{
		"quick services":  {minute, time.Minute, []paced{{0, 100 * time.Millisecond}}},
		"slow services":   {minute, time.Minute, []paced{{0, 1900 * time.Millisecond}}},
		"two servers":     {minute, time.Minute, []paced{{0, time.Second}, {14500 * time.Millisecond, time.Second}}},
		"three servers":   {minute, time.Minute, []paced{{0, time.Second}, {5 * time.Second, time.Second}, {5 * time.Second, time.Second}}},
		"every 5 minutes": {map[string]any{"mode": "everyX", "value": 5.0, "unit": "minutes"}, 5 * time.Minute, []paced{{0, time.Second}}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				polls := pace(t, test.every, 6*time.Hour, [2]time.Duration{}, test.servers...)
				between := gaps(polls[2:])
				if shortest, longest := slices.Min(between), slices.Max(between); shortest < test.pace-10*time.Second || longest > test.pace+10*time.Second {
					t.Errorf("between %s and %s passed from one poll to the next, want about %s", shortest, longest, test.pace)
				}
				took := polls[len(polls)-1] - polls[2]
				if average := took / time.Duration(len(between)); average < test.pace-time.Second || average > test.pace+time.Second {
					t.Errorf("polled every %s on average, want %s", average, test.pace)
				}
			})
		})
	}
}

// An outage is one late poll, and the pace goes on from there.
func TestAnEveryMinuteTriggerDoesNotCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		off := [2]time.Duration{10 * time.Minute, 70*time.Minute + 7*time.Second}
		polls := pace(t, map[string]any{"mode": "everyMinute"}, 80*time.Minute, off, paced{0, time.Second})
		after := slices.DeleteFunc(slices.Clone(polls), func(at time.Duration) bool { return at < off[0] })
		if len(after) < 9 || len(after) > 10 {
			t.Errorf("polled %d times in the ten minutes after an outage, want once a minute", len(after))
		}
		if shortest := slices.Min(gaps(after)); shortest < 50*time.Second {
			t.Errorf("two polls were %s apart after an outage", shortest)
		}
	})
}

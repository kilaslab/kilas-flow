package consumer

import (
	"context"
	"log/slog"
	"maps"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// changedStore tells when credentials changed.
type changedStore struct {
	repository.ConsumerStore
	at map[string]time.Time
	// asked, when set, is called once the answer is made up.
	asked *func()
}

func (store changedStore) CredentialsChangedAt(context.Context, []string) (map[string]time.Time, error) {
	answer := maps.Clone(store.at)
	if store.asked != nil && *store.asked != nil {
		(*store.asked)()
	}
	return answer, nil
}

// The service can look again before the consumer it told has read the credential.
func TestOneEditOfACredentialReconnectsOnce(t *testing.T) {
	t.Parallel()
	first := time.Now()
	var meanwhile func()
	store := changedStore{at: map[string]time.Time{"cred": first, "other": first}, asked: &meanwhile}
	service := &Service{log: slog.New(slog.DiscardHandler), options: Options{Store: store}, held: map[string]*consumer{}}
	held := newConsumer(service, repository.ConsumerRow{ID: "row"})
	defer held.stop()
	service.held["row"] = held
	// Another trigger, whose credential stays as it is, so that there is
	// always something to ask about.
	other := newConsumer(service, repository.ConsumerRow{ID: "other"})
	defer other.stop()
	other.credentials = map[string]time.Time{"other": first}
	other.attempt = func() { t.Error("the other trigger was reconnected") }
	service.held["other"] = other
	held.credentials = map[string]time.Time{"cred": first}
	ended := 0
	held.attempt = func() { ended++ }
	look := func(want int) {
		t.Helper()
		if err := service.followCredentials(context.Background()); err != nil {
			t.Fatal(err)
		}
		if ended != want {
			t.Fatalf("reconnected %d times, want %d", ended, want)
		}
	}
	look(0)
	store.at["cred"] = first.Add(time.Second)
	look(1)
	look(1)
	store.at["cred"] = first.Add(2 * time.Second)
	look(2)
	// A consumer that reads its credentials while the service asks: one that
	// has just begun, and one that tries again after another edit.
	held.credentials = nil
	meanwhile = func() { held.credentials = map[string]time.Time{"cred": store.at["cred"]} }
	look(2)
	meanwhile = func() {
		store.at["cred"] = first.Add(3 * time.Second)
		held.credentials = map[string]time.Time{"cred": store.at["cred"]}
	}
	look(2)
	meanwhile = nil
	look(2)
	// Deleted, which has no time.
	delete(store.at, "cred")
	look(3)
	look(3)
}

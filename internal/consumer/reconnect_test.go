package consumer

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// changedStore tells when credentials changed.
type changedStore struct {
	repository.ConsumerStore
	at map[string]time.Time
}

func (store changedStore) CredentialsChangedAt(context.Context, []string) (map[string]time.Time, error) {
	return store.at, nil
}

// The service can look again before the consumer it told has read the credential.
func TestOneEditOfACredentialReconnectsOnce(t *testing.T) {
	t.Parallel()
	first := time.Now()
	store := changedStore{at: map[string]time.Time{"cred": first}}
	service := &Service{log: slog.New(slog.DiscardHandler), options: Options{Store: store}, held: map[string]*consumer{}}
	held := newConsumer(service, repository.ConsumerRow{ID: "row"})
	defer held.stop()
	service.held["row"] = held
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
	// Deleted, which has no time.
	delete(store.at, "cred")
	look(3)
	look(3)
}

package repository_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// Every payload arrives, in order, the equal ones among them too.
func TestNotifierDeliversEveryPayloadInOrder(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has no notifications")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		listener, err := pgx.Connect(ctx, os.Getenv("KILASFLOW_TEST_POSTGRES_DSN"))
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close(ctx)
		if _, err := listener.Exec(ctx, "LISTEN notifier_test"); err != nil {
			t.Fatal(err)
		}
		notify := repository.Notifier(db.DB)
		want := []string{`{"d":"ha"}`, `{"d":"ha"}`, `quote " slash \ é <&>`, "?", `{"d":"ha"}`, "last"}
		for _, payloads := range [][]string{nil, want[:1], want[1:]} {
			if err := notify("notifier_test", payloads); err != nil {
				t.Fatal(err)
			}
		}
		var got []string
		for range want {
			notice, err := listener.WaitForNotification(ctx)
			if err != nil {
				t.Fatalf("after %q: %v", got, err)
			}
			got = append(got, notice.Payload)
		}
		if !slices.Equal(got, want) {
			t.Errorf("received %q, want %q", got, want)
		}

		// A statement that is refused, here for its size, costs its own payloads.
		if err := notify("notifier_test", []string{strings.Repeat("x", 9000), "again", "again"}); err == nil {
			t.Error("a payload PostgreSQL refuses was reported as sent")
		}
		notice, err := listener.WaitForNotification(ctx)
		if err != nil || notice.Payload != "again" {
			t.Errorf("after a refused statement: %v, %v, want the payload of the next one", notice, err)
		}
	})
}

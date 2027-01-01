package api

import (
	"io"
	"log/slog"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
)

// Nobody may hold a connection, and the file it takes, for as long as they like.
func TestAConnectionNobodyUsesEnds(t *testing.T) {
	server := NewServer(Deps{Config: config.Default(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if server.http.IdleTimeout <= 0 {
		t.Error("an idle connection is kept without an end")
	}
}

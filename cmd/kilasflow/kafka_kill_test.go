package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/kafkaclient/kafkatest"
)

// The server dies while it consumes, with runs stored whose offsets were not
// committed as likely as not. Started again, it runs every message once.
func TestAKilledServerLosesNoKafkaMessage(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the binary")
	}
	cluster := kafkatest.Start(t)
	binary := filepath.Join(t.TempDir(), "kilasflow")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build the binary: %v\n%s", err, output)
	}
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			// Most of the time is spent waiting for the dead process's lease and
			// for its place in the group.
			t.Parallel()
			const each = 1000
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := &killableServer{t: t, binary: binary, dir: t.TempDir(), port: listener.Addr().(*net.TCPAddr).Port, allowed: cluster.Brokers, database: consumertest.Settings(t, driver)}
			_ = listener.Close()
			server.start()
			t.Cleanup(server.kill)

			topic, group := cluster.Topic(2), kafkatest.Unique("group")
			fields := map[string]string{"brokers": cluster.Brokers, "ssl": "false"}
			if tested := server.post("/credential-types/kafka/test", map[string]any{"fields": fields}); tested["ok"] != true {
				t.Fatalf("credential test = %v", tested)
			}
			credential := server.post("/credentials", map[string]any{"name": "Kafka", "type": "kafka", "fields": fields})
			workflow := server.post("/workflows", map[string]any{
				"schemaVersion": 1, "name": "Orders", "connections": []any{}, "settings": map[string]any{},
				"nodes": []any{map[string]any{
					"id": "in", "name": "Kafka Trigger", "type": "kilasflow.kafkaTrigger", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0},
					"parameters": map[string]any{"topic": topic, "groupId": group}, "credentials": map[string]any{"kafka": credential["id"]},
				}},
			})
			server.post("/workflows/"+workflow["id"].(string)+"/activate", map[string]any{})

			db, err := database.Open(context.Background(), server.database, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			runs := func() (byPartition map[int32][]string, total int) {
				var inputs [][]byte
				if err := db.DB.Table("executions").Where("\"trigger\" = 'queue'").Pluck("input", &inputs).Error; err != nil {
					t.Fatal(err)
				}
				byPartition = map[int32][]string{}
				for _, input := range inputs {
					var item struct {
						Message   string
						Partition int32
					}
					if err := json.Unmarshal(input, &item); err != nil {
						t.Fatal(err)
					}
					byPartition[item.Partition] = append(byPartition[item.Partition], item.Message)
				}
				return byPartition, len(inputs)
			}
			stored := func() int { _, total := runs(); return total }

			server.waitFor("the group to have its place", func() bool { return cluster.Committed(group, topic, 0) >= 0 })
			cluster.Send(topic, 0, 0, each)
			cluster.Send(topic, 1, 0, each)
			server.waitFor("some runs", func() bool { return stored() > 50 })
			server.kill()
			if got := stored(); got >= 2*each {
				t.Fatalf("all %d messages were stored before the server died", got)
			}
			// Sent while nobody is there.
			cluster.Send(topic, 0, each, 1)
			server.start()
			server.waitFor("the rest of the runs", func() bool { return stored() >= 2*each+1 })
			byPartition, total := runs()
			for partition, count := range []int{each + 1, each} {
				got, want := byPartition[int32(partition)], kafkatest.Numbered(int32(partition), 0, count)
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("partition %d: %d runs, want each of %d messages once", partition, len(got), count)
				}
			}
			if total != 2*each+1 {
				t.Errorf("%d runs of %d messages", total, 2*each+1)
			}

			// Asked to stop, it commits, and leaves the group and its lease.
			_ = server.process.Process.Signal(os.Interrupt)
			_ = server.process.Wait()
			var leased int64
			if err := db.DB.Table("poll_cursors").Where("lease_owner <> ''").Count(&leased).Error; err != nil || leased != 0 {
				t.Errorf("%d leases were kept after a clean stop (%v)", leased, err)
			}
			if got := cluster.Committed(group, topic, 0); got != each+1 {
				t.Errorf("committed %d, want %d", got, each+1)
			}
		})
	}
}

package main

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// clockTicks is USER_HZ, which is 100 on every Linux the tool targets.
const clockTicks = 100.0

// Sample is one second of the run as seen from outside the server.
type Sample struct {
	T          float64 `json:"t"`
	Queued     int64   `json:"queued"`
	Running    int64   `json:"running"`
	PGConns    int64   `json:"pgConns"`
	PGActive   int64   `json:"pgActive"`
	PGLockWait int64   `json:"pgLockWait"`
	// FairPickMs is how long the fair-claim tenant pick (the query every
	// claim runs first, repository.fairClaimTenant) took when issued once,
	// read-only, by the sampler at this moment.
	FairPickMs  float64 `json:"fairPickMs"`
	ServerCores float64 `json:"serverCores"`
	PGCores     float64 `json:"postgresCores"`
	GenCores    float64 `json:"generatorCores"`
	HostBusy    float64 `json:"hostBusyCores"`
	ServerRSSMB float64 `json:"serverRssMb"`
}

// fairPickSQL repeats the statement fairClaimTenant sends on PostgreSQL (no
// exclusions): a walk of the partial index over queued runs, one tenant at a
// time, so its cost can be watched as the queue grows. Keep it in step with
// internal/repository/fair_claim.go.
const fairPickSQL = `WITH RECURSIVE queued_tenants(tenant_id) AS (
	SELECT MIN(tenant_id) FROM executions WHERE status = 'queued'
	UNION ALL
	SELECT (SELECT MIN(peer.tenant_id) FROM executions AS peer
	        WHERE peer.status = 'queued' AND peer.tenant_id > queued_tenants.tenant_id)
	FROM queued_tenants WHERE queued_tenants.tenant_id IS NOT NULL
)
SELECT queued_tenants.tenant_id FROM queued_tenants
LEFT JOIN (SELECT tenant_id, COUNT(*) AS in_progress FROM executions
           WHERE status IN ('running','cancelling') AND COALESCE(parent_execution_id, '') = ''
           GROUP BY tenant_id) AS fair_load ON fair_load.tenant_id = queued_tenants.tenant_id
WHERE queued_tenants.tenant_id IS NOT NULL
ORDER BY COALESCE(fair_load.in_progress, 0) ASC,
	(SELECT MIN(oldest.started_at) FROM executions AS oldest
	 WHERE oldest.status = 'queued' AND oldest.tenant_id = queued_tenants.tenant_id) ASC,
	queued_tenants.tenant_id ASC
LIMIT 1`

// Sampler polls the database and /proc once a second until stopped.
type Sampler struct {
	stop    chan struct{}
	done    chan struct{}
	mu      sync.Mutex
	samples []Sample
}

// StartSampler begins sampling; t is measured from start.
func StartSampler(ctx context.Context, dsn string, serverPID int, start time.Time) (*Sampler, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	sampler := &Sampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(sampler.done)
		defer conn.Close(context.Background())
		previous := readCPU(serverPID)
		previousAt := time.Now()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sampler.stop:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			sample := Sample{T: roundTo(time.Since(start).Seconds(), 2)}
			queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = conn.QueryRow(queryCtx, `SELECT count(*) FILTER (WHERE status = 'queued'),
				count(*) FILTER (WHERE status IN ('running','cancelling'))
				FROM executions WHERE status IN ('queued','running','cancelling')`).Scan(&sample.Queued, &sample.Running)
			_ = conn.QueryRow(queryCtx, `SELECT count(*), count(*) FILTER (WHERE state = 'active'),
				count(*) FILTER (WHERE wait_event_type = 'Lock')
				FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()`).Scan(&sample.PGConns, &sample.PGActive, &sample.PGLockWait)
			pickStart := time.Now()
			rows, err := conn.Query(queryCtx, fairPickSQL)
			if err == nil {
				for rows.Next() {
				}
				rows.Close()
				sample.FairPickMs = roundTo(float64(time.Since(pickStart).Microseconds())/1000, 2)
			}
			cancel()
			now := readCPU(serverPID)
			elapsed := time.Since(previousAt).Seconds()
			previousAt = time.Now()
			sample.ServerCores = roundTo((now.server-previous.server)/clockTicks/elapsed, 2)
			sample.PGCores = roundTo((now.postgres-previous.postgres)/clockTicks/elapsed, 2)
			sample.GenCores = roundTo((now.self-previous.self)/clockTicks/elapsed, 2)
			sample.HostBusy = roundTo((now.hostBusy-previous.hostBusy)/clockTicks/elapsed, 2)
			sample.ServerRSSMB = now.serverRSSMB
			previous = now
			sampler.mu.Lock()
			sampler.samples = append(sampler.samples, sample)
			sampler.mu.Unlock()
		}
	}()
	return sampler, nil
}

// Stop ends sampling and returns what was collected.
func (sampler *Sampler) Stop() []Sample {
	close(sampler.stop)
	<-sampler.done
	sampler.mu.Lock()
	defer sampler.mu.Unlock()
	return append([]Sample(nil), sampler.samples...)
}

type cpuReading struct {
	server, postgres, self, hostBusy float64 // clock ticks
	serverRSSMB                      float64
}

func readCPU(serverPID int) cpuReading {
	var reading cpuReading
	reading.server = processTicks(strconv.Itoa(serverPID))
	reading.self = processTicks("self")
	reading.serverRSSMB = processRSSMB(serverPID)
	entries, _ := filepath.Glob("/proc/[0-9]*/comm")
	for _, entry := range entries {
		comm, err := os.ReadFile(entry)
		if err != nil || strings.TrimSpace(string(comm)) != "postgres" {
			continue
		}
		reading.postgres += processTicks(filepath.Base(filepath.Dir(entry)))
	}
	if stat, err := os.ReadFile("/proc/stat"); err == nil {
		line, _, _ := strings.Cut(string(stat), "\n")
		fields := strings.Fields(line) // cpu user nice system idle iowait irq softirq steal …
		for i := 1; i < len(fields) && i <= 8; i++ {
			if i == 4 || i == 5 { // idle, iowait
				continue
			}
			value, _ := strconv.ParseFloat(fields[i], 64)
			reading.hostBusy += value
		}
	}
	return reading
}

// processTicks is utime+stime of a process, in clock ticks.
func processTicks(pid string) float64 {
	stat, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return 0
	}
	// The command name is parenthesised and may hold spaces; fields resume
	// after the last ')'.
	text := string(stat)
	index := strings.LastIndexByte(text, ')')
	if index < 0 {
		return 0
	}
	fields := strings.Fields(text[index+1:])
	// fields[0] is state (field 3); utime and stime are fields 14 and 15.
	if len(fields) < 13 {
		return 0
	}
	utime, _ := strconv.ParseFloat(fields[11], 64)
	stime, _ := strconv.ParseFloat(fields[12], 64)
	return utime + stime
}

func processRSSMB(pid int) float64 {
	file, err := os.Open("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if value, ok := strings.CutPrefix(scanner.Text(), "VmRSS:"); ok {
			fields := strings.Fields(value)
			if len(fields) > 0 {
				kb, _ := strconv.ParseFloat(fields[0], 64)
				return roundTo(kb/1024, 1)
			}
		}
	}
	return 0
}

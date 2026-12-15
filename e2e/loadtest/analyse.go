package main

import (
	"bufio"
	"context"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ExecutionRow is what the database holds about one execution, read after the
// run so that reading it never competes with the load.
type ExecutionRow struct {
	Tenant     string
	Status     string
	Enqueued   time.Time  // executions.started_at: written when the run is queued
	FirstStart *time.Time // earliest execution_node_runs.started_at: a worker is running it
	Finished   *time.Time
	SentUnix   int64 // the generator's send instant, carried in the webhook body
}

// ReadExecutions loads every execution of the scenario's database.
func ReadExecutions(ctx context.Context, dsn string) ([]ExecutionRow, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, `SELECT e.tenant_id, e.status, e.started_at, first_run.started_at, e.finished_at,
		COALESCE((convert_from(e.input, 'UTF8')::jsonb -> 'body' ->> 'sentUnixNano')::bigint, 0)
		FROM executions e
		LEFT JOIN LATERAL (SELECT min(n.started_at) AS started_at FROM execution_node_runs n
		                   WHERE n.tenant_id = e.tenant_id AND n.execution_id = e.id) first_run ON true`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExecutionRow
	for rows.Next() {
		var row ExecutionRow
		if err := rows.Scan(&row.Tenant, &row.Status, &row.Enqueued, &row.FirstStart, &row.Finished, &row.SentUnix); err != nil {
			return nil, err
		}
		if row.FirstStart == nil && row.Finished != nil {
			row.FirstStart = row.Finished
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// LatencySet is the three intervals of an execution's life, in milliseconds,
// with +Inf for an interval that had not ended when the run was cut off.
type LatencySet struct {
	QueueWait []float64 // enqueued → first node started
	EndToEnd  []float64 // enqueued → finished
	Run       []float64 // first node started → finished (finished runs only)
	Ingress   []float64 // generator send → enqueued
}

func (set *LatencySet) add(row ExecutionRow) {
	inf := math.Inf(1)
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	if row.FirstStart != nil {
		set.QueueWait = append(set.QueueWait, ms(row.FirstStart.Sub(row.Enqueued)))
	} else {
		set.QueueWait = append(set.QueueWait, inf)
	}
	if row.Finished != nil {
		set.EndToEnd = append(set.EndToEnd, ms(row.Finished.Sub(row.Enqueued)))
		if row.FirstStart != nil {
			set.Run = append(set.Run, ms(row.Finished.Sub(*row.FirstStart)))
		}
	} else {
		set.EndToEnd = append(set.EndToEnd, inf)
	}
	if row.SentUnix > 0 {
		set.Ingress = append(set.Ingress, ms(row.Enqueued.Sub(time.Unix(0, row.SentUnix))))
	}
}

// LatencySummary is a LatencySet reduced to percentiles.
type LatencySummary struct {
	QueueWait Percentiles `json:"enqueueToStart"`
	EndToEnd  Percentiles `json:"enqueueToFinish"`
	Run       Percentiles `json:"startToFinish"`
	Ingress   Percentiles `json:"sendToEnqueue"`
}

func (set LatencySet) summary() LatencySummary {
	return LatencySummary{
		QueueWait: Summarise(set.QueueWait), EndToEnd: Summarise(set.EndToEnd),
		Run: Summarise(set.Run), Ingress: Summarise(set.Ingress),
	}
}

// LogProblem is one distinct warning or error the server logged during load.
type LogProblem struct {
	Level   string `json:"level"`
	Message string `json:"msg"`
	Count   int    `json:"count"`
	Example string `json:"example"`
}

var (
	logLevel   = regexp.MustCompile(`level=(WARN|ERROR)`)
	logMessage = regexp.MustCompile(`msg="((?:[^"\\]|\\.)*)"|msg=(\S+)`)
	// Opaque webhook routes, API key tokens and execution/workflow IDs are
	// replaced so a committed example names the problem, not the instance.
	redactions = []*regexp.Regexp{
		regexp.MustCompile(`/webhook/[0-9a-f]{16,}`),
		regexp.MustCompile(`kfa1_[0-9a-f]+_[A-Za-z0-9_-]+`),
		regexp.MustCompile(`\b(exec|wf|wfv|lease)_[0-9a-f-]{8,}`),
	}
)

func redact(line string) string {
	for _, pattern := range redactions {
		line = pattern.ReplaceAllString(line, "<redacted>")
	}
	return line
}

// ScanLog collects the WARN and ERROR lines written after offset.
func ScanLog(path string, offset int64) []LogProblem {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil
	}
	byKey := map[string]*LogProblem{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		level := logLevel.FindStringSubmatch(line)
		if level == nil {
			continue
		}
		message := line
		if match := logMessage.FindStringSubmatch(line); match != nil {
			message = match[1] + match[2]
		}
		key := level[1] + "|" + message
		problem, ok := byKey[key]
		if !ok {
			example := redact(line)
			if len(example) > 400 {
				example = example[:400]
			}
			problem = &LogProblem{Level: level[1], Message: redact(message), Example: example}
			byKey[key] = problem
		}
		problem.Count++
	}
	problems := make([]LogProblem, 0, len(byKey))
	for _, problem := range byKey {
		problems = append(problems, *problem)
	}
	sort.Slice(problems, func(a, b int) bool { return problems[a].Count > problems[b].Count })
	return problems
}

// LogSize is the current length of the server log, the offset ScanLog starts
// from to see only what the load caused.
func LogSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// StatementCost is one pg_stat_statements row.
type StatementCost struct {
	Query       string  `json:"query"`
	Calls       int64   `json:"calls"`
	TotalMs     float64 `json:"totalMs"`
	MeanMs      float64 `json:"meanMs"`
	SharePctAll float64 `json:"shareOfTotalPct"`
}

// ResetStatements clears pg_stat_statements so what is read later is the
// load's alone. It is a no-op when the extension is not installed.
func ResetStatements(ctx context.Context, dsn string) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return
	}
	defer conn.Close(ctx)
	_, _ = conn.Exec(ctx, "SELECT pg_stat_statements_reset()")
}

// TopStatements reads the statements that took the most database time.
func TopStatements(ctx context.Context, dsn string, limit int) []StatementCost {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil
	}
	defer conn.Close(ctx)
	var total float64
	if err := conn.QueryRow(ctx, `SELECT COALESCE(sum(total_exec_time), 0) FROM pg_stat_statements
		WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&total); err != nil || total == 0 {
		return nil
	}
	rows, err := conn.Query(ctx, `SELECT query, calls, total_exec_time, mean_exec_time FROM pg_stat_statements
		WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
		ORDER BY total_exec_time DESC LIMIT $1`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []StatementCost
	for rows.Next() {
		var cost StatementCost
		if err := rows.Scan(&cost.Query, &cost.Calls, &cost.TotalMs, &cost.MeanMs); err != nil {
			return out
		}
		cost.Query = strings.Join(strings.Fields(cost.Query), " ")
		if len(cost.Query) > 300 {
			cost.Query = cost.Query[:300] + "…"
		}
		cost.SharePctAll = roundTo(cost.TotalMs/total*100, 1)
		cost.TotalMs = roundTo(cost.TotalMs, 1)
		cost.MeanMs = roundTo(cost.MeanMs, 3)
		out = append(out, cost)
	}
	return out
}

// ClaimMetric is the server's own kilasflow_execution_claim_seconds
// histogram summed over tenants: an independent cross-check of the queue
// wait the database timestamps give.
type ClaimMetric struct {
	Count  float64 `json:"count"`
	MeanMs float64 `json:"meanMs"`
}

// ScrapeClaimMetric reads the claim histogram's sum and count.
func ScrapeClaimMetric(metricsURL string) *ClaimMetric {
	response, err := http.Get(metricsURL)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	var sum, count float64
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		name, rest, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		if index := strings.IndexByte(name, '{'); index >= 0 {
			name = name[:index]
			// The value follows the closing brace of the label set.
			if close := strings.LastIndexByte(line, '}'); close >= 0 {
				rest = strings.TrimSpace(line[close+1:])
			}
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		value, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		switch name {
		case "kilasflow_execution_claim_seconds_sum":
			sum += value
		case "kilasflow_execution_claim_seconds_count":
			count += value
		}
	}
	if count == 0 {
		return nil
	}
	return &ClaimMetric{Count: count, MeanMs: roundTo(sum/count*1000, 2)}
}

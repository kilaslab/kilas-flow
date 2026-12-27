package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	_ "github.com/glebarez/go-sqlite"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Snapshot is everything one tenant can read of its own through the API: a
// label per resource, and the decoded answer.
type Snapshot map[string]any

// snapshotTenant walks the read API. It only uses operations 0.1.0 has, so
// the same walk runs against both releases.
func snapshotTenant(ctx context.Context, tenant *Tenant) (Snapshot, error) {
	snapshot := Snapshot{}
	read := func(label, path string) (any, error) {
		reply, err := tenant.Client.send(ctx, http.MethodGet, "/api/v1"+path, nil)
		if err != nil {
			return nil, err
		}
		if reply.Status != http.StatusOK {
			return nil, fmt.Errorf("GET %s: %d %s", path, reply.Status, reply.text())
		}
		var decoded any
		if err := json.Unmarshal(reply.Body, &decoded); err != nil {
			decoded = string(reply.Body) // CSV
		}
		snapshot[label] = decoded
		return decoded, nil
	}
	for label, path := range map[string]string{
		"credentials": "/credentials", "variables": "/variables", "schedules": "/schedules",
		"api keys": "/api-keys", "data tables": "/datastores?limit=100",
	} {
		if _, err := read(label, path); err != nil {
			return nil, err
		}
	}
	workflows, err := read("workflows", "/workflows?limit=100")
	if err != nil {
		return nil, err
	}
	for _, workflow := range items(workflows, "items", "workflows") {
		id := text(workflow, "id")
		label, path := "workflow "+text(workflow, "name"), "/workflows/"+url.PathEscape(id)
		for _, part := range []string{"", "/webhooks", "/diagnostics", "/export", "/publish-events", "/contract"} {
			if _, err := read(label+part, path+part); err != nil {
				return nil, err
			}
		}
		versions, err := read(label+" versions", path+"/versions?limit=100")
		if err != nil {
			return nil, err
		}
		for _, version := range items(versions, "items", "versions") {
			if _, err := read(label+" version "+text(version, "id"), path+"/versions/"+text(version, "id")); err != nil {
				return nil, err
			}
		}
	}
	for _, id := range []string{tenant.Datastore, tenant.Notes} {
		if _, err := read("data table "+id, "/datastores/"+id); err != nil {
			return nil, err
		}
		if _, err := read("data table rows "+id, "/datastores/"+id+"/rows/export"); err != nil {
			return nil, err
		}
	}
	return snapshot, snapshotExecutions(ctx, tenant, read)
}

// snapshotExecutions reads every finished run, page by page. An unfinished one
// changes by itself and is checked by what it does instead.
func snapshotExecutions(ctx context.Context, tenant *Tenant, read func(label, path string) (any, error)) error {
	cursor := ""
	for {
		page, err := tenant.Client.call(ctx, http.MethodGet, "/executions?limit=100&cursor="+url.QueryEscape(cursor), nil)
		if err != nil {
			return err
		}
		for _, run := range list(page, "items") {
			if !terminal(text(run, "status")) {
				continue
			}
			id := text(run, "id")
			if _, err := read("execution "+id, "/executions/"+id); err != nil {
				return err
			}
			if _, err := read("execution document "+id, "/executions/"+id+"/document"); err != nil {
				return err
			}
		}
		if cursor = text(page, "nextCursor"); cursor == "" {
			return nil
		}
	}
}

// items reads a list answer in either of its shapes: a bare array, or an
// object with the array under one of keys.
func items(decoded any, keys ...string) []object {
	if from, ok := decoded.(object); ok {
		for _, key := range keys {
			if _, there := from[key]; there {
				return list(from, key)
			}
		}
		return nil
	}
	return list(object{"items": decoded}, "items")
}

// Difference is one value that is not what it was.
type Difference struct {
	Where  string `json:"where"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

func (difference Difference) String() string {
	short := func(value any) string {
		encoded, _ := json.Marshal(value)
		if len(encoded) > 160 {
			return string(encoded[:160]) + "…"
		}
		return string(encoded)
	}
	return fmt.Sprintf("%s: %s became %s", difference.Where, short(difference.Before), short(difference.After))
}

// notData are fields that say nothing about what the tenant stored: the schema
// link and the list of node types an n8n export can carry belong to the build,
// and the rest is a clock (a schedule's updatedAt moves when it fires).
var notData = []string{"$schema", "supportedMappings", "lastUsedAt", "nextRunAt"}

// corrected are values the old release exported wrongly and this one does not:
// where they end, what they were, and what stands beside them now. 0.1.0 exported
// a Stop and Error with its own setting errorObject, which in n8n is the error's
// JSON, and the limit of a Wait under options, where n8n does not look for it.
var corrected = []struct {
	end    string
	was    any
	beside object
}{
	{".parameters.errorObject", "message", nil},
	{".parameters.options",
		object{"limitWaitTime": true, "limitType": "afterTimeInterval", "limitAmount": float64(reminderWait), "limitUnit": "seconds"},
		object{"limitWaitTime": true, "limitType": "afterTimeInterval", "resumeAmount": float64(reminderWait), "resumeUnit": "seconds"}},
}

// isCorrected reports whether an exported n8n file no longer has a value that
// was wrong in it, and has what is right instead.
func isCorrected(where string, before any, current object) bool {
	for _, value := range corrected {
		if !strings.Contains(where, "/export.workflow.nodes[") || !strings.HasSuffix(where, value.end) || !reflect.DeepEqual(before, value.was) {
			continue
		}
		moved := true
		for key, want := range value.beside {
			moved = moved && reflect.DeepEqual(current[key], want)
		}
		return moved
	}
	return false
}

// compare reports every value of before that after changed or lost. What after
// adds is not a difference: a release may answer with more, never with less.
func compare(where string, before, after any) []Difference {
	switch old := before.(type) {
	case object:
		current, ok := after.(object)
		if !ok {
			return []Difference{{where, before, after}}
		}
		var found []Difference
		for _, key := range sortedKeys(old) {
			if slices.Contains(notData, key) || key == "updatedAt" && strings.HasPrefix(where, "schedules") {
				continue
			}
			// Where an export puts a node is worked out for n8n's tiles, and a
			// release may work it out better. The stored place is compared in the
			// workflow itself.
			if key == "position" && strings.Contains(where, "/export.workflow.nodes[") {
				continue
			}
			value, there := current[key]
			if key == "lastRunAt" && strings.HasPrefix(where, "schedules") && firedSince(old[key], value) {
				continue
			}
			if !there {
				if isZero(old[key]) || isCorrected(where+"."+key, old[key], current) {
					continue // omitted instead of null, empty or wrong
				}
				value = "(absent)"
			}
			found = append(found, compare(where+"."+key, old[key], value)...)
		}
		return found
	case []any:
		current, ok := after.([]any)
		if !ok || len(current) != len(old) {
			return []Difference{{where, before, after}}
		}
		var found []Difference
		for index := range old {
			found = append(found, compare(fmt.Sprintf("%s[%d]", where, index), old[index], current[index])...)
		}
		return found
	default:
		if !reflect.DeepEqual(before, after) {
			return []Difference{{where, before, after}}
		}
		return nil
	}
}

// firedSince reports whether a schedule's last run moved forward, as it does
// when the schedule fires between the two reads. One that went back or away, or
// lies ahead, is a value the upgrade changed.
func firedSince(before, after any) bool {
	last, _ := after.(string)
	now, err := time.Parse(time.RFC3339Nano, last)
	if err != nil || now.After(time.Now()) {
		return false
	}
	first, _ := before.(string)
	then, err := time.Parse(time.RFC3339Nano, first)
	return isZero(before) || err == nil && now.After(then)
}

func isZero(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return typed == ""
	case []any:
		return len(typed) == 0
	case object:
		return len(typed) == 0
	}
	return false
}

func sortedKeys[V any](from map[string]V) []string {
	keys := make([]string, 0, len(from))
	for key := range from {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// compareSnapshots compares what one tenant could read before with what it
// reads now.
func compareSnapshots(before, after Snapshot) []Difference {
	var found []Difference
	for _, label := range sortedKeys(before) {
		current, there := after[label]
		if !there {
			found = append(found, Difference{label, "(there)", "(gone)"})
			continue
		}
		found = append(found, compare(label, before[label], current)...)
	}
	return found
}

// Tables is a database's content: table to primary key to column to value.
type Tables map[string]map[string]map[string]string

// openDatabase opens the deployment's database for reading, beside the server
// or without it.
func (deployment *Deployment) openDatabase() (*sql.DB, error) {
	if deployment.Driver == "sqlite" {
		return sql.Open("sqlite", "file:"+filepath.Join(deployment.DataDir(), "kilasflow.db")+"?_pragma=busy_timeout(10000)")
	}
	return sql.Open("pgx", deployment.DSN)
}

// readTables reads every row of every table, each value as text.
func (deployment *Deployment) readTables(ctx context.Context) (Tables, error) {
	db, err := deployment.openDatabase()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	catalogue := `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`
	if deployment.Driver == "postgres" {
		catalogue = `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`
	}
	names, err := column(ctx, db, catalogue)
	if err != nil {
		return nil, err
	}
	content := Tables{}
	for _, name := range names {
		keys, err := deployment.primaryKey(ctx, db, name)
		if err != nil {
			return nil, err
		}
		rows, err := readTable(ctx, db, name, keys)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		content[name] = rows
	}
	return content, nil
}

func (deployment *Deployment) primaryKey(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	if deployment.Driver == "postgres" {
		return column(ctx, db, `SELECT a.attname FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
			WHERE i.indrelid = `+quote(table, '\'')+`::regclass AND i.indisprimary ORDER BY a.attnum`)
	}
	return column(ctx, db, `SELECT name FROM pragma_table_info(`+quote(table, '\'')+`) WHERE pk > 0 ORDER BY pk`)
}

func quote(name string, mark byte) string {
	single := string(mark)
	return single + strings.ReplaceAll(name, single, single+single) + single
}

func column(ctx context.Context, db *sql.DB, query string) ([]string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func readTable(ctx context.Context, db *sql.DB, table string, keys []string) (map[string]map[string]string, error) {
	return readRows(ctx, db, "SELECT * FROM "+quote(table, '"'), keys, cell)
}

func readRows(ctx context.Context, db *sql.DB, query string, keys []string, render func(any) string) (map[string]map[string]string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	content := map[string]map[string]string{}
	for rows.Next() {
		values := make([]any, len(names))
		targets := make([]any, len(names))
		for index := range values {
			targets[index] = &values[index]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row := map[string]string{}
		for index, name := range names {
			row[name] = render(values[index])
		}
		var key []string
		for _, name := range keys {
			key = append(key, row[name])
		}
		if len(key) == 0 {
			// A table without a primary key: the row is its own key.
			for _, name := range names {
				key = append(key, row[name])
			}
		}
		content[strings.Join(key, "|")] = row
	}
	return content, rows.Err()
}

// cell renders one value. A long one is reduced to its digest, which is all a
// comparison needs.
func cell(value any) string {
	var rendered string
	switch typed := value.(type) {
	case nil:
		return "NULL"
	case []byte:
		rendered = string(typed)
	default:
		rendered = fmt.Sprint(typed)
	}
	if len(rendered) > 200 {
		digest := sha256.Sum256([]byte(rendered))
		return fmt.Sprintf("%s… (%d bytes, sha256 %s)", rendered[:40], len(rendered), hex.EncodeToString(digest[:8]))
	}
	return rendered
}

// movingColumns change on a running server whatever the release: they say when
// something last happened, not what it is.
var movingColumns = map[string][]string{
	"api_keys":  {"last_used_at"},
	"users":     {"last_login_at"},
	"schedules": {"next_run_at", "last_run_at", "updated_at"},
}

// compareTables reports every stored value the upgrade changed or lost, among
// the tables and columns that existed before it. skip names whole rows that
// are expected to move.
func compareTables(before, after Tables, skip func(table string, row map[string]string) bool) []Difference {
	var found []Difference
	for _, table := range sortedKeys(before) {
		current, there := after[table]
		if !there {
			found = append(found, Difference{"table " + table, "(there)", "(gone)"})
			continue
		}
		for _, key := range sortedKeys(before[table]) {
			row := before[table][key]
			if skip(table, row) {
				continue
			}
			where := "table " + table + " row " + key
			now, there := current[key]
			if !there {
				found = append(found, Difference{where, "(there)", "(gone)"})
				continue
			}
			for _, name := range sortedKeys(row) {
				if slices.Contains(movingColumns[table], name) || row[name] == now[name] {
					continue
				}
				found = append(found, Difference{where + "." + name, row[name], now[name]})
			}
		}
	}
	return found
}

// readFiles returns the digest of every file under root, by relative path.
func readFiles(root string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		digest := sha256.Sum256(content)
		files[relative] = hex.EncodeToString(digest[:])
		return err
	})
	return files, err
}

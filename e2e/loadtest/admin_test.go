package main

import (
	"testing"
	"time"
)

func TestTheAdminDatabaseMustBeOnThisMachine(t *testing.T) {
	cases := []struct {
		dsn    string
		remote bool
		ok     bool
	}{
		{"postgres://postgres@127.0.0.1:5432/postgres", false, true},
		{"postgres://postgres@localhost/postgres", false, true},
		{"postgres://postgres@[::1]:5432/postgres", false, true},
		{"postgresql://postgres@127.0.0.2/postgres", false, true},
		{"postgres:///postgres?host=/var/run/postgresql", false, true},
		{"postgres://postgres@/postgres", false, true},
		{"postgres://postgres@db.example.com/postgres", false, false},
		{"postgres://postgres@10.0.0.5/postgres", false, false},
		{"postgres:///postgres?host=db.example.com", false, false},
		{"postgres://postgres@localhost.example.com/postgres", false, false},
		{"mysql://root@127.0.0.1/x", false, false},
		{"postgres://127.0.0.1?x=@db.example.com/postgres", false, false},
		{"postgres://127.0.0.1#@db.example.com/postgres", false, false},
		{"postgres://127.0.0.1/postgres?host=db.example.com", false, false},
		{"postgres://127.0.0.1,db.example.com/postgres", false, false},
		{"host=db.example.com dbname=postgres", false, false},
		{"host=127.0.0.1 dbname=postgres", false, true},
		{"postgres://postgres@db.example.com/postgres", true, true},
	}
	for _, c := range cases {
		err := checkAdminHost(c.dsn, c.remote)
		if (err == nil) != c.ok {
			t.Errorf("checkAdminHost(%q, %v) = %v, want ok=%v", c.dsn, c.remote, err, c.ok)
		}
	}
}

func TestTheAdminHostFromTheEnvironmentIsChecked(t *testing.T) {
	t.Setenv("PGHOST", "db.example.com")
	if err := checkAdminHost("postgres:///postgres", false); err == nil {
		t.Fatal("PGHOST naming another machine was accepted")
	}
	t.Setenv("PGHOST", "127.0.0.1")
	if err := checkAdminHost("postgres:///postgres", false); err != nil {
		t.Fatalf("PGHOST on this machine refused: %v", err)
	}
}

func TestWhatHappenedAfterTheCutOffIsNotCounted(t *testing.T) {
	cutoff := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	before, after := cutoff.Add(-time.Second), cutoff.Add(time.Second)
	row := censorAfter(ExecutionRow{FirstStart: &before, Finished: &after}, cutoff)
	if row.FirstStart == nil || row.Finished != nil {
		t.Fatalf("a run that started before the cut-off and finished after it: got start %v finish %v", row.FirstStart, row.Finished)
	}
	row = censorAfter(ExecutionRow{FirstStart: &after, Finished: &after}, cutoff)
	if row.FirstStart != nil || row.Finished != nil {
		t.Fatalf("a run that started after the cut-off: got start %v finish %v", row.FirstStart, row.Finished)
	}
	exactly := cutoff
	row = censorAfter(ExecutionRow{Status: "succeeded", FirstStart: &before, Finished: &exactly}, cutoff)
	if row.Finished == nil {
		t.Fatal("a run that finished at the cut-off itself was dropped")
	}
}

func TestTheBinaryCommitIsReadFromItsBuildInformation(t *testing.T) {
	if got := binaryRevision("/does/not/exist"); got != "" {
		t.Fatalf("missing binary: got %q", got)
	}
	if rev := binaryRevision("/tmp/bin-after/kilasflow"); rev == "" {
		t.Skip("no kilasflow build with VCS information here")
	} else if len(rev) < 40 {
		t.Fatalf("revision %q is not a full commit id", rev)
	}
}

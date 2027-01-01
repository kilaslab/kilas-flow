package sqlguard

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// What is remembered of one statement answers for no other question: not for another
// dialect, another server setting, or whether it only reads.
func TestAnAnswerIsOnlyForWhatWasAsked(t *testing.T) {
	t.Parallel()
	const apostrophe = `SELECT 'O\'Brien'`
	for round := range 3 {
		for _, test := range []struct {
			dialect Dialect
			text    string
			refused bool
		}{
			{MySQL, apostrophe, true},
			{MySQL.WithKnownBackslashEscapes(true), apostrophe, false},
			{MySQL.WithKnownBackslashEscapes(false), apostrophe, true},
			{SQLite, `SELECT 'C:\'`, false},
			{Postgres, `SELECT 'C:\'`, true},
			{MySQL, "SELECT 1 # ; DROP TABLE t", false},
			{Postgres, "SELECT 1 # ; DROP TABLE t", true},
			{Postgres, "DELETE FROM t WHERE id = $1", false},
			{Postgres, "SELECT 1; DROP TABLE t", true},
		} {
			err := Check(test.dialect, test.text)
			if (err != nil) != test.refused || err != nil && !errors.Is(err, ErrRefused) {
				t.Errorf("round %d: Check(%s, %s) = %v, want refused %v", round, test.dialect.Name(), test.text, err, test.refused)
			}
		}
		if !ReadsOnly("SELECT id FROM t") || ReadsOnly("DELETE FROM t WHERE id = $1") {
			t.Errorf("round %d: ReadsOnly mixes its answers up", round)
		}
	}
	first, second := Check(Postgres, "SELECT 1; DROP TABLE t"), Check(Postgres, "SELECT 1; DROP TABLE t")
	if first == nil || second == nil || first.Error() != second.Error() {
		t.Errorf("a refusal read %v, and then %v", first, second)
	}
}

// Texts that are never the same twice take only so much memory, and leave one that is in
// use alone.
func TestFewAnswersAreRemembered(t *testing.T) {
	t.Parallel()
	kept := remembered{current: map[question]bool{}}
	var group sync.WaitGroup
	for worker := range 4 {
		group.Go(func() {
			for index := range 2000 {
				kept.of(question{text: fmt.Sprint(worker, " ", index)}, func() bool { return true })
			}
		})
	}
	group.Wait()
	if all := len(kept.current) + len(kept.last); all > 2*rememberedTexts {
		t.Errorf("%d answers are kept", all)
	}
	asked := 0
	steady := question{text: "steady"}
	for index := range 4 * rememberedTexts {
		kept.of(steady, func() bool { asked++; return true })
		kept.of(question{text: fmt.Sprint("other ", index)}, func() bool { return true })
	}
	if asked != 1 {
		t.Errorf("one in steady use was read %d times", asked)
	}
	long := question{text: strings.Repeat("x", rememberedLength+1)}
	for range 2 {
		kept.of(long, func() bool { asked++; return true })
	}
	if asked != 3 {
		t.Errorf("a long text is remembered")
	}
}
